package helpers

import (
	"slices"
	"strings"
	"testing"
)

func TestParseSecrets(t *testing.T) {
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 40)
	got, err := ParseSecrets("API_KEYS", " "+a+" , "+b+",")
	if err != nil || !slices.Equal(got, []string{a, b}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := ParseSecrets("API_KEYS", " , "); err != nil || len(got) != 0 {
		t.Fatalf("empty value: got %v, %v", got, err)
	}
	for _, bad := range []string{"short", a + ",short", strings.Repeat("a", 20) + " " + strings.Repeat("a", 20)} {
		_, err := ParseSecrets("API_KEYS", bad)
		if err == nil {
			t.Fatalf("%q accepted", bad)
		}
		if !strings.Contains(err.Error(), "API_KEYS") || strings.Contains(err.Error(), "short") || strings.Contains(err.Error(), "aaaa") {
			t.Fatalf("error must name the variable and never its value: %v", err)
		}
	}
}
