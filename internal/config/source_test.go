package config

import (
	"maps"
	"strings"
	"testing"

	"github.com/p3bot/x/clikit/fault"
)

const full = `// My settings.
author: {
	name:  "Grant" // full name
	email: "grant@example.com"
}
"sync-ttl":         "10m"
"lock-age-warning": "0"
stores: {
	"acme": {
		"sync-ttl": "1h"
		author: email: "grant@acme.example"
		readonly: true
	}
}
`

func TestDecode(t *testing.T) {
	t.Parallel()
	all := map[Key]string{
		{Field: AuthorName}:                 "Grant",
		{Field: AuthorEmail}:                "grant@example.com",
		{Field: SyncTTL}:                    "10m",
		{Field: LockAgeWarning}:             "0",
		{Store: "acme", Field: SyncTTL}:     "1h",
		{Store: "acme", Field: AuthorEmail}: "grant@acme.example",
		{Store: "acme", Field: ReadOnly}:    "true",
	}
	for name, tc := range map[string]struct {
		text string
		want map[Key]string
	}{
		"empty":          {"", map[Key]string{}},
		"comments":       {"// nothing yet\n", map[Key]string{}},
		"full":           {full, all},
		"empty structs":  {"author: {}\nstores: acme: {}\n", map[Key]string{}},
		"merged structs": {"author: name: \"G\"\nauthor: email: \"e\"\n", map[Key]string{{Field: AuthorName}: "G", {Field: AuthorEmail}: "e"}},
		"raw string":     {`author: name: #"a"b"#`, map[Key]string{{Field: AuthorName}: `a"b`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := decode("config.cue", []byte(tc.text))
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got.values(), tc.want) {
				t.Errorf("settings = %v, want %v", got.values(), tc.want)
			}
		})
	}
}

