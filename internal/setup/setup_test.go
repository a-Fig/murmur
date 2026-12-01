package setup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/jsonedit"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/view"
)

// repo makes a git repository with the given files, and returns its root.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Git reports the real path (a temp dir may sit behind a symlink); so does Init.
	top, err := Top(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return top
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func initRepo(t *testing.T, dir string) []string {
	t.Helper()
	changed, err := Init(context.Background(), dir)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	return changed
}

// init writes the marker into both files, creating the ones that are missing, and says the repo
// uses Murmur so an agent there knows to ask its user about joining.
func TestInitWritesTheMarkerIntoBothFiles(t *testing.T) {
	// The section is a few lines that point to the pages with the detail, not the detail (Tyler,
	// 2026-10-29: 5 or 6 lines). Blank lines don't count: his wording of 2026-11-01 (#124) has one.
	n := 0
	for _, line := range strings.Split(section, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	if n > 6 {
		t.Errorf("the section is %d lines, want 6 at most:\n%s", n, section)
	}
	dir := repo(t, map[string]string{"AGENTS.md": "# Notes\nkeep this\n"})
	if changed := initRepo(t, dir); len(changed) != 2 {
		t.Fatalf("changed %q, want AGENTS.md and CLAUDE.md", changed)
	}
	agents, claude := read(t, dir, "AGENTS.md"), read(t, dir, "CLAUDE.md")
	if !strings.HasPrefix(agents, "# Notes\nkeep this\n\n"+markStart) || strings.Count(agents, markStart) != 1 {
		t.Errorf("AGENTS.md:\n%s", agents)
	}
	if claude != section {
		t.Errorf("a CLAUDE.md that didn't exist is just the section:\n%s", claude)
	}
	for _, want := range []string{"ask your user first", brand.JoinDoc, brand.UseDoc} {
		if !strings.Contains(agents, want) {
			t.Errorf("the section doesn't say %q:\n%s", want, agents)
		}
	}
	if !markedTree(dir) {
		t.Error("markedTree doesn't see the marker init wrote")
	}
	if changed := initRepo(t, dir); len(changed) != 0 {
		t.Errorf("a second init changed %q", changed)
	}
}

// The section sends agents to two pages by address. A page that isn't where the address says, or
// that has lost what the section promises of it, would leave an agent holding a link to nothing.
func TestTheAgentPagesExistAndSayWhatTheSectionPromises(t *testing.T) {
	page := func(url string) string {
		rel := url[strings.Index(url, "/main/")+len("/main/"):]
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("the section links to %s, and the repo has no such file: %v", url, err)
		}
		return string(b)
	}
	join, use := page(brand.JoinDoc), page(brand.UseDoc)
	for _, want := range []string{"Ask your user", brand.InstallSh, brand.InstallPs1, "mur version", "mur join", "mur join --leave", brand.UseDoc} {
		if !strings.Contains(join, want) {
			t.Errorf("the page on joining doesn't say %q", want)
		}
	}
	for _, want := range []string{"`who`", "`lookup`", "`status`", "`send`", "`inbox`", "Message from", "via Murmur", brand.JoinDoc} {
		if !strings.Contains(use, want) {
			t.Errorf("the page on using Murmur doesn't say %q", want)
		}
	}
	// The page on setting Murmur up is linked from the README rather than the section, and sends
	// the agent on to joining.
	setup := page(brand.SetupDoc)
	for _, want := range []string{"Ask your user", brand.InstallSh, brand.InstallPs1, "mur init", FallbackBranch, brand.JoinDoc} {
		if !strings.Contains(setup, want) {
			t.Errorf("the page on setting Murmur up doesn't say %q", want)
		}
	}
	if readme, err := os.ReadFile(filepath.Join("..", "..", "README.md")); err != nil || !strings.Contains(string(readme), brand.SetupDoc) {
		t.Errorf("the README doesn't link to the page on setting Murmur up (%v)", err)
	}
}

// The page on using Murmur quotes the turn a message arrives as. An agent that reads the
// quote and then meets a header worded differently has no way to tell Murmur's turn from a user's,
// so the quote is the turn view.Turn renders, word for word, and this fails if either one is
// reworded.
func TestTheUsePageQuotesTheTurnWordForWord(t *testing.T) {
	rel := brand.UseDoc[strings.Index(brand.UseDoc, "/main/")+len("/main/"):]
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	use := strings.ReplaceAll(string(b), "\r\n", "\n")
	turn := view.Turn(proto.MessageView{From: "dev-0001/abc123", FromName: "quiet-otter", FromAgent: "claude-code in T3", FromOwner: "smash",
		To: "dev-0002/def456", Subject: "<the subject>", Body: "<the body, if the sender wrote one>"})
	var quoted []string
	for _, line := range strings.Split(strings.TrimSuffix(turn, "\n"), "\n") {
		if line != "" {
			line = "    " + line
		}
		quoted = append(quoted, line)
	}
	if want := strings.Join(quoted, "\n"); !strings.Contains(use, want) {
		t.Errorf("the page on using Murmur doesn't quote the turn; it should contain:\n%s", want)
	}
	// A message to everyone is the one variation in the header, and the page says so.
	everyone := view.Turn(proto.MessageView{From: "dev-0001/abc123", FromName: "quiet-otter", To: "*", Subject: "x"})
	first, _, _ := strings.Cut(everyone, ":\n")
	if !strings.HasSuffix(first, ", sent to everyone") || !strings.Contains(use, ", sent to everyone") {
		t.Errorf("the page doesn't match the header of a message to everyone: %q", first)
	}
}

// A marker in either file is enough for init to count the files as having the section, and no
// marker is not.
func TestMarkedNeedsAMarker(t *testing.T) {
	if markedTree(repo(t, map[string]string{"AGENTS.md": "# Notes\n", "CLAUDE.md": "Murmur is mentioned here\n"})) {
		t.Error("a repo with no marker is marked")
	}
	if !markedTree(repo(t, map[string]string{"CLAUDE.md": markStart + "\nold\n" + markEnd + "\n"})) {
		t.Error("a repo with a marker in CLAUDE.md isn't marked")
	}
}

// A repo set up by an older init gets the current section in place of its old one, and nothing
// around it changes.
func TestInitRewritesTheSectionInPlace(t *testing.T) {
	old := "before\n\n" + markStart + "\n- call `claims`, then `claim` what you take\n" + markEnd + "\nafter\n"
	dir := repo(t, map[string]string{"AGENTS.md": old, "CLAUDE.md": "mine\n"})
	initRepo(t, dir)
	if want := "before\n\n" + section + "after\n"; read(t, dir, "AGENTS.md") != want {
		t.Errorf("AGENTS.md:\n%s\nwant:\n%s", read(t, dir, "AGENTS.md"), want)
	}
	if want := "mine\n\n" + section; read(t, dir, "CLAUDE.md") != want {
		t.Errorf("CLAUDE.md:\n%s", read(t, dir, "CLAUDE.md"))
	}
	if changed := initRepo(t, dir); len(changed) != 0 {
		t.Errorf("a second init changed %q", changed)
	}
}

func TestInitKeepsCRLF(t *testing.T) {
	old := "before\r\n\r\n" + markStart + "\r\nold\r\n" + markEnd + "\r\nafter\r\n"
	dir := repo(t, map[string]string{"AGENTS.md": old})
	initRepo(t, dir)
	got := read(t, dir, "AGENTS.md")
	if strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Errorf("mixed line endings:\n%q", got)
	}
	if changed := initRepo(t, dir); len(changed) != 0 {
		t.Errorf("a second init changed %q", changed)
	}
}

