package cli

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/githost"
)

// limited is docstore whose List first does what before does.
type limited struct {
	stores
	before func()
}

func (l limited) List(ctx context.Context, req docstore.ListRequest) (docstore.Page[docstore.Entry], error) {
	l.before()
	return l.stores.List(ctx, req)
}

func TestRateLimitWaitIsPrintedAsItStarts(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	plain := l.run("list", "acme:", "--limit", "1")

	const first = "rate_limit_wait: GitHub limited the rate of requests; the command waits 45s, then goes on by itself\n"
	const second = "rate_limit_wait: GitHub limited the rate of requests; the command waits 1m, then goes on by itself\n"
	var stdout, stderr bytes.Buffer
	l.open = func(opts docstore.Options) (stores, error) {
		if opts.Trace != nil {
			t.Error("a trace is set without --debug")
		}
		opened, err := openDocstore(opts)
		return limited{opened, func() {
			opts.RateLimitWait(githost.RateLimitWait{Op: "read refs", Duration: 44*time.Second + time.Millisecond})
			if stderr.String() != first {
				t.Errorf("stderr as the wait starts = %q, want %q", stderr.String(), first)
			}
			opts.RateLimitWait(githost.RateLimitWait{Op: "read refs", Duration: time.Minute})
		}}, err
	}
	a := newApp(l.system(&stdout, &stderr))
	if err := a.execute(context.Background(), a.newRoot(), []string{"list", "acme:", "--limit", "1"}); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != plain.stdout || stderr.String() != first+second+plain.stderr {
		t.Errorf("stdout %q, stderr %q, want what %+v holds after one line for each wait", stdout.String(), stderr.String(), plain)
	}
}

func TestDebugShowsHTTPStatus(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.open = func(opts docstore.Options) (stores, error) {
		opened, err := openDocstore(opts)
		return limited{opened, func() {
			opts.Trace(githost.Event{Name: "github POST /graphql", Duration: time.Second, Status: 403})
			opts.Trace(githost.Event{Name: "no reply", Duration: time.Second})
		}}, err
	}
	got := l.run("list", "acme:", "--debug")
	has(t, got, `msg="github POST /graphql" duration=1s status=403`+"\n", `msg="no reply" duration=1s`+"\n")
}
