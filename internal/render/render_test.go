package render

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
)

func text(t *testing.T, r output.TextRenderer) string {
	t.Helper()
	var b bytes.Buffer
	if err := r.RenderText(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestValuesStayOnOneLine(t *testing.T) {
	t.Parallel()
	sel, err := Fields(nil, []string{"address", "title"}, []string{"address", "id", "title"})
	if err != nil {
		t.Fatal(err)
	}
	table := output.NewTable(sel, []string{"a\tb\nc\rd", ""}, func(s string) map[string]any {
		return map[string]any{"address": "acme:x", "id": "hidden", "title": s}
	})
	for name, tc := range map[string]struct {
		out  output.TextRenderer
		want string
	}{
		"TSV":   {table, "acme:x\ta b c d\nacme:x\t\n"},
		"pairs": {Pairs{{"related (incoming)", "a\tb\nc"}, {"alias", ""}}, "related (incoming)\ta b c\nalias\t\n"},
		"value": {Value("a\nb"), "a b\n"},
		"empty": {Value(""), "\n"},
		"raw":   {Raw("a\tb\r\nc"), "a\tb\r\nc"},
	} {
		if got := text(t, tc.out); got != tc.want {
			t.Errorf("%s = %q, want %q", name, got, tc.want)
		}
	}
}

func TestFieldValues(t *testing.T) {
	t.Parallel()
	row, err := docformat.DecodeRow([]byte("text: \"a\\tb\"\nlist: [\"x\", 2, {k: \"v\"}]\nempty: []\nnumber: 1.5\nflag: true\nnothing: null\nstruct: {k: 1}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"text": "a\tb", "list": `x,2,{k: "v"}`, "empty": "", "number": "1.5", "flag": "true", "nothing": "null", "struct": "{k: 1}", "absent": "",
	} {
		if got := Field(row[name]); got != want {
			t.Errorf("Field(%s) = %q, want %q", name, got, want)
		}
	}
	if got := text(t, Lines(FieldItems(row["list"]))); got != "x\n2\n{k: \"v\"}\n" {
		t.Errorf("items = %q", got)
	}
	if got := text(t, Lines{"a\tb\r\nc\x1b", ""}); got != "a\tb\r\nc\x1b\n\n" {
		t.Errorf("lines = %q, want them exact", got)
	}
	if got := text(t, Lines(nil)); got != "" {
		t.Errorf("no lines = %q", got)
	}
}

func TestFields(t *testing.T) {
	t.Parallel()
	accepted := []string{"address", "id", "title"}
	sel, err := Fields([]string{"title", "id"}, accepted[:1], accepted)
	if err != nil || strings.Join(sel.Names(), ",") != "title,id" {
		t.Errorf("selection = %v, %v", sel.Names(), err)
	}
	_, err = Fields([]string{"titel"}, accepted[:1], accepted)
	p := fault.Payload(err)
	if p == nil || p.Code != "INVALID_FIELDS" || p.Exit() != 2 || strings.Join(p.ValidValues, ",") != "address,id,title" {
		t.Errorf("payload = %+v", p)
	}
}

func TestPageHint(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		offset, count, total int
		next, want           string
	}{
		{0, 25, 212, "abc", "Showing 1-25 of 212 (--next abc)"},
		{200, 12, 212, "", "Showing 201-212 of 212"},
		{0, 3, 3, "", ""},
		{0, 0, 0, "", ""},
	} {
		if got := PageHint(tc.offset, tc.count, tc.total, tc.next); got != tc.want {
			t.Errorf("PageHint(%d, %d, %d, %q) = %q, want %q", tc.offset, tc.count, tc.total, tc.next, got, tc.want)
		}
	}
}

func TestTime(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got := Time(at)
	back, err := time.Parse(time.RFC3339, got)
	if err != nil || !back.Equal(at) || strings.HasSuffix(got, "Z") {
		t.Errorf("Time = %q (%v), want the same instant with a numeric offset", got, err)
	}
	if got := Time(time.Time{}); got != "" {
		t.Errorf("Time of zero = %q, want it empty", got)
	}
}

func TestStoreNotices(t *testing.T) {
	t.Parallel()
	repo := docstore.Repo{Host: "github.com", Owner: "acme", Name: "docs", ID: "1"}
	old := docstore.Repo{Host: "github.com", Owner: "old", Name: "docs", ID: "1"}
	st := docstore.Store{Key: "acme-1", Name: "acme", AddressName: "acme", Repo: repo}
	synced := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	offline := errors.New("dial tcp: no route to host")
	replaced := docstore.CodeRepoReplaced.New("another repository is there", "ask the user")
	for name, tc := range map[string]struct {
		in   docstore.Notice
		want []string
	}{
		"stale": {docstore.Notice{Store: st, LastSync: synced, Cause: offline},
			[]string{"stale_clone: store acme was read from its clone, last synced " + Time(synced) + ": dial tcp: no route to host"}},
		"never synced": {docstore.Notice{Store: st, Cause: offline},
			[]string{"stale_clone: store acme was read from its clone, never synced: dial tcp: no route to host"}},
		"moved": {docstore.Notice{Store: st, MovedFrom: old},
			[]string{"moved: store acme moved from github.com/old/docs to github.com/acme/docs; its document addresses are unchanged"}},
		"replaced": {docstore.Notice{Store: st, LastSync: synced, Cause: replaced},
			[]string{"replaced: another repository now holds the address of store acme, github.com/acme/docs; reads come from the clone as of its last sync (last synced " +
				Time(synced) + "), and every write is refused"}},
		"moved, stale, and lacking a write": {
			docstore.Notice{Store: st, MovedFrom: old, LastSync: synced, Cause: offline, Lacks: &docstore.OwnWrite{Commit: "abc", Made: synced}},
			[]string{"moved: ", "stale_clone: ", "missing_own_write: the clone of store acme lacks this machine's own last write, commit abc made " + Time(synced)}},
		"left out": {docstore.Notice{Store: st, MovedFrom: old, LeftOut: true, Cause: docstore.CodeStoreConfigInvalid.New("it is junk", "correct it")},
			[]string{"moved: ", "left_out: store acme could not be read, so its documents may be missing from the answer: STORE_CONFIG_INVALID: it is junk; fix: correct it"}},
		"uncertain write": {docstore.Notice{Store: st, Lacks: &docstore.OwnWrite{Commit: "abc", Uncertain: true, Made: synced}},
			[]string{"missing_own_write: the clone of store acme may lack "}},
	} {
		got := StoreNotices([]docstore.Notice{tc.in})
		if len(got) != len(tc.want) {
			t.Errorf("%s: notices = %v, want %d", name, got, len(tc.want))
			continue
		}
		for i, want := range tc.want {
			if !strings.HasPrefix(got[i].String(), want) {
				t.Errorf("%s: notice = %q\nwant %q", name, got[i], want)
			}
		}
	}
}

func TestAliased(t *testing.T) {
	t.Parallel()
	plain := docstore.Store{Key: "acme-1", Name: "acme", AddressName: "acme"}
	work := docstore.Store{Key: "acme-2", Name: "acme", Alias: "work", AddressName: "work",
		Repo: docstore.Repo{Host: "github.com", Owner: "acme", Name: "docs"}}
	got := Aliased(plain, work, work)
	want := "aliased: work is this machine's alias for store acme (github.com/acme/docs); do not save an address that uses it"
	if len(got) != 1 || got[0].String() != want {
		t.Errorf("notices = %v, want only %q", got, want)
	}
}

func TestReason(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("index store acme: %w", fault.CodeNotFound.New("it is gone", "restore it"))
	if got, want := Reason(err), "NOT_FOUND: index store acme: it is gone; fix: restore it"; got != want {
		t.Errorf("Reason = %q, want %q", got, want)
	}
}
