package render

import (
	"fmt"
	"time"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docstore"
)

// Token starts a notice and says what kind it is. The tokens are part of kb's
// contract.
type Token string

// The tokens.
const (
	TokenAdded           Token = "added"
	TokenAlias           Token = "alias"
	TokenAliased         Token = "aliased"
	TokenCheckedOut      Token = "checked_out"
	TokenCommitted       Token = "committed"
	TokenCreated         Token = "created"
	TokenExisting        Token = "existing"
	TokenHealthy         Token = "healthy"
	TokenIncomplete      Token = "incomplete"
	TokenLeftOut         Token = "left_out"
	TokenLiveCheckout    Token = "live_checkout"
	TokenLockListFailed  Token = "lock_list_failed"
	TokenMissingOwnWrite Token = "missing_own_write"
	TokenMoved           Token = "moved"
	TokenNew             Token = "new"
	TokenNotInstalled    Token = "not_installed"
	TokenPublic          Token = "public"
	TokenRateLimitWait   Token = "rate_limit_wait"
	TokenRebased         Token = "rebased"
	TokenReferencedBy    Token = "referenced_by"
	TokenRegisterFailed  Token = "register_failed"
	TokenReindexFailed   Token = "reindex_failed"
	TokenReleased        Token = "released"
	TokenRelocated       Token = "relocated"
	TokenRemoved         Token = "removed"
	TokenReplaced        Token = "replaced"
	TokenResolved        Token = "resolved"
	TokenSettings        Token = "settings"
	TokenStaged          Token = "staged"
	TokenStaleClone      Token = "stale_clone"
	TokenSyncFailed      Token = "sync_failed"
	TokenUnchanged       Token = "unchanged"
	TokenUnlocked        Token = "unlocked"
	TokenUnregistered    Token = "unregistered"
)

// Notice is one line on stderr about a result.
type Notice struct {
	Token   Token
	Message string
}

// Noticef returns the notice of token with a formatted message.
func Noticef(token Token, format string, args ...any) Notice {
	return Notice{Token: token, Message: fmt.Sprintf(format, args...)}
}

func (n Notice) String() string { return string(n.Token) + ": " + n.Message }

// Reason is an error as a notice quotes it: its code, its message, and its fix.
func Reason(err error) string {
	p := fault.Payload(err)
	return p.Code + ": " + p.Message + "; fix: " + p.Fix
}

// RateLimitWait says that a command waits for the host's rate limit.
func RateLimitWait(wait time.Duration) Notice {
	return Noticef(TokenRateLimitWait, "GitHub limited the rate of requests; the command waits %s, then goes on by itself",
		duration.Format(wait))
}

// StoreNotices returns the notices of what an operation found of the stores it
// used.
func StoreNotices(found []docstore.Notice) []Notice {
	var out []Notice
	for _, n := range found {
		if n.MovedFrom != (docstore.Repo{}) {
			out = append(out, Moved(n.Store, n.MovedFrom))
		}
		switch {
		case n.LeftOut:
			out = append(out, leftOut(n))
		case n.Cause != nil:
			out = append(out, notReached(n))
		}
		if n.Lacks != nil {
			out = append(out, missingOwnWrite(n.Store, *n.Lacks))
		}
	}
	return out
}

// Moved says that the repository of st was found at a new address.
func Moved(st docstore.Store, from docstore.Repo) Notice {
	return Noticef(TokenMoved, "store %s moved from %s to %s; its document addresses are unchanged",
		st.AddressName, from, st.Repo)
}

func leftOut(n docstore.Notice) Notice {
	return Noticef(TokenLeftOut, "store %s could not be read, so its documents may be missing from the answer: %s",
		n.Store.AddressName, Reason(n.Cause))
}

func notReached(n docstore.Notice) Notice {
	synced := "never synced"
	if !n.LastSync.IsZero() {
		synced = "last synced " + Time(n.LastSync)
	}
	if fault.Payload(n.Cause).Code == docstore.CodeRepoReplaced.String() {
		return Noticef(TokenReplaced, "another repository now holds the address of store %s, %s; "+
			"reads come from the clone as of its last sync (%s), and every write is refused",
			n.Store.AddressName, n.Store.Repo, synced)
	}
	return Noticef(TokenStaleClone, "store %s was read from its clone, %s: %v", n.Store.AddressName, synced, n.Cause)
}

func missingOwnWrite(st docstore.Store, w docstore.OwnWrite) Notice {
	verb := "lacks"
	if w.Uncertain {
		verb = "may lack"
	}
	return Noticef(TokenMissingOwnWrite, "the clone of store %s %s this machine's own last write, commit %s made %s",
		st.AddressName, verb, w.Commit, Time(w.Made))
}

// Aliased returns one notice for each of stores whose addresses are printed with
// its alias, which mean nothing on another machine.
func Aliased(stores ...docstore.Store) []Notice {
	var out []Notice
	seen := map[string]bool{}
	for _, st := range stores {
		if !st.NonPortable() || seen[st.Key] {
			continue
		}
		seen[st.Key] = true
		where := "a local store"
		if st.Repo != (docstore.Repo{}) {
			where = st.Repo.String()
		}
		out = append(out, Noticef(TokenAliased, "%s is this machine's alias for store %s (%s); do not save an address that uses it",
			st.Alias, st.Name, where))
	}
	return out
}
