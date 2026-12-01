package web

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func (f *fakeSource) Health(ctx context.Context) (Health, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Health{At: time.Now(), Sync: SyncHealth{LastOKAge: -1, Failures: 3,
		LastError: &HealthError{Class: ErrDNS, Message: "fatal: Could not resolve host: github.com"}}}, nil
}

// The health snapshot is under /api/, so behind the page's token (TestTokenRequired), and answers
// with an empty list of refs, not null, so the page needn't tell the two apart.
func TestHealthSnapshot(t *testing.T) {
	h := start(t, newFake(), noPRs)
	resp := h.ok("GET", "/api/health", "")
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
	noCORS(t, resp)
	b, _ := io.ReadAll(resp.Body)
	for _, want := range []string{`"class":"dns"`, `"consecutiveFailures":3`, `"lastOKAgeSeconds":-1`, `"refs":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the snapshot has no %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), `"lastOK"`) {
		t.Errorf("a sync that never worked has a time:\n%s", b)
	}
}
