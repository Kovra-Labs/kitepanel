package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// RecoveryCodeCount is how many single-use 2FA recovery codes a user gets.
const RecoveryCodeCount = 10

const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no 0/o/1/l/i

// NewRecoveryCodes returns codes shaped "xxxxx-xxxxx" and their storage hashes.
func NewRecoveryCodes() (codes, hashes []string) {
	for range RecoveryCodeCount {
		var sb strings.Builder
		for n := 0; n < 10; {
			var b [1]byte
			if _, err := rand.Read(b[:]); err != nil {
				panic(err)
			}
			if int(b[0]) >= 256/len(recoveryAlphabet)*len(recoveryAlphabet) {
				continue // rejection sampling: no modulo bias
			}
			if n == 5 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(b[0])%len(recoveryAlphabet)])
			n++
		}
		c := sb.String()
		codes = append(codes, c)
		hashes = append(hashes, HashRecoveryCode(c))
	}
	return codes, hashes
}

// NormalizeRecoveryCode lowercases and drops spaces and dashes; "" when it cannot be a code.
func NormalizeRecoveryCode(in string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(in) {
		switch {
		case r == '-' || r == ' ':
		case strings.ContainsRune(recoveryAlphabet, r):
			sb.WriteRune(r)
		default:
			return ""
		}
	}
	if sb.Len() != 10 {
		return ""
	}
	return sb.String()
}

// HashRecoveryCode hashes a code in its normalized form.
func HashRecoveryCode(code string) string {
	h := sha256.Sum256([]byte("kp-recovery:" + NormalizeRecoveryCode(code)))
	return hex.EncodeToString(h[:])
}

// IsRecoveryCode tells a recovery code apart from a 6-digit TOTP code.
func IsRecoveryCode(in string) bool { return NormalizeRecoveryCode(in) != "" }
