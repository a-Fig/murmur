package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A received file is written under a hidden .part-* name in the folder sessions read, not beside
// its own name, and a .part-* file a killed daemon left there is swept once it is stale.
func TestAReceivedFileIsWrittenUnderAHiddenName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stale := filepath.Join(dir, ".part-123")
	if err := os.WriteFile(stale, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if err := saveFile(dir, "build.log", []byte("whole")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "build.log")); string(b) != "whole" {
		t.Errorf("build.log holds %q", b)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the stale .part-* file is still there: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("the folder holds %v, want build.log alone", names)
	}
}
