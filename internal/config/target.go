package config

import (
	"fmt"
	"slices"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docstore"
)

// target is where a key given by a user is saved, and what docstore applies.
type target struct {
	// saved is the key the setting is saved under.
	saved Key
	// owned is every key the setting may be saved under for this target alone,
	// strongest first: saved, and a copy left under an alias from when the
	// store's name was shared.
	owned []Key
	// applied is the keys docstore applies to the store, strongest first. It
	// includes a key under a name the store shares when that name addresses no
	// other store.
	applied []Key
}

// resolve finds the target of key among the registered stores. A key for no
// single store is its own target.
func resolve(key Key, stores []docstore.Store) target {
	st, ok := Addressed(key.Store, stores)
	if !ok {
		return target{saved: key, owned: []Key{key}, applied: []Key{key}}
	}
	t := target{saved: Key{Store: st.AddressName, Field: key.Field}}
	if st.Alias != "" {
		t.applied = append(t.applied, Key{Store: st.Alias, Field: key.Field})
	}
	if other, ok := Addressed(st.Name, stores); !ok || other.Key == st.Key {
		t.applied = append(t.applied, Key{Store: st.Name, Field: key.Field})
	}
	t.owned = t.applied
	if st.NonPortable() {
		t.owned = []Key{t.saved}
	}
	return t
}

// Addressed returns the one store that name means as input: an alias, or the
// name a store's addresses are written with.
func Addressed(name string, stores []docstore.Store) (docstore.Store, bool) {
	i := slices.IndexFunc(stores, func(s docstore.Store) bool {
		return name != "" && (s.Alias == name || s.AddressName == name)
	})
	if i < 0 {
		return docstore.Store{}, false
	}
	return stores[i], true
}

// unregistered reports whether key is for a store and none of stores has that
// name in any form.
func unregistered(key Key, stores []docstore.Store) bool {
	return key.Store != "" && !slices.ContainsFunc(stores, func(s docstore.Store) bool {
		return s.Name == key.Store || s.Alias == key.Store || s.AddressName == key.Store
	})
}

// checkAddressable refuses a name that several stores have and none is
// addressed by, since a setting under it would apply to all of them.
func checkAddressable(key Key, stores []docstore.Store) error {
	if _, ok := Addressed(key.Store, stores); ok {
		return nil
	}
	var aliases []string
	for _, s := range stores {
		if s.Name == key.Store {
			aliases = append(aliases, s.Alias)
		}
	}
	if len(aliases) == 0 {
		return nil
	}
	fix := fmt.Sprintf("name the store by its alias, as in %s", Key{Store: "<alias>", Field: key.Field})
	return fault.Ambiguous("store", key.Store, aliases, fix, fix)
}

// inForce returns the saved setting that decides among keys, strongest first,
// by docstore's rule: the first one saved, but a readonly of true under any.
func (s source) inForce(keys []Key) (Key, string) {
	var found Key
	var text string
	for _, k := range keys {
		v, ok := s.settings[k]
		if !ok {
			continue
		}
		if v.on {
			return k, v.text
		}
		if text == "" {
			found, text = k, v.text
		}
	}
	return found, text
}
