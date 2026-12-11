package auth

import "testing"

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := NewRecoveryCodes()
	seen := map[string]bool{}
	for i, c := range codes {
		if len(c) != 11 || c[5] != '-' || !IsRecoveryCode(c) || seen[c] {
			t.Fatalf("bad code %q", c)
		}
		seen[c] = true
		// Spaces, dashes and case do not matter.
		if HashRecoveryCode(" "+c[:5]+c[6:]+" ") != hashes[i] {
			t.Fatalf("normalisation changed the hash of %q", c)
		}
	}
	for _, bad := range []string{"123456", "", "abcde-abcd", "abcde-abcd0", "abcde-abcdef"} {
		if IsRecoveryCode(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
