package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitlock"
)

func (a *app) newCreateCmd() *cobra.Command {
	var file string
	var meta []string
	cmd := &cobra.Command{
		Use:   "create <store>:<dir>/<name>",
		Short: "Start a new document, or save one whole",
		Long: `Start a document that does not exist yet, and print the path of the file to
edit. Nothing is saved until kb checkin <path>. Until then the document has an id
and no address, and its address is not reserved.

With --file, check the document in at once with that text, and print its address.
Empty text is refused. A checkin that is refused keeps the checkout, and the path
of its file is printed.

--meta gives the document metadata, which its first checkin saves. The value is
everything after the first =, taken literally. Repeat the flag for another field,
or for another item of a list; a comma never separates items. Whitespace around
an item of a list is removed, and a blank item is refused.`,
		Example: `  kb create acme:designs/login
  kb create acme:notes/standup --file notes.md --meta status=draft
  kb create acme:notes/standup --file - --meta tags=api --meta tags=auth < notes.md`,
		Args: arguments([]string{"<store>:<dir>/<name>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.create(ctx, args[0], file, meta)
		}),
	}
	cmd.Flags().StringVar(&file, "file", "", "Check in the text of this file at once, or of stdin when it is -")
	cmd.Flags().StringArrayVar(&meta, "meta", nil, "Metadata to give the document, as <field>=<value>; repeat it for more")
	return cmd
}

func (a *app) create(ctx context.Context, address, file string, meta []string) (reply, error) {
	values, err := fieldValues(meta)
	if err != nil {
		return reply{}, err
	}
	if file == "" {
		r, err := a.openReading(false)
		if err != nil {
			return reply{}, err
		}
		made, err := r.opened.Create(ctx, address, values...)
		var staged []string
		for _, v := range values {
			staged = append(staged, v.Field)
		}
		slices.Sort(staged)
		rep, outErr := r.checkedOut(ctx, made, slices.Compact(staged), err)
		return unreturned(rep, made, err), outErr
	}
	body, err := a.readBody(ctx, file)
	if err != nil {
		return reply{}, err
	}
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	made, err := r.opened.CreateWithBody(ctx, address, body, values...)
	rep, outErr := r.checkedIn(ctx, made, err)
	return unreturned(rep, made, err), outErr
}

// unreturned gives rep, the reply of a create that returned made and err, its
// interrupted fix when docstore returned no result, since a checkout can then
// exist whose path was not returned.
func unreturned[T any](rep reply, made T, err error) reply {
	if _, ok := resultOf(made, err); !ok {
		v := vocabulary()
		rep.interrupted = "run " + v.Checkouts.Expand() + "; if this command left a checkout, run " +
			v.Checkin.Expand(gitlock.Placeholder("<path>")) + " or " + v.Discard.Expand(gitlock.Placeholder("<path>")) + " on it; if not, run the command again"
	}
	return rep
}

// fieldValues parses the values of --meta.
func fieldValues(meta []string) ([]docstore.FieldValue, error) {
	var out []docstore.FieldValue
	for _, text := range meta {
		field, value, ok := strings.Cut(text, "=")
		if !ok || field == "" {
			return nil, fault.CodeInvalidArgument.New(fmt.Sprintf("--meta %q does not name a field and its value", text),
				"give --meta <field>=<value>")
		}
		out = append(out, docstore.FieldValue{Field: field, Value: value})
	}
	return out, nil
}

// readBody returns the contents of file, or of stdin when it is "-". It refuses
// empty contents, which a failed command before a pipe leaves.
func (a *app) readBody(ctx context.Context, file string) ([]byte, error) {
	var body []byte
	var err error
	if file == "-" {
		body, err = readAll(ctx, a.sys.stdin)
	} else {
		body, err = a.readFile(ctx, file)
	}
	if err == nil && len(body) == 0 {
		return nil, fault.CodeInvalidArgument.New("the text given to --file is empty",
			"check the file or the command that gives the text, or leave out --file to start the document and edit it")
	}
	return body, err
}

// readFile returns the contents of the file given to --file, which can be a pipe.
func (a *app) readFile(ctx context.Context, file string) ([]byte, error) {
	path, err := a.absolute(file)
	if err != nil {
		return nil, err
	}
	body, err := untilDone(ctx, func() ([]byte, error) { return os.ReadFile(path) })
	switch {
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return nil, err
	case errors.Is(err, fs.ErrNotExist):
		return nil, fault.CodeNotFound.New("there is no file "+path, "check the path given to --file").WithCause(err)
	case errors.Is(err, syscall.EISDIR):
		return nil, fault.CodeInvalidArgument.New(path+" is a directory", "give --file the path of one file").WithCause(err)
	case err != nil:
		return nil, fmt.Errorf("read the document's text: %w", err)
	}
	return body, nil
}

// readAll reads stdin to its end, or until ctx ends.
func readAll(ctx context.Context, stdin io.Reader) ([]byte, error) {
	return untilDone(ctx, func() ([]byte, error) {
		body, err := io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("read stdin: %w", err)
		}
		return body, nil
	})
}

// untilDone returns what read returns, or the error of ctx when that ends first.
// Opening or reading a terminal or pipe cannot be stopped, so read is then left
// to end with the process.
func untilDone(ctx context.Context, read func() ([]byte, error)) ([]byte, error) {
	type result struct {
		body []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		body, err := read()
		done <- result{body, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case got := <-done:
		return got.body, got.err
	}
}
