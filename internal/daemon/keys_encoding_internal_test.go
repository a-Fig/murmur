package daemon

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
)

// A device's presence sealed with text that isn't ASCII, in a commit a clone set to Latin-1 labelled
// so, still says the device published keys, whatever encoding git prints in (#1492).
func TestSealedLocallyReadsTheBytesSealed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"--git-dir=" + dir}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "init", "-q", "--bare", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	const dev = "dev-0001"
	ref := brand.PresencePrefix + dev
	msg, err := bus.EncodeSealed(map[string]string{"host": "café ✓ 日本語"}, "presence", bus.NewSignKey(), dev, ref)
	if err != nil {
		t.Fatal(err)
	}
	tree := git("", "hash-object", "-t", "tree", "-w", "--stdin")
	sha := git(msg, "-c", "i18n.commitEncoding=ISO-8859-1", "-c", "user.name=old", "-c", "user.email=old@example.invalid",
		"commit-tree", tree, "-F", "-")
	git("", "update-ref", ref, sha)

	// Read where git prints UTF-8, as it does unless told otherwise, and where it prints Latin-1.
	for _, env := range [][]string{nil, {"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=i18n.logOutputEncoding",
		"GIT_CONFIG_VALUE_0=ISO-8859-1"}} {
		if !sealedLocally(context.Background(), gitx.Git{Dir: dir, Env: env})(dev) {
			t.Fatalf("with %v, the presence's seal didn't hold", env)
		}
	}
}
