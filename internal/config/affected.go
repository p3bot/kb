package config

import (
	"slices"

	"github.com/p3bot/x/doc/docstore"
)

// InForce is a saved key of a store, and the registered stores whose value it
// now decides, which may be none.
type InForce struct {
	Key    Key
	Stores []docstore.Store
}

// AfterForget returns the saved keys that docstore could apply to the store with
// the key forgotten, whether or not another key overrode them. before and after
// are the registered stores on each side of the forget.
func (c Config) AfterForget(forgotten string, before, after []docstore.Store) []InForce {
	st, ok := byKey(forgotten, before)
	if !ok {
		return nil
	}
	var keys []Key
	for _, f := range storeFields {
		keys = append(keys, applied(st, f, before)...)
	}
	return c.inForceAmong(keys, after)
}

// AfterAlias returns the saved keys that a change to the alias of the store with
// the key changed bears on: those under the alias it no longer has, and those
// now in force for a store that they were not in force for. before and after are
// the registered stores on each side of the change.
func (c Config) AfterAlias(changed string, before, after []docstore.Store) []InForce {
	was, _ := byKey(changed, before)
	now, _ := byKey(changed, after)
	var keys []Key
	if was.Alias != "" && was.Alias != now.Alias {
		for _, f := range storeFields {
			keys = append(keys, Key{Store: was.Alias, Field: f})
		}
	}
	for _, st := range after {
		for _, f := range storeFields {
			key, _ := c.source.inForce(applied(st, f, after))
			if old, ok := byKey(st.Key, before); ok {
				if had, _ := c.source.inForce(applied(old, f, before)); had == key {
					continue
				}
			}
			keys = append(keys, key)
		}
	}
	return c.inForceAmong(keys, after)
}

// inForceAmong returns each of keys that is saved, once.
func (c Config) inForceAmong(keys []Key, stores []docstore.Store) []InForce {
	var out []InForce
	for _, key := range keys {
		if _, saved := c.source.settings[key]; !saved || slices.ContainsFunc(out, func(k InForce) bool { return k.Key == key }) {
			continue
		}
		found := InForce{Key: key}
		for _, st := range stores {
			if k, _ := c.source.inForce(applied(st, key.Field, stores)); k == key {
				found.Stores = append(found.Stores, st)
			}
		}
		out = append(out, found)
	}
	return out
}

func applied(st docstore.Store, f Field, stores []docstore.Store) []Key {
	return resolve(Key{Store: st.AddressName, Field: f}, stores).applied
}

func byKey(key string, stores []docstore.Store) (docstore.Store, bool) {
	i := slices.IndexFunc(stores, func(s docstore.Store) bool { return s.Key == key })
	if i < 0 {
		return docstore.Store{}, false
	}
	return stores[i], true
}
