package setup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/client"
	"github.com/a-Fig/murmur/internal/setup"
)

// Outside a repository a command says so. Inside one whose config git can't read, it says what git
// said, not that there is no repository (#1695).
func TestABrokenGitConfigIsNotCalledNoRepository(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	broken := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(broken, []byte("[broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const none = "not inside a git repository"
	for _, tc := range []struct{ name, dir, config, want string }{
		{"no repository", t.TempDir(), os.DevNull, none},
		{"a broken config", repo, broken, "bad config line 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", tc.config)
			_, top := setup.Top(t.Context(), tc.dir)
			_, gitDir := client.FindGitDir(t.Context(), tc.dir)
			for what, err := range map[string]error{"Top": top, "FindGitDir": gitDir} {
				if err == nil || !strings.Contains(err.Error(), tc.want) || tc.want != none && strings.Contains(err.Error(), none) {
					t.Errorf("%s: %v, want it to say %q", what, err, tc.want)
				}
			}
		})
	}
}