// A file's line ending decides the section's and the blank line before it, whatever the file ends in.
func TestInitSeparatesTheSectionInTheFilesLineEnding(t *testing.T) {
	crlf := strings.ReplaceAll(section, "\n", "\r\n")
	for _, c := range []struct{ name, old, want string }{
		{"CRLF, no final newline", "mine\r\nmore", "mine\r\nmore\r\n\r\n" + crlf},
		{"CRLF, one newline", "mine\r\n", "mine\r\n\r\n" + crlf},
		{"CRLF, two newlines", "mine\r\n\r\n", "mine\r\n\r\n" + crlf},
		{"LF, no final newline", "mine\nmore", "mine\nmore\n\n" + section},
		{"LF, one newline", "mine\n", "mine\n\n" + section},
		{"LF, two newlines", "mine\n\n", "mine\n\n" + section},
		{"mixed, CRLF first, ends in LF", "a\r\nb\n", "a\r\nb\n\r\n" + crlf},
		{"empty file", "", section},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := repo(t, map[string]string{"AGENTS.md": c.old})
			initRepo(t, dir)
			if got := read(t, dir, "AGENTS.md"); got != c.want {
				t.Errorf("got %q\nwant %q", got, c.want)
			}
			if changed := initRepo(t, dir); len(changed) != 0 {
				t.Errorf("a second init changed %q", changed)
			}
		})
	}
}

