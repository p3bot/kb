package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/git/gitcli"
)

// Field is a setting's name, without the store it is for.
type Field string

// The fields.
const (
	AuthorName     Field = "author.name"
	AuthorEmail    Field = "author.email"
	SyncTTL        Field = "sync-ttl"
	LockAgeWarning Field = "lock-age-warning"
	ReadOnly       Field = "readonly"
)

const storesLabel = "stores"

var (
	machineFields = []Field{AuthorName, AuthorEmail, SyncTTL, LockAgeWarning}
	storeFields   = []Field{SyncTTL, AuthorName, AuthorEmail, ReadOnly}
)

// Key names one setting: Field for the whole machine when Store is empty, else
// for the store of that name or alias.
type Key struct {
	Store string
	Field Field
}

// String returns the key as a user writes it.
func (k Key) String() string {
	if k.Store == "" {
		return string(k.Field)
	}
	return storesLabel + "." + k.Store + "." + string(k.Field)
}

// ParseKey returns the key that s names. A key that is not accepted is
// NOT_FOUND, and one with a malformed store name is INVALID_ARGUMENT.
func ParseKey(s string) (Key, error) {
	path := strings.Split(s, ".")
	key, kind := classify(path)
	if kind != pathSetting {
		return Key{}, fault.CodeNotFound.New(fmt.Sprintf("no config key is named %q", s),
			"use one of the accepted keys, with a store's name or alias in place of <name>").
			WithValidValues(acceptedKeys()...)
	}
	if path[0] == storesLabel {
		if err := docaddress.CheckStoreName(key.Store); err != nil {
			return Key{}, fault.CodeInvalidArgument.New(fmt.Sprintf("the store name in %q is not valid: %v", s, err),
				fmt.Sprintf("use lowercase letters and digits in hyphen-separated words, 1 to %d characters", docaddress.StoreNameMax)).
				WithCause(err)
		}
	}
	return key, nil
}

func acceptedKeys() []string {
	var keys []string
	for _, f := range machineFields {
		keys = append(keys, Key{Field: f}.String())
	}
	for _, f := range storeFields {
		keys = append(keys, Key{Store: "<name>", Field: f}.String())
	}
	return keys
}

type pathKind int

const (
	pathUnknown pathKind = iota
	pathStruct
	pathSetting
)

// classify says what the labels of path lead to. It does not check the store
// name in them.
func classify(path []string) (Key, pathKind) {
	fields, store := machineFields, ""
	if path[0] == storesLabel {
		if len(path) <= 2 {
			return Key{}, pathStruct
		}
		fields, store, path = storeFields, path[1], path[2:]
	}
	for _, f := range fields {
		labels := strings.Split(string(f), ".")
		if slices.Equal(path, labels) {
			return Key{Store: store, Field: f}, pathSetting
		}
		if len(path) < len(labels) && slices.Equal(path, labels[:len(path)]) {
			return Key{}, pathStruct
		}
	}
	return Key{}, pathUnknown
}

// value is a valid value of a setting: its text as saved, and what the text
// means for a field that is not a string.
type value struct {
	text string
	age  time.Duration
	on   bool
}

func parseValue(f Field, text string) (value, error) {
	v := value{text: text}
	switch f {
	case AuthorName, AuthorEmail:
		// git records a blank email as none, and refuses a blank name, which x's
		// rule does not check.
		if strings.TrimSpace(text) == "" {
			return value{}, errors.New("the value is empty or blank")
		}
		if !utf8.ValidString(text) {
			return value{}, errors.New("the value is not valid UTF-8")
		}
		// The rule is the same for both fields, so the value stands in for each.
		if err := (gitcli.Signature{Name: text, Email: text}).Validate(); err != nil {
			return value{}, err
		}
	case SyncTTL, LockAgeWarning:
		age, err := duration.Parse(text)
		if err != nil {
			return value{}, err
		}
		v.age = age
	case ReadOnly:
		if text != "true" && text != "false" {
			return value{}, errors.New("the value is not true or false")
		}
		v.on = text == "true"
	}
	return v, nil
}

func errValue(key Key, cause error) error {
	var fix string
	switch key.Field {
	case AuthorName, AuthorEmail:
		fix = "give a value that is not blank and has no <, >, or line break in it, or run kb config unset " + key.String()
	case SyncTTL, LockAgeWarning:
		fix = "give a duration such as 30s, 10m, 1h30m, or 7d, or 0"
	case ReadOnly:
		fix = "give true or false"
	}
	err := fault.CodeInvalidArgument.New(fmt.Sprintf("invalid value for %s: %v", key, cause), fix).WithCause(cause)
	if key.Field == ReadOnly {
		err = err.WithValidValues("true", "false")
	}
	return err
}
