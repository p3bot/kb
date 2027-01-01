package config

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/git/gitcli"
)

// Field is a setting's name, which is also its path in the file.
type Field string

// The settings of the whole machine.
const (
	AuthorName     Field = "author.name"
	AuthorEmail    Field = "author.email"
	SyncTTL        Field = "sync-ttl"
	LockAgeWarning Field = "lock-age-warning"
)

// Fields returns every setting of the whole machine.
func Fields() []Field { return []Field{AuthorName, AuthorEmail, SyncTTL, LockAgeWarning} }

type pathKind int

const (
	pathUnknown pathKind = iota
	pathStruct
	pathSetting
)

// classify says what the labels of path lead to.
func classify(path []string) (Field, pathKind) {
	given := strings.Join(path, ".")
	for _, f := range Fields() {
		// A label with a dot in it is no path, though it reads as one once joined.
		if given == string(f) && len(path) == len(strings.Split(given, ".")) {
			return f, pathSetting
		}
		if len(path) == 1 && strings.HasPrefix(string(f), given+".") {
			return "", pathStruct
		}
	}
	return "", pathUnknown
}

// Value is a valid value of a setting: its text, and the duration that it means
// for a field that holds one.
type Value struct {
	Text string
	Age  time.Duration
}

// Parse returns the value that text is for f. key is the setting as the user
// named it, for the INVALID_ARGUMENT of a text that is no value.
func (f Field) Parse(key, text string) (Value, error) {
	v, err := f.parse(text)
	if err == nil {
		return v, nil
	}
	fix := "give a value that is not blank and has no <, >, or line break in it, or run kb config unset " + key
	if f == SyncTTL || f == LockAgeWarning {
		fix = "give a duration such as 30s, 10m, 1h30m, or 7d, or 0"
	}
	return Value{}, fault.CodeInvalidArgument.New(fmt.Sprintf("invalid value for %s: %v", key, err), fix).WithCause(err)
}

func (f Field) parse(text string) (Value, error) {
	v := Value{Text: text}
	switch f {
	case AuthorName, AuthorEmail:
		// git records a blank email as none, and refuses a blank name, which x's
		// rule does not check.
		if strings.TrimSpace(text) == "" {
			return Value{}, errors.New("the value is empty or blank")
		}
		if !utf8.ValidString(text) {
			return Value{}, errors.New("the value is not valid UTF-8")
		}
		// The rule is the same for both fields, so the value stands in for each.
		if err := (gitcli.Signature{Name: text, Email: text}).Validate(); err != nil {
			return Value{}, err
		}
	case SyncTTL, LockAgeWarning:
		age, err := duration.Parse(text)
		if err != nil {
			return Value{}, err
		}
		v.Age = age
	}
	return v, nil
}
