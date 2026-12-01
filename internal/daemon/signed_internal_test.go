package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Where this device's sealing begins is saved before anything uses it: a save that fails leaves it
// unchosen, so no event is sealed and no presence says it, and the next try chooses it, as a start
// after a stop between the two would.
func TestWhereSealingBeginsIsSavedFirst(t *testing.T) {
	t.Parallel()
	d, _ := namedDaemon(t)
	ready := func() bool {
		select {
		case <-d.signReady:
			return true
		default:
			return false
		}
	}
	blocked := filepath.Join(d.dir, "state.json.tmp")
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.chooseSigning(context.Background(), "")
	if d.st.SignsAfter != nil || ready() {
		t.Fatalf("with the save failing, it is chosen: %v, ready %v", d.st.SignsAfter, ready())
	}
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	d.chooseSigning(context.Background(), "")
	if d.st.SignsAfter == nil || *d.st.SignsAfter != "" || !ready() {
		t.Fatalf("saved, it is %v, ready %v; want the start of the log", d.st.SignsAfter, ready())
	}
	var saved struct {
		SignsAfter *string `json:"signsAfter"`
	}
	b, err := os.ReadFile(d.statePath())
	if err != nil || json.Unmarshal(b, &saved) != nil || saved.SignsAfter == nil || *saved.SignsAfter != "" {
		t.Fatalf("state.json has %s (%v)", b, err)
	}
}
