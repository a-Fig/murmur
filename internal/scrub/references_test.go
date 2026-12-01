package scrub

import "testing"

// A key named for a reference to a secret (secretName, TOKEN_FILE, tokenEndpoint, api_key_env) with
// a plain reference as its value isn't a credential assignment (#1376). The lines are in
// references_cases_test.go.
func TestPassesReferencesToSecrets(t *testing.T) {
	for _, s := range referencePassLines() {
		if err := Check(s); err != nil {
			t.Errorf("blocked %q: %v", s, err)
		}
	}
}

// What the exception must not let through: a credential in a reference's place, in every shape and
// under every kind of name; the names ending in ID; a reference with a credential beside it; and
// a known key's format.
func TestBlocksCredentialsUnderReferenceNames(t *testing.T) {
	for _, s := range referenceBlockedLines() {
		if Check(s) == nil {
			t.Errorf("not blocked: %q", s)
		}
	}
}

// Lines that pass on main as well: no digit, so looksSecret reads them as words. Unchanged.
func TestReferencesPassedBefore(t *testing.T) {
	for _, s := range referenceUnchanged {
		if err := Check(s); err != nil {
			t.Errorf("blocked %q: %v", s, err)
		}
	}
}
