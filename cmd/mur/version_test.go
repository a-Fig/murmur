package main

import "testing"

// The first line of `mur version` is read by running daemons, older releases' included, before they
// restart onto a new binary (update.binaryVersion, update.printedVersion): "mur", one space, the
// version, nothing more. A change here leaves them waiting on a binary that runs fine (#1375).
func TestVersionLineKeepsItsForm(t *testing.T) {
	for v, want := range map[string]string{"0.9.1": "mur 0.9.1", "1.0.0-rc.2": "mur 1.0.0-rc.2"} {
		if got := versionLine(v); got != want {
			t.Errorf("versionLine(%q) = %q, want %q", v, got, want)
		}
	}
}
