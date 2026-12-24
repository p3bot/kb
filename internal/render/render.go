// Package render is kb's text contract: how results are written to stdout, and
// how what docstore reports beside a result reads as notices on stderr.
//
// A listing is an output.Table whose fields come from Fields, which prints as
// headerless TSV. Durations are printed with clikit's duration.Format.
package render

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docformat"
)

// Fields returns the columns of a listing: those requested with --fields, or
// defaults when none are. A name that is not in accepted is INVALID_FIELDS.
//
// The selection always counts as named by the caller, because that is what makes
// an output.Table print TSV with no header.
func Fields(requested, defaults, accepted []string) (output.Selection, error) {
	if len(requested) == 0 {
		requested = defaults
	}
	return output.SelectFields(requested, accepted)
}

// Raw is content written byte for byte.
type Raw []byte

// RenderText writes r unchanged.
func (r Raw) RenderText(w io.Writer) error {
	_, err := w.Write(r)
	return err
}

// Value is one value on a line of its own.
type Value string

// RenderText writes v as one line.
func (v Value) RenderText(w io.Writer) error {
	return writeTSV(w, []string{"value"}, []string{string(v)})
}

// Lines is values written byte for byte, each ended by a line feed.
type Lines []string

// RenderText writes each value and its line feed.
func (l Lines) RenderText(w io.Writer) error {
	for _, line := range l {
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// Field returns a metadata value as text: a string's contents, a list's items
// joined with commas, any other value as CUE, and no value as "".
func Field(v docformat.Value) string {
	if v.Kind() == docformat.KindList {
		return strings.Join(FieldItems(v), ",")
	}
	if s, ok := v.Text(); ok || v.Kind() == 0 {
		return s
	}
	return v.String()
}

// FieldItems returns the items of a list value as text.
func FieldItems(v docformat.Value) []string {
	var out []string
	for _, item := range v.Items() {
		s, ok := item.Text()
		if !ok {
			s = item.String()
		}
		out = append(out, s)
	}
	return out
}

// Pairs is labels and their values, one pair per line with a tab between them.
type Pairs [][2]string

// RenderText writes one line for each pair.
func (p Pairs) RenderText(w io.Writer) error {
	rows := make([][]string, len(p))
	for i, pair := range p {
		rows[i] = pair[:]
	}
	return writeTSV(w, []string{"label", "value"}, rows...)
}

func writeTSV(w io.Writer, columns []string, rows ...[]string) error {
	sel, err := output.SelectFields(columns, columns)
	if err != nil {
		return err
	}
	return output.NewTable(sel, rows, func(row []string) map[string]any {
		cells := make(map[string]any, len(columns))
		for i, c := range columns {
			cells[c] = row[i]
		}
		return cells
	}).RenderText(w)
}

// Time formats t in RFC 3339 in the local zone, always with a numeric offset. A
// zero t is empty.
func Time(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02T15:04:05-07:00")
}

// commitDigits is as short as git's own short ids, and enough to name the commit.
const commitDigits = 7

// Commit shortens a commit id.
func Commit(id string) string { return id[:min(len(id), commitDigits)] }

// PageHint says which part of a longer listing was printed, and how to get the
// next part. It is empty for a listing printed whole. offset is the number of
// results before the page, count the number on it.
func PageHint(offset, count, total int, next string) string {
	if next == "" && count >= total {
		return ""
	}
	hint := fmt.Sprintf("Showing %d-%d of %d", offset+1, offset+count, total)
	if count == 0 {
		hint = fmt.Sprintf("Showing 0 of %d", total)
	}
	if next != "" {
		hint += " (--next " + next + ")"
	}
	return hint
}
