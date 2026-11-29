package auth

import (
	"bytes"
	_ "embed"
)

// bundledCommonPasswords contains a pinned
// common-password dataset.
//
// See blocklist/README.md for source provenance
// and licensing information.
//
//go:embed blocklist/common-passwords.txt
var bundledCommonPasswords []byte

// isBundledBlockedPassword checks the complete
// candidate against the embedded dataset.
//
// Comparison is case-insensitive. Surrounding
// whitespace is ignored for blocklist matching
// only.
//
// The dataset remains immutable, and no password
// candidates are retained between calls.
func isBundledBlockedPassword(
	candidate []byte,
) bool {
	candidate = bytes.TrimSpace(candidate)

	if len(candidate) == 0 {
		return false
	}

	remaining := bundledCommonPasswords

	for len(remaining) > 0 {
		var entry []byte

		entry, remaining, _ = bytes.Cut(
			remaining,
			[]byte{'\n'},
		)

		entry = bytes.TrimSpace(entry)

		if len(entry) == 0 {
			continue
		}

		if bytes.EqualFold(
			candidate,
			entry,
		) {
			return true
		}
	}

	return false
}