func TestDecodeRefuses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ text, want string }{
		"syntax":              {"author: {", "config.cue:1:"},
		"unknown field":       {"\ncolour: \"red\"", "config.cue:2:1: unknown field colour"},
		"unknown nested":      {`author: phone: "1"`, "unknown field author.phone"},
		"unknown store field": {`stores: acme: "lock-age-warning": "1h"`, "unknown field stores.acme.lock-age-warning"},
		"machine readonly":    {`readonly: true`, "unknown field readonly"},
		"dotted label":        {`"author.name": "G"`, "unknown field"},
		"bad store name":      {`stores: "Acme Co": readonly: true`, "Acme Co"},
		"definition":          {`#author: name: "G"`, "unknown field"},
		"not a string":        {`"sync-ttl": 10`, "sync-ttl is not a string"},
		"bytes":               {`author: name: 'G'`, "author.name is not a string"},
		"not a bool":          {`stores: acme: readonly: "true"`, "is not true or false"},
		"not a struct":        {`author: "G"`, "author is not a struct"},
		"null":                {`stores: null`, "stores is not a struct"},
		"empty string":        {`author: name: ""`, "empty"},
		"blank author":        {`author: name: " \t"`, "config.cue:1:15: author.name: the value is empty or blank"},
		"author with <":       {`author: name: "Grant <g@example.com>"`, "config.cue:1:15: author.name: "},
		"author with a break": {`author: email: "a\nb"`, "config.cue:1:16: author.email: "},
		"bad duration":        {`"sync-ttl": "1.5h"`, "sync-ttl"},
		"twice":               {"author: name: \"G\"\nauthor: name: \"G\"", "config.cue:2:15: author.name is given twice"},
		"type":                {`author: name: string`, "is not a string"},
		"disjunction":         {`author: name: "a" | "b"`, "is not a string"},
		"interpolation":       {`author: name: "\("G")"`, "is not a string"},
		"optional":            {`author: name?: "G"`, "only plain fields"},
		"package":             {"package kb\n", "only plain fields"},
		"let":                 {"let x = 1\n", "only plain fields"},
		"ellipsis":            {"author: {...}", "only plain fields"},
		"embedding":           {`author: {{name: "G"}}`, "only plain fields"},
		"field attribute":     {`author: name: "G" @x()`, "only plain fields"},
		"pattern":             {`stores: [string]: readonly: true`, "label is not a plain name"},
		"label alias":         {`x=author: name: "G"`, "label is not a plain name"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := decode("config.cue", []byte(tc.text))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestEdit(t *testing.T) {
	t.Parallel()
	name, email := Key{Field: AuthorName}, Key{Field: AuthorEmail}
	readonly := Key{Store: "acme", Field: ReadOnly}
	for label, tc := range map[string]struct {
		text   string
		key    Key
		set    string // empty removes the key
		result string
	}{
		"replace":                  {full, name, `G "C"`, strings.Replace(full, `"Grant"`, `"G \"C\""`, 1)},
		"replace bool":             {full, readonly, "false", strings.Replace(full, "true", "false", 1)},
		"add to empty":             {"", Key{Field: SyncTTL}, "10m", "\"sync-ttl\": \"10m\"\n"},
		"add store field":          {"", Key{Store: "a-b", Field: AuthorName}, "G", "stores: \"a-b\": author: name: \"G\"\n"},
		"add without newline":      {"// mine", email, "e", "// mine\nauthor: email: \"e\"\n"},
		"add after a line":         {"author: name: \"G\"\n", Key{Field: SyncTTL}, "10m", "author: name: \"G\"\n\"sync-ttl\": \"10m\"\n"},
		"add after a block":        {"author: {\n\tname: \"G\"\n}\n", Key{Field: SyncTTL}, "10m", "author: {\n\tname: \"G\"\n}\n\"sync-ttl\": \"10m\"\n"},
		"remove line":              {full, email, "", strings.Replace(full, "name:  \"Grant\" // full name\n\temail: \"grant@example.com\"\n", "name: \"Grant\" // full name\n", 1)},
		"remove keeps note":        {full, name, "", strings.Replace(full, "name:  \"Grant\" // full name", "// full name\n", 1)},
		"remove keeps doc":         {"// why\n\"sync-ttl\": \"1m\"\n", Key{Field: SyncTTL}, "", "// why\n"},
		"remove chain":             {"stores: acme: readonly: true\nauthor: name: \"G\"\n", readonly, "", "author: name: \"G\"\n"},
		"remove first inline":      {`author: {name: "G", email: "e"}`, name, "", "author: {email: \"e\"}\n"},
		"remove last inline":       {`author: {name: "G", email: "e"}`, email, "", "author: {name: \"G\"}\n"},
		"remove only inline":       {`stores: {acme: {readonly: true}}`, readonly, "", "stores: {acme: {}}\n"},
		"remove last of line":      {"author: name: \"G\", author: email: \"e\"\n", email, "", "author: name: \"G\"\n"},
		"remove at end":            {"author: name: \"G\"", name, "", ""},
		"remove keeps inner notes": {"author: // a\n\tname: // b\n\t\t\"G\" // c\n// d\n", name, "", "// a\n\n// b\n\n// c\n\n// d\n"},
		"remove keeps a block":     {"// a\n// b\n\"sync-ttl\": \"1m\"\nauthor: name: \"G\"\n", Key{Field: SyncTTL}, "", "// a\n// b\n\nauthor: name: \"G\"\n"},
		"remove keeps last note":   {"author: {\n\tname: \"G\"\n\t// last\n}\n", name, "", "author: {\n\t// last\n\n}\n"},
		"carriage returns":         {"author: name: \"G\"\r\nauthor: email: \"e\"\r\n", name, "", "author: email: \"e\"\n"},
		"multi-line literal":       {"author: name: \"\"\"\r\n\tA\r\n\t\"\"\"\r\nauthor: email: \"e\"\r\n", name, "G", "author: name:  \"G\"\nauthor: email: \"e\"\n"},
		"byte order mark":          {"\ufeffauthor: name: \"G\"\n", name, "H", "author: name: \"H\"\n"},
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			s, err := decode("config.cue", []byte(tc.text))
			if err != nil {
				t.Fatal(err)
			}
			if tc.set == "" {
				s, err = s.without(tc.key)
			} else {
				v, valueErr := parseValue(tc.key.Field, tc.set)
				if valueErr != nil {
					t.Fatal(valueErr)
				}
				s, err = s.with(tc.key, v)
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(s.text) != tc.result {
				t.Errorf("text = %q\nwant   %q", s.text, tc.result)
			}
		})
	}
}

// Every setting can be set and unset wherever the user put a comment. An edit that
// lost one would be refused.
func TestEditWithACommentAnywhere(t *testing.T) {
	t.Parallel()
	values := map[Field][]string{
		AuthorName: {`New "name"`}, AuthorEmail: {"new"}, SyncTTL: {"9m"}, LockAgeWarning: {"3h"}, ReadOnly: {"true", "false"},
	}
	var keys []Key
	for _, f := range machineFields {
		keys = append(keys, Key{Field: f})
	}
	for _, store := range []string{"acme", "new"} {
		for _, f := range storeFields {
			keys = append(keys, Key{Store: store, Field: f})
		}
	}
	for _, text := range []string{
		full,
		"author: name: \"G\"\nstores: acme: readonly: true\nstores: acme: \"sync-ttl\": \"1h\"\n",
		"author: {name: \"G\", email: \"e\"}\nstores: {acme: {readonly: true}, b: {}}\n",
	} {
		for i := range len(text) + 1 {
			for _, comment := range []string{" // c\n", "\n// c\n", "\n\n// c\n// d\n\n", " // c\n// d\n\n// e\n"} {
				commented := text[:i] + comment + text[i:]
				s, err := decode("config.cue", []byte(commented))
				if err != nil {
					continue // The comment is inside a word, or ends a line too early.
				}
				for _, key := range keys {
					if _, err := s.without(key); err != nil {
						t.Fatalf("unset %s in\n%s\n%v", key, commented, err)
					}
					for _, text := range values[key.Field] {
						v, err := parseValue(key.Field, text)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := s.with(key, v); err != nil {
							t.Fatalf("set %s in\n%s\n%v", key, commented, err)
						}
					}
				}
			}
		}
	}
}

func TestEditRefusesDamage(t *testing.T) {
	t.Parallel()
	s, err := decode("/kb/config.cue", []byte("// why\n\"sync-ttl\": \"1m\"\nauthor: name: \"G\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	drop := func(want map[Key]string) error {
		_, err := s.edit(func(tree source) (map[Key]string, error) {
			tree.file.Decls = tree.file.Decls[1:]
			return want, nil
		})
		return err
	}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"setting": {drop(s.values()), "changed other settings"},
		"comment": {drop(map[Key]string{{Field: AuthorName}: "G"}), "a comment"},
	} {
		p := fault.Payload(tc.err)
		if p == nil || !strings.Contains(p.Message, tc.want) || !strings.Contains(p.Message, "unchanged") || !strings.Contains(p.Fix, "/kb/config.cue") {
			t.Errorf("lost %s: payload = %+v, want a refusal that names the file", name, p)
		}
	}
}

// FuzzEdit checks that every config decode accepts can be edited, since edit
// refuses one that changes another setting or a comment.
func FuzzEdit(f *testing.F) {
	f.Add(full, "Grant")
	f.Add("author: {name: \"G\", email: \"e\"}, \"sync-ttl\": \"1m\"", "a\"b")
	f.Add("\"sync-ttl\": // why\n\t\"10m\"\nauthor: { // a\n\tname: \"G\" // b\n\t// c\n} // d\n", "G")
	f.Add("author: name: \"\"\"\r\n\tA\r\n\t\"\"\"", "\\(x)")
	f.Fuzz(func(t *testing.T, text, name string) {
		s, err := decode("config.cue", []byte(text))
		if err != nil {
			t.Skip()
		}
		for key := range s.settings {
			if _, err := s.without(key); err != nil {
				t.Errorf("remove %s from %q: %v", key, text, err)
			}
		}
		v, err := parseValue(AuthorName, name)
		if err != nil {
			t.Skip()
		}
		if _, err := s.with(Key{Field: AuthorName}, v); err != nil {
			t.Errorf("set the name to %q in %q: %v", name, text, err)
		}
	})
}
