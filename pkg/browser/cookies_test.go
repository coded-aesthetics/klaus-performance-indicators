package browser

import (
	"strings"
	"testing"
)

func TestReadClaudeCookies(t *testing.T) {
	cookies, err := ReadClaudeCookies()
	if err != nil {
		t.Fatalf("ReadClaudeCookies: %v", err)
	}
	if !strings.Contains(cookies, "sessionKey=") {
		t.Errorf("expected sessionKey in cookies, got: %s", cookies[:min(100, len(cookies))])
	}
	names := []string{}
	for _, p := range strings.Split(cookies, "; ") {
		if i := strings.IndexByte(p, '='); i > 0 {
			names = append(names, p[:i])
		}
	}
	t.Logf("found %d cookies: %v", len(names), names)
}
