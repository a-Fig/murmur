package bus_test

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/bus"
)

// legacyEncoding sets each git config key named to Latin-1, as a clone set up for a legacy
// encoding has it.
func legacyEncoding(keys ...string) []string {
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(keys))}
	for i, k := range keys {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, k), fmt.Sprintf("GIT_CONFIG_VALUE_%d=ISO-8859-1", i))
	}
	return env
}

// A sealed event with text that isn't ASCII, written by a clone whose i18n.commitEncoding is
// Latin-1, reads back as the bytes that were sealed, its seal good, whatever encoding the reader's
// git prints in (#1492). So does one such a clone wrote before commits were pinned
// to UTF-8, whose header says Latin-1 over UTF-8.
func TestASealedEventSurvivesALegacyEncoding(t *testing.T) {
	ctx := context.Background()
	const dev, ref = "dev-0001", "refs/murmur/mesh/dev-0001"
	e := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: dev + "/s", To: "*",
		Subject: "café ✓ 日本語", Body: "été 🐝"}
	msg, err := bus.EncodeSealedEvent(e, bus.EventSubject, bus.NewSignKey(), dev, ref, "")
	if err != nil {
		t.Fatal(err)
	}

	writer := logRepo(t)
	writer.Git.Env = legacyEncoding("i18n.commitEncoding")
	pinned, err := writer.NewCommit(ctx, "", msg)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "--git-dir="+writer.Git.Dir, "-c", "i18n.commitEncoding=ISO-8859-1",
		"-c", "user.name=old", "-c", "user.email=old@example.invalid", "commit-tree", emptyTree(t, writer), "-F", "-")
	cmd.Stdin = strings.NewReader(msg)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("writing as a daemon from before: %v", err)
	}
	old := strings.TrimSpace(string(out))
	for sha, header := range map[string]bool{pinned: false, old: true} {
		raw, err := exec.Command("git", "--git-dir="+writer.Git.Dir, "cat-file", "commit", sha).Output()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(raw), "\nencoding ISO-8859-1\n"); got != header {
			t.Errorf("commit %s names Latin-1: %v, want %v:\n%s", sha, got, header, raw)
		}
	}

	// Read where git prints UTF-8, as it does unless told otherwise, and where it prints Latin-1.
	ways := map[string]*bus.Repo{}
	for name, env := range map[string][]string{"": nil, ", Latin-1": legacyEncoding("i18n.commitEncoding", "i18n.logOutputEncoding")} {
		g := writer.Git
		g.Env = env
		kept := &bus.Repo{Git: g}
		kept.KeepReader()
		t.Cleanup(kept.Close) // before the directory goes, which a git still running would hold
		ways["a git for each read"+name], ways["a kept git"+name] = &bus.Repo{Git: g}, kept
	}
	for way, r := range ways {
		for name, sha := range map[string]string{"pinned to UTF-8": pinned, "from before": old} {
			c, err := r.ReadCommit(ctx, sha, bus.MaxRecord)
			if err != nil {
				t.Fatalf("%s, %s: %v", way, name, err)
			}
			if c.Message != msg {
				t.Fatalf("%s, %s: read %q, sealed %q", way, name, c.Message, msg)
			}
			if st, s := bus.OpenEventSeal(c.Message, ref, ""); st != bus.Sealed || s.By != dev {
				t.Fatalf("%s, %s: seal %v %+v", way, name, st, s)
			}
			var back bus.Event
			if err := bus.Decode(c.Message, &back); err != nil || back.Subject != e.Subject || back.Body != e.Body {
				t.Fatalf("%s, %s: decoded %+v, %v", way, name, back, err)
			}
		}
	}
}
