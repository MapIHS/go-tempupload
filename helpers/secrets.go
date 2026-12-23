package helpers

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"strings"
	"unicode"
)

const minSecretLength = 32

// ParseSecrets reads comma-separated secrets; more than one allows rotation
// without downtime. Errors name the variable, never its value.
func ParseSecrets(name, value string) ([]string, error) {
	var secrets []string
	for _, secret := range strings.Split(value, ",") {
		secret = strings.TrimSpace(secret)
		if secret == "" {
			continue
		}
		if len(secret) < minSecretLength || strings.ContainsFunc(secret, unicode.IsSpace) {
			return nil, fmt.Errorf("%s entries need at least %d characters without whitespace", name, minSecretLength)
		}
		secrets = append(secrets, secret)
	}
	return secrets, nil
}

// SecretMatcher compares fixed-length digests in constant time. With no
// secrets nothing matches.
func SecretMatcher(secrets []string) func(provided string) bool {
	expected := make([][sha256.Size]byte, len(secrets))
	for i, secret := range secrets {
		expected[i] = sha256.Sum256([]byte(secret))
	}
	return func(provided string) bool {
		candidate := sha256.Sum256([]byte(provided))
		valid := 0
		for i := range expected {
			valid |= subtle.ConstantTimeCompare(candidate[:], expected[i][:])
		}
		return valid == 1
	}
}