// A section whose end marker was deleted by hand is left as it is.
func TestInitLeavesABrokenSection(t *testing.T) {
	old := markStart + "\nhand-edited, no end marker\n"
	dir := repo(t, map[string]string{"AGENTS.md": old})
	initRepo(t, dir)
	if got := read(t, dir, "AGENTS.md"); got != old {
		t.Errorf("changed:\n%s", got)
	}
}

// RemoveHooks takes Murmur's hook off every event it is on (join and uninstall use it on the
// user's own settings), along with the events it leaves empty, and keeps what isn't Murmur's.
func TestRemoveHooksTakesTheHookFromEveryEvent(t *testing.T) {
	var events []string
	for _, ev := range HookEvents {
		events = append(events, `"`+ev.Name+`": [{"hooks": [{"type": "command", "command": "mur hook"}]}]`)
	}
	raw := []byte(`{
  "permissions": {"allow": ["Bash(go test:*)"]},
  "hooks": {
    ` + strings.Join(events, ",\n    ") + `,
    "Notification": [{"hooks": [{"type": "command", "command": "other-tool"}]}],
    "PostToolUse": [{"hooks": [{"type": "command", "command": "other mur hook"}]}]
  }
}`)
	cfg, err := jsonedit.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !RemoveHooks(cfg) {
		t.Fatal("RemoveHooks found no hook")
	}
	out, err := jsonedit.Format(cfg, raw)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if strings.Contains(got, `"mur hook"`) {
		t.Errorf("Murmur's hook is still there:\n%s", got)
	}
	for _, kept := range []string{"Bash(go test:*)", "other-tool", "other mur hook"} {
		if !strings.Contains(got, kept) {
			t.Errorf("lost %q:\n%s", kept, got)
		}
	}
	for _, ev := range HookEvents {
		if ev.Name != "PostToolUse" && strings.Contains(got, `"`+ev.Name+`"`) {
			t.Errorf("an empty %s is left:\n%s", ev.Name, got)
		}
	}
}

// What join writes is recognised, wherever the binary is, and nothing else is.
func TestIsHookCommand(t *testing.T) {
	for command, want := range map[string]bool{
		"mur hook":                        true,
		`"C:/Users/a b/bin/mur.exe" hook`: true,
		`"/home/a/.local/bin/mur" hook`:   true,
		`"/home/a/\$tools/mur" hook`:      true,
		`"/home/a/\"q\"/mur" hook`:        true,
		"/usr/local/bin/mur hook":         true,
		"mur hook --extra":                false,
		"mur who":                         false,
		"other mur hook":                  false,
		`"/home/a/bin/not-mur" hook`:      false,
		`"unterminated mur hook`:          false,
		"":                                false,
	} {
		if got := IsHookCommand(command); got != want {
			t.Errorf("IsHookCommand(%q) = %v, want %v", command, got, want)
		}
	}
}

// A shell runs the hook command, so a path with a space, a dollar sign, a backtick or a quote in
// it must reach the binary as written: HookCommand is run through a real shell here, and then
// recognised again by IsHookCommand (Codex review, 2026-10-29).
func TestHookCommandReachesTheBinaryThroughAShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh to run the command in")
	}
	names := []string{"a b", "$HOME", "x`echo wrong`", "$(echo wrong)", `back\slash`}
	if runtime.GOOS != "windows" {
		names = append(names, `q"uote`) // not a legal file name there
	}
	for _, name := range names {
		bin := filepath.Join(t.TempDir(), name, "mur")
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho ran\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		command := HookCommand(bin)
		out, err := exec.Command(sh, "-c", command).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ran" {
			t.Errorf("%s: the shell ran something else: %q, %v\n%s", name, command, err, out)
		}
		if !IsHookCommand(command) {
			t.Errorf("%s: %q isn't recognised as Murmur's hook", name, command)
		}
	}
}

// On Windows the hook's path has forward slashes, which bash reads and a backslash it would not.
func TestHookCommandUsesForwardSlashesOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows paths have backslashes to convert")
	}
	if got, want := HookCommand(`C:\Users\a b\bin\mur.exe`), `"C:/Users/a b/bin/mur.exe" hook`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
