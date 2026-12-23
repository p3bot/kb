package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"cuelang.org/go/cue/ast"
	cueerrors "cuelang.org/go/cue/errors"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docaddress"
)

// source is the text of a config file and the settings in it. The file is CUE
// data with nothing to evaluate, so it is read and edited as a syntax tree, which
// holds the user's comments. An edited file is in CUE's standard format.
type source struct {
	path     string
	text     []byte
	file     *ast.File
	settings map[Key]setting
}

type setting struct {
	value
	literal *ast.BasicLit
	place   place
}

// place is where a setting is declared: field, in the declarations of a file or
// of a struct with braces. For a chain such as author: name: "x" it is the
// outermost field.
type place struct {
	decls *[]ast.Decl
	field *ast.Field
}

func decode(path string, text []byte) (source, error) {
	f, err := parser.ParseFile(path, text, parser.ParseComments)
	if err != nil {
		return source{}, syntaxError(path, err)
	}
	s := source{path: path, text: text, file: f, settings: map[Key]setting{}}
	return s, s.read(nil, &f.Decls, nil)
}

// read adds the settings that decls hold under the labels of path. chain is the
// place of the struct that decls belong to when it has no braces, or nil.
func (s source) read(path []string, decls *[]ast.Decl, chain *place) error {
	for _, d := range *decls {
		if _, ok := d.(*ast.CommentGroup); ok {
			continue
		}
		f, ok := d.(*ast.Field)
		if !ok || f.Constraint != token.ILLEGAL || f.Alias != nil || len(f.Attrs) > 0 {
			return s.errorAt(d.Pos(), "only plain fields and comments are allowed")
		}
		label, ok := labelText(f.Label)
		if !ok {
			return s.errorAt(f.Pos(), "a field label is not a plain name")
		}
		at := append(slices.Clone(path), label)
		where := place{decls: decls, field: f}
		if chain != nil {
			where = *chain
		}
		if len(at) == 2 && at[0] == storesLabel {
			if err := docaddress.CheckStoreName(label); err != nil {
				return s.errorAt(f.Pos(), err.Error())
			}
		}
		key, kind := classify(at)
		switch kind {
		case pathUnknown:
			return s.errorAt(f.Pos(), "unknown field "+strings.Join(at, "."))
		case pathStruct:
			body, ok := f.Value.(*ast.StructLit)
			if !ok {
				return s.errorAt(f.Value.Pos(), strings.Join(at, ".")+" is not a struct")
			}
			var inner *place
			if !body.Lbrace.IsValid() {
				inner = &where
			}
			if err := s.read(at, &body.Elts, inner); err != nil {
				return err
			}
		case pathSetting:
			if err := s.add(key, where, f.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s source) add(key Key, where place, expr ast.Expr) error {
	if _, ok := s.settings[key]; ok {
		return s.errorAt(expr.Pos(), key.String()+" is given twice")
	}
	lit, _ := expr.(*ast.BasicLit)
	var text string
	var ok bool
	want := "a string"
	if key.Field == ReadOnly {
		want = "true or false"
		if ok = lit != nil && (lit.Kind == token.TRUE || lit.Kind == token.FALSE); ok {
			text = lit.Value
		}
	} else {
		text, ok = stringText(lit)
	}
	if !ok {
		return s.errorAt(expr.Pos(), key.String()+" is not "+want)
	}
	v, err := parseValue(key.Field, text)
	if err != nil {
		return s.errorAt(expr.Pos(), key.String()+": "+err.Error())
	}
	s.settings[key] = setting{value: v, literal: lit, place: where}
	return nil
}

func labelText(l ast.Label) (string, bool) {
	switch l := l.(type) {
	case *ast.Ident:
		return l.Name, true
	case *ast.BasicLit:
		return stringText(l)
	}
	return "", false
}

// stringText returns the text of a string literal. A bytes literal has the same
// token kind, and is none.
func stringText(lit *ast.BasicLit) (string, bool) {
	if lit == nil || lit.Kind != token.STRING {
		return "", false
	}
	q, start, _, err := literal.ParseQuotes(lit.Value, lit.Value)
	if err != nil || !q.IsDouble() {
		return "", false
	}
	text, err := q.Unquote(lit.Value[start:])
	return text, err == nil
}

func (s source) errorAt(pos token.Pos, message string) error {
	return fmt.Errorf("%s:%d:%d: %s", s.path, pos.Line(), pos.Column(), message)
}

// syntaxError returns the first error of a parse, with its place in the file.
func syntaxError(path string, err error) error {
	first := cueerrors.Errors(err)[0]
	template, args := first.Msg()
	message := fmt.Sprintf(template, args...)
	if pos := cueerrors.Positions(first); len(pos) > 0 {
		return fmt.Errorf("%s:%d:%d: %s", path, pos[0].Line(), pos[0].Column(), message)
	}
	return fmt.Errorf("%s: %s", path, message)
}

// with returns s with key set to v.
func (s source) with(key Key, v value) (source, error) {
	if s.settings[key].text == v.text {
		return s, nil
	}
	return s.edit(func(tree source) (map[Key]string, error) {
		want := s.values()
		want[key] = v.text
		lit := v.text
		if key.Field != ReadOnly {
			lit = literal.String.Quote(v.text)
		}
		if old, ok := tree.settings[key]; ok {
			old.literal.Value = lit
			if key.Field == ReadOnly {
				old.literal.Kind = token.FALSE
				if v.on {
					old.literal.Kind = token.TRUE
				}
			}
			return want, nil
		}
		// Declarations of one struct merge, so a new one needs no place in a
		// struct that is already there.
		added, err := parser.ParseFile(s.path, declaration(key)+" "+lit)
		if err != nil {
			return nil, syntaxError(s.path, err)
		}
		// Without this the formatter joins it to the declaration before it.
		ast.SetRelPos(added.Decls[0], token.Newline)
		tree.file.Decls = append(tree.file.Decls, added.Decls...)
		return want, nil
	})
}

func declaration(key Key) string {
	var b strings.Builder
	if key.Store != "" {
		b.WriteString(storesLabel + ": " + literal.String.Quote(key.Store) + ": ")
	}
	for i, label := range strings.Split(string(key.Field), ".") {
		if i > 0 {
			b.WriteByte(' ')
		}
		if strings.Contains(label, "-") {
			label = literal.String.Quote(label)
		}
		b.WriteString(label + ":")
	}
	return b.String()
}

// without returns s with no setting for key.
func (s source) without(key Key) (source, error) {
	if _, ok := s.settings[key]; !ok {
		return s, nil
	}
	return s.edit(func(tree source) (map[Key]string, error) {
		want := s.values()
		delete(want, key)
		at := tree.settings[key].place
		i := slices.IndexFunc(*at.decls, func(d ast.Decl) bool { return d == ast.Decl(at.field) })
		// The tree holds a field's comments on the field, even one that only
		// follows it, so they take its place.
		var kept []ast.Decl
		for _, g := range comments(at.field) {
			moved := &ast.CommentGroup{}
			for _, c := range g.List {
				moved.List = append(moved.List, &ast.Comment{Slash: token.Newline.Pos(), Text: c.Text})
			}
			kept = append(kept, moved)
		}
		*at.decls = slices.Replace(*at.decls, i, i+1, kept...)
		return want, nil
	})
}

// edit returns s as change leaves a copy of its tree. It refuses an edit whose
// text does not hold the settings that change returns and every comment of s.
func (s source) edit(change func(tree source) (map[Key]string, error)) (source, error) {
	edited, err := s.tryEdit(change)
	if err != nil {
		return source{}, fault.CodeUnknown.New(fmt.Sprintf("cannot edit the config, which is unchanged: %v", err),
			"make the change in "+s.path+" by hand").WithCause(err)
	}
	return edited, nil
}

func (s source) tryEdit(change func(tree source) (map[Key]string, error)) (source, error) {
	tree, err := decode(s.path, s.text)
	if err != nil {
		return source{}, err
	}
	want, err := change(tree)
	if err != nil {
		return source{}, err
	}
	text, err := format.Node(tree.file)
	if err != nil {
		return source{}, fmt.Errorf("formatting it: %w", err)
	}
	// An empty tree is formatted as one empty line.
	edited, err := decode(s.path, bytes.TrimLeft(text, "\n"))
	if err != nil {
		return source{}, fmt.Errorf("the edit made it invalid: %w", err)
	}
	if !maps.Equal(edited.values(), want) {
		return source{}, errors.New("the edit changed other settings")
	}
	if !slices.Equal(commentLines(edited.file), commentLines(s.file)) {
		return source{}, errors.New("the edit lost or changed a comment")
	}
	return edited, nil
}

// comments returns the comment groups in n, in the order of the text.
func comments(n ast.Node) []*ast.CommentGroup {
	var out []*ast.CommentGroup
	seen := map[*ast.CommentGroup]bool{}
	add := func(g *ast.CommentGroup) {
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	ast.Walk(n, func(n ast.Node) bool {
		if g, ok := n.(*ast.CommentGroup); ok {
			add(g)
		}
		for _, g := range ast.Comments(n) {
			add(g)
		}
		return true
	}, nil)
	slices.SortStableFunc(out, func(a, b *ast.CommentGroup) int { return a.Pos().Offset() - b.Pos().Offset() })
	return out
}

// commentLines returns every comment line of f, sorted, because CUE's formatter
// can change the order of comments inside one field.
func commentLines(f *ast.File) []string {
	var out []string
	for _, g := range comments(f) {
		for _, c := range g.List {
			out = append(out, strings.TrimSpace(c.Text))
		}
	}
	slices.Sort(out)
	return out
}

func (s source) values() map[Key]string {
	out := make(map[Key]string, len(s.settings))
	for k, v := range s.settings {
		out[k] = v.text
	}
	return out
}
