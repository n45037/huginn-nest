// Package id generates opaque, type-prefixed ULID identifiers.
package id

import (
	"crypto/rand"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// New returns prefix_ plus a 26-character ULID, for example nst_01J....
func New(prefix string) (string, error) {
	if !validPrefix(prefix) {
		return "", fmt.Errorf("id prefix %q must match [a-z][a-z0-9]*", prefix)
	}

	value, err := ulid.New(ulid.Timestamp(time.Now().UTC()), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate %s id: %w", prefix, err)
	}
	return prefix + "_" + value.String(), nil
}

func validPrefix(prefix string) bool {
	if prefix == "" {
		return false
	}
	for i, r := range prefix {
		switch {
		case r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}
