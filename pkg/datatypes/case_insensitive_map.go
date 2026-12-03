package datatypes

import "strings"

// CaseInsensitiveMap is a map with string keys and generic type values.
// T is the generic type for the map's values.
type CaseInsensitiveMap[T any] map[string]T

// Lookup searches the map for the given key in a case-insensitive manner.
// If several spellings exist, Lookup prefers the exact key, then the lowercase
// key, then the lexicographically first matching key.
func (m CaseInsensitiveMap[T]) Lookup(key string) (T, bool) {
	if value, found := m[key]; found {
		return value, true
	}
	lower := strings.ToLower(key)
	if value, found := m[lower]; found {
		return value, true
	}
	var match string
	var value T
	var found bool
	for stored, entry := range m {
		if strings.ToLower(stored) == lower && (!found || stored < match) {
			match, value, found = stored, entry, true
		}
	}
	return value, found
}

// Delete removes all entries matching the given key case-insensitively.
func (m CaseInsensitiveMap[T]) Delete(key string) {
	lower := strings.ToLower(key)
	for stored := range m {
		if strings.ToLower(stored) == lower {
			delete(m, stored)
		}
	}
}
