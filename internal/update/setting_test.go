package update

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// global gives the test a global git config of its own, with one unrelated key in it, so that
// nothing here can read or write the real user's: HOME, XDG_CONFIG_HOME and GIT_CONFIG_GLOBAL all
// point into a temporary directory.
func global(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	path := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(path, []byte("[user]\n\tname = Ada\n[murmur]\n\tother = kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", path)
	return path
}

func gitConfig(t *testing.T, args ...string) {
	t.Helper()
	if b, err := exec.Command("git", append([]string{"config"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git config %v: %s: %v", args, b, err)
	}
}

func noEnv(string) string { return "" }

// Read says what the global git config chooses and what applies in the clone, and why they
// differ when they do, and what it says applies is what the updater does (Off, Prerelease).
func TestReadSetting(t *testing.T) {
	for _, c := range []struct {
		name            string
		global, local   [][2]string
		env             string
		choice, applies string
		why             string
	}{
		{name: "nothing set", choice: "on", applies: "on"},
		{name: "off", global: [][2]string{{"murmur.update", "false"}}, choice: "off", applies: "off"},
		{name: "off as git spells a bool", global: [][2]string{{"murmur.update", "no"}}, choice: "off", applies: "off"},
		{name: "an empty value is false to git", global: [][2]string{{"murmur.update", ""}}, choice: "off", applies: "off"},
		{name: "00 is false to git", global: [][2]string{{"murmur.update", "00"}}, choice: "off", applies: "off"},
		{name: "a value git can't read as a bool, last", global: [][2]string{{"murmur.update", "false"}}, local: [][2]string{{"murmur.update", "maybe"}}, choice: "off", applies: "on",
			why: "On here: this repo's git config sets murmur.update."},
		{name: "a value git can't read as a bool, first", global: [][2]string{{"murmur.update", "maybe"}}, local: [][2]string{{"murmur.update", "false"}}, choice: "on", applies: "off",
			why: "Off here: this repo's git config sets murmur.update."},
		{name: "nightly", global: [][2]string{{"murmur.channel", "prerelease"}}, choice: "nightly", applies: "nightly"},
		{name: "nightly, held by a return to stable", global: [][2]string{{"murmur.channel", "prerelease-held"}}, choice: "nightly", applies: "nightly"},
		{name: "off beats a channel", global: [][2]string{{"murmur.update", "false"}, {"murmur.channel", "prerelease"}}, choice: "off", applies: "off"},
		{name: "the repo turns it off", local: [][2]string{{"murmur.update", "false"}}, choice: "on", applies: "off",
			why: "Off here: this repo's git config sets murmur.update."},
		{name: "the repo turns it on", global: [][2]string{{"murmur.update", "false"}}, local: [][2]string{{"murmur.update", "true"}}, choice: "off", applies: "on",
			why: "On here: this repo's git config sets murmur.update."},
		{name: "the repo takes nightlies", local: [][2]string{{"murmur.channel", "prerelease"}}, choice: "on", applies: "nightly",
			why: "Nightly here: this repo's git config sets murmur.channel."},
		{name: "the repo stays stable", global: [][2]string{{"murmur.channel", "prerelease"}}, local: [][2]string{{"murmur.channel", "stable"}}, choice: "nightly", applies: "on",
			why: "On here: this repo's git config sets murmur.channel."},
		{name: "the repo agrees", global: [][2]string{{"murmur.update", "false"}}, local: [][2]string{{"murmur.update", "false"}}, choice: "off", applies: "off"},
		{name: "MURMUR_NO_UPDATE", env: "1", global: [][2]string{{"murmur.channel", "prerelease"}}, choice: "nightly", applies: "off",
			why: "Off here: MURMUR_NO_UPDATE is set."},
		{name: "MURMUR_NO_UPDATE=0", env: "0", choice: "on", applies: "on"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := global(t)
			gitDir := repo(t)
			for _, kv := range c.global {
				gitConfig(t, "--file", path, kv[0], kv[1])
			}
			for _, kv := range c.local {
				gitConfig(t, "--file", filepath.Join(gitDir, "config"), kv[0], kv[1])
			}
			getenv := func(k string) string {
				if k == "MURMUR_NO_UPDATE" {
					return c.env
				}
				return ""
			}
			ctx := context.Background()
			s := Read(ctx, getenv, gitDir, "1.2.3")
			if s.Choice != c.choice || s.Effective != c.applies || s.Why != c.why {
				t.Fatalf("got %+v, want choice %s, applies %s, why %q", s, c.choice, c.applies, c.why)
			}
			if off := Off(ctx, getenv, gitDir); off != (s.Effective == ChoiceOff) {
				t.Errorf("Off says %v where Read says %s", off, s.Effective)
			}
			if pre := Prerelease(ctx, gitDir); !Off(ctx, getenv, gitDir) && pre != (s.Effective == ChoiceNightly) {
				t.Errorf("Prerelease says %v where Read says %s", pre, s.Effective)
			}
		})
	}
}

// A git config that can't be read may be the one that turns updates off, so nothing installs until
// it can be, and the page says why.
func TestAnUnreadableConfigIsOff(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	ctx := context.Background()
	gitConfig(t, "--file", path, updateKey, "false")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, "[broken\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Off(ctx, noEnv, gitDir) {
		t.Error("updates are on with a config that turns them off and can't be read")
	}
	if s := Read(ctx, noEnv, gitDir, "1.2.3"); s.Effective != ChoiceOff || s.Why != "Off here: git config can't be read." {
		t.Errorf("Read says %+v", s)
	}
	exe := filepath.Join(t.TempDir(), "mur")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	Run(runCtx, Options{Version: "1.2.3", GitDir: gitDir, Executable: exe, URL: "http://127.0.0.1:1", OS: "linux", Arch: "amd64",
		Client: http.DefaultClient, Getenv: noEnv, Every: time.Hour, Log: log.New(&logs, "", 0), Report: func(s Status) { cancel() }}, func() { t.Error("restarted") })
	if !strings.Contains(logs.String(), "bad config") {
		t.Errorf("the log doesn't give git's error: %q", logs.String())
	}
}

// Set writes the global git config's murmur.update and murmur.channel, and nothing else: not
// another key, and not the repo's own config, whose override Read still reports.
func TestSetSetting(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	gitConfig(t, "--file", filepath.Join(gitDir, "config"), "murmur.channel", "prerelease")
	localBefore, _ := os.ReadFile(filepath.Join(gitDir, "config"))
	ctx := context.Background()
	for _, choice := range []string{ChoiceOff, ChoiceNightly, ChoiceOn, ChoiceOff, ChoiceOn} {
		s, err := Set(ctx, noEnv, gitDir, "1.2.3", choice)
		if err != nil {
			t.Fatalf("%s: %v", choice, err)
		}
		if s.Choice != choice {
			t.Fatalf("set %s, read %+v", choice, s)
		}
		b, _ := os.ReadFile(path)
		text := string(b)
		if !strings.Contains(text, "name = Ada") || !strings.Contains(text, "other = kept") {
			t.Fatalf("%s took another key with it:\n%s", choice, text)
		}
		wantUpdate, wantChannel := choice == ChoiceOff, choice == ChoiceNightly
		if strings.Contains(text, "update = false") != wantUpdate || strings.Contains(text, "channel = prerelease") != wantChannel {
			t.Fatalf("%s wrote:\n%s", choice, text)
		}
		if choice == ChoiceOn && s.Why != "Nightly here: this repo's git config sets murmur.channel." {
			t.Errorf("the repo's override went unsaid: %+v", s)
		}
	}
	if localAfter, _ := os.ReadFile(filepath.Join(gitDir, "config")); string(localAfter) != string(localBefore) {
		t.Fatalf("the repo's config changed:\n%s", localAfter)
	}
	before, _ := os.ReadFile(path)
	for _, bad := range []string{"", "Off", "stable", "true", "nightly\n", "core.hooksPath"} {
		if _, err := Set(ctx, noEnv, gitDir, "1.2.3", bad); err == nil {
			t.Errorf("Set took %q", bad)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("a refused choice wrote:\n%s", after)
	}
}

// A choice another global file overrides is reported as not made, not as done.
func TestSetSettingOverriddenByAnInclude(t *testing.T) {
	path := global(t)
	included := filepath.Join(t.TempDir(), "more")
	gitConfig(t, "--file", included, "murmur.update", "false")
	gitConfig(t, "--file", path, "include.path", included)
	if s, err := Set(context.Background(), noEnv, repo(t), "1.2.3", ChoiceOn); err == nil || s.Choice != ChoiceOff {
		t.Fatalf("got %+v, %v", s, err)
	}
}

// Going back to stable is offered only from a prerelease, with updates on, and holds prereleases
// until one newer than that one, which the page and `mur updates` say on the nightly channel.
func TestBack(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	ctx := context.Background()
	const nightly = "1.2.5-nightly.20261101"
	for _, v := range []string{"1.2.4", "1.2.4-dev", "0.1.0-dev"} {
		if s := Read(ctx, noEnv, gitDir, v); s.CanGoBack {
			t.Errorf("offered going back from %s", v)
		}
		if _, err := Back(ctx, noEnv, gitDir, v); err == nil {
			t.Errorf("went back from %s", v)
		}
	}
	gitConfig(t, "--file", path, "murmur.update", "false")
	if s := Read(ctx, noEnv, gitDir, nightly); s.CanGoBack {
		t.Error("offered going back with updates off")
	}
	if _, err := Back(ctx, noEnv, gitDir, nightly); err == nil {
		t.Error("went back with updates off, where nothing would install")
	}
	if _, err := Set(ctx, noEnv, gitDir, nightly, ChoiceNightly); err != nil {
		t.Fatal(err)
	}
	if s := Read(ctx, noEnv, gitDir, nightly); !s.CanGoBack || s.Hold != "" {
		t.Fatalf("before going back: %+v", s)
	}
	s, err := Back(ctx, noEnv, gitDir, nightly)
	if err != nil || s.CanGoBack || s.Skip != nightly || s.Hold != "Going back to the latest stable release." {
		t.Fatalf("going back: %+v, %v", s, err)
	}
	// The hold is all Back writes: the channel stays as `mur updates nightly` wrote it.
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "updateSkip = "+nightly) || !strings.Contains(string(b), "channel = prerelease\n") {
		t.Fatalf("global config:\n%s", b)
	}
	if s := Read(ctx, noEnv, gitDir, "1.2.4"); s.Hold != "On stable until the next nightly after "+nightly+"." {
		t.Errorf("on nightly: %q", s.Hold)
	}
	if _, err := Set(ctx, noEnv, gitDir, "1.2.4", ChoiceOn); err != nil {
		t.Fatal(err)
	}
	if s := Read(ctx, noEnv, gitDir, "1.2.4"); s.Hold != "" || s.Skip != nightly {
		t.Errorf("on stable, where stable releases come as ever: %+v", s)
	}
	if s := Read(ctx, noEnv, gitDir, "1.2.5"); s.Hold != "" || s.Skip != "" {
		t.Errorf("a newer release still held: %+v", s)
	}
}

type rel struct {
	tag string
	pre bool
}

// releases serves a release list as GitHub's API does, the latest stable release apart, with each
// release's binary reading "binary <tag>".
func releases(t *testing.T, latest string, list []rel) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	assets := func(tag string) []map[string]string {
		return []map[string]string{{"name": "mur-linux-amd64", "browser_download_url": srv.URL + "/binary/" + tag}, {"name": "SHA256SUMS", "browser_download_url": srv.URL + "/sums/" + tag}}
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/latest":
			json.NewEncoder(w).Encode(map[string]any{"tag_name": latest, "assets": assets(latest)})
		case r.URL.Path == "/":
			out := []map[string]any{}
			if r.URL.Query().Get("page") == "1" {
				for _, x := range list {
					out = append(out, map[string]any{"tag_name": x.tag, "prerelease": x.pre, "assets": assets(x.tag)})
				}
			}
			json.NewEncoder(w).Encode(out)
		case strings.HasPrefix(r.URL.Path, "/sums/"):
			fmt.Fprintf(w, "%x  mur-linux-amd64\n", sha256.Sum256([]byte("binary "+strings.TrimPrefix(r.URL.Path, "/sums/"))))
		case strings.HasPrefix(r.URL.Path, "/binary/"):
			fmt.Fprint(w, "binary "+strings.TrimPrefix(r.URL.Path, "/binary/"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// installed runs one check of the updater's on a binary of running, with the clone's config as
// it is, and returns the version it installed, "" for none.
func installed(t *testing.T, srv *httptest.Server, gitDir, running string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mur")
	os.WriteFile(path, []byte("old"), 0o755)
	original, _ := Identity(path)
	o := Options{Version: running, GitDir: gitDir, Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(), Log: log.New(io.Discard, "", 0)}
	done, _, _, err := installFrom(context.Background(), o, original, "")
	if err != nil {
		t.Fatal(err)
	}
	if !done {
		return ""
	}
	b, _ := os.ReadFile(path)
	return strings.TrimPrefix(string(b), "binary v")
}

// The updater does what each choice says: nothing when off, the latest stable release when on,
// and the newest prerelease or nightly when on nightly. Each is read at the check, so a change
// needs no restart.
func TestUpdaterObeysEachChoice(t *testing.T) {
	global(t)
	gitDir := repo(t)
	srv := releases(t, "v1.2.4", []rel{{"v1.2.5-nightly.20261108", true}, {"v1.2.4", false}})
	ctx := context.Background()
	for _, c := range []struct{ choice, want string }{{ChoiceOff, ""}, {ChoiceOn, "1.2.4"}, {ChoiceNightly, "1.2.5-nightly.20261108"}} {
		if _, err := Set(ctx, noEnv, gitDir, "1.2.3", c.choice); err != nil {
			t.Fatal(err)
		}
		var reports []Status
		path := filepath.Join(t.TempDir(), "mur")
		os.WriteFile(path, []byte("old"), 0o755)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		restarted := false
		Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
			Getenv: noEnv, Every: time.Hour, Report: func(s Status) {
				if reports = append(reports, s); s.Latest != "" || s.Installed {
					cancel() // the check's own report; with updates off, one saying so comes first
				}
			}}, func() { restarted = true })
		cancel()
		b, _ := os.ReadFile(path)
		got := strings.TrimPrefix(string(b), "binary v")
		if c.want == "" {
			if restarted || string(b) != "old" || len(reports) != 2 || !reports[0].Off || reports[0].Latest != "" || !reports[1].Off || reports[1].Latest != "1.2.4" {
				t.Errorf("off: installed %q, reports %+v", b, reports)
			}
			continue
		}
		if !restarted || got != c.want {
			t.Errorf("%s: installed %q, want %s", c.choice, got, c.want)
		}
	}
}

// Going back to stable installs the latest stable release in place of the prerelease, older as it
// is, and never one older than that. Then no prerelease installs until one newer than the bad one,
// while stable releases still do, and the hold is taken off once a newer version is in place.
func TestBackAndHold(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	ctx := context.Background()
	const bad = "1.2.5-nightly.20261101"
	held := func() string {
		out, _ := exec.Command("git", "config", "--file", path, "--get", "murmur.updateSkip").Output()
		return strings.TrimSpace(string(out))
	}
	if _, err := Set(ctx, noEnv, gitDir, bad, ChoiceNightly); err != nil {
		t.Fatal(err)
	}
	if _, err := Back(ctx, noEnv, gitDir, bad); err != nil {
		t.Fatal(err)
	}
	list := []rel{{"v" + bad, true}, {"v1.2.4", false}, {"v1.2.3", false}}
	// The downgrade, on the nightly channel: the stable release, not the nightly again or an
	// older stable.
	if got := installed(t, releases(t, "v1.2.4", list), gitDir, bad); got != "1.2.4" {
		t.Fatalf("going back installed %q", got)
	}
	if held() != bad {
		t.Fatal("the hold went with the downgrade")
	}
	// Held on nightly: the same nightly isn't installed again.
	if got := installed(t, releases(t, "v1.2.4", list), gitDir, "1.2.4"); got != "" {
		t.Fatalf("held on nightly, installed %q", got)
	}
	// A daemon still running the bad build, in another clone, goes back too, and not to it.
	if got := installed(t, releases(t, "v1.2.4", list), gitDir, bad); got != "1.2.4" {
		t.Fatalf("another daemon on %s installed %q", bad, got)
	}
	// Held on nightly, a stable release newer than the one running still installs, though it isn't
	// newer than the nightly: the machine never stays below the latest stable release.
	gitConfig(t, "--file", path, "murmur.updateSkip", "1.3.0-rc.1")
	withRC := append([]rel{{"v1.3.0-rc.1", true}}, list...)
	if got := installed(t, releases(t, "v1.2.6", withRC), gitDir, "1.2.4"); got != "1.2.6" || held() != "1.3.0-rc.1" {
		t.Fatalf("held on nightly with a newer stable: installed %q, hold %q", got, held())
	}
	// On stable, the same.
	if _, err := Set(ctx, noEnv, gitDir, "1.2.4", ChoiceOn); err != nil {
		t.Fatal(err)
	}
	if got := installed(t, releases(t, "v1.2.6", nil), gitDir, "1.2.4"); got != "1.2.6" || held() != "1.3.0-rc.1" {
		t.Fatalf("on stable: installed %q, hold %q", got, held())
	}
	// The next stable after it installs, and takes the hold off.
	if got := installed(t, releases(t, "v1.3.0", nil), gitDir, "1.2.4"); got != "1.3.0" || held() != "" {
		t.Fatalf("after the hold: installed %q, hold %q", got, held())
	}
	// On nightly, the next nightly installs, and takes the hold off.
	gitConfig(t, "--file", path, "murmur.updateSkip", bad)
	if _, err := Set(ctx, noEnv, gitDir, "1.2.4", ChoiceNightly); err != nil {
		t.Fatal(err)
	}
	next := append([]rel{{"v1.2.5-nightly.20261102", true}}, list...)
	if got := installed(t, releases(t, "v1.2.4", next), gitDir, "1.2.4"); got != "1.2.5-nightly.20261102" || held() != "" {
		t.Fatalf("next nightly: installed %q, hold %q", got, held())
	}
	// A hold a newer version has passed, installed by hand, is taken off at the next check.
	gitConfig(t, "--file", path, "murmur.updateSkip", bad)
	installed(t, releases(t, "v1.2.4", list), gitDir, "1.2.6")
	if held() != "" {
		t.Fatalf("hold %q stayed under a newer version", held())
	}
}

// A changed setting asks for a check soon, not at the next hour, and checks asked for close
// together wait checkGap apart.
func TestCheckSoonAfterAChange(t *testing.T) {
	was := checkGap
	checkGap = 200 * time.Millisecond
	t.Cleanup(func() { checkGap = was })
	global(t)
	gitDir := repo(t)
	path := filepath.Join(t.TempDir(), "mur")
	os.WriteFile(path, []byte("old"), 0o755)
	check := make(chan struct{}, 1)
	var reports atomic.Int32
	times := make(chan time.Time, 10)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: "http://127.0.0.1:1", OS: "linux", Arch: "amd64",
		Getenv: func(k string) string { // so no check reaches the network, and each reports once
			if k == "MURMUR_NO_UPDATE" {
				return "1"
			}
			return ""
		},
		Every: time.Hour, Check: check, Report: func(Status) { reports.Add(1); times <- time.Now() }}, func() {})
	first := <-times
	check <- struct{}{}
	second := <-times
	if gap := second.Sub(first); gap < checkGap/2 || gap > 10*time.Second {
		t.Fatalf("the asked-for check came %s after the first", gap)
	}
	time.Sleep(checkGap) // past the gap, a check comes at once
	asked := time.Now()
	check <- struct{}{}
	if third := <-times; third.Sub(asked) > 5*time.Second {
		t.Fatalf("a check asked for past the gap took %s", third.Sub(asked))
	}
}

// A person who goes back to stable while a release downloads gets stable: the release picked
// before the click isn't installed over it, and the hold stays.
func TestBackDuringADownload(t *testing.T) {
	path := global(t)
	gitDir := repo(t)
	const running = "1.2.5-nightly.20261101"
	gitConfig(t, "--file", path, "murmur.channel", "prerelease")
	list := []rel{{"v1.2.5-nightly.20261102", true}, {"v1.2.4", false}}
	srv := releases(t, "v1.2.4", list)
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/binary/") {
			if _, err := Back(r.Context(), noEnv, gitDir, running); err != nil {
				t.Error(err)
			}
		}
		inner.ServeHTTP(w, r)
	})
	if got := installed(t, srv, gitDir, running); got != "" {
		t.Fatalf("installed %q over the click", got)
	}
	out, _ := exec.Command("git", "config", "--file", path, "--get", "murmur.updateSkip").Output()
	if strings.TrimSpace(string(out)) != running {
		t.Fatalf("hold %q", out)
	}
	if got := installed(t, srv, gitDir, running); got != "1.2.4" {
		t.Fatalf("the next check installed %q", got)
	}
}

// Update now (Options.Install) installs the latest release once while updates are off, and says
// which check answered it; it doesn't turn updates on, and a failed one says why.
func TestInstallWhileOff(t *testing.T) {
	was := checkGap
	checkGap = 50 * time.Millisecond
	t.Cleanup(func() { checkGap = was })
	global(t)
	gitDir := repo(t)
	ctx := context.Background()
	if _, err := Set(ctx, noEnv, gitDir, "1.2.3", ChoiceOff); err != nil {
		t.Fatal(err)
	}
	run := func(srv *httptest.Server, getenv func(string) string) (string, []Status, bool) {
		path := filepath.Join(t.TempDir(), "mur")
		os.WriteFile(path, []byte("old"), 0o755)
		install := make(chan string, 1)
		reports := make(chan Status, 10)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		restarted := make(chan struct{})
		go func() {
			Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
				Getenv: getenv, Every: time.Hour, Install: install, Report: func(s Status) { reports <- s }}, func() { close(restarted) })
			close(reports)
		}()
		var got []Status
		if getenv("MURMUR_NO_UPDATE") == "" {
			<-reports // updates are off, reported before the first check
		}
		got = append(got, <-reports) // the first check: off, so it only learns what is out
		install <- "1.2.4"
		got = append(got, <-reports)
		did := false
		select {
		case <-restarted:
			did = true
		case <-time.After(time.Second):
		}
		cancel()
		b, _ := os.ReadFile(path)
		return strings.TrimPrefix(string(b), "binary v"), got, did
	}

	bin, reports, restarted := run(releases(t, "v1.2.4", nil), noEnv)
	if reports[0].Off != true || reports[0].Asked || reports[0].Latest != "1.2.4" {
		t.Errorf("the check before: %+v", reports[0])
	}
	if r := reports[1]; !r.Installed || !r.Asked || r.Latest != "1.2.4" || bin != "1.2.4" || !restarted {
		t.Errorf("Update now: binary %q, report %+v, restarted %v", bin, r, restarted)
	}
	if s := Read(ctx, noEnv, gitDir, "1.2.4"); s.Choice != ChoiceOff {
		t.Errorf("Update now turned updates %s", s.Choice)
	}

	// A release whose checksum doesn't match: nothing installs, and the answer says why.
	bad := releases(t, "v1.2.4", nil)
	inner := bad.Config.Handler
	bad.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/binary/") {
			fmt.Fprint(w, "tampered")
			return
		}
		inner.ServeHTTP(w, r)
	})
	bin, reports, restarted = run(bad, noEnv)
	if r := reports[1]; r.Installed || !r.Asked || !r.Failed || !r.Off || !strings.Contains(r.Error, "checksum") || bin != "old" || restarted {
		t.Errorf("a bad download: binary %q, report %+v, restarted %v", bin, r, restarted)
	}

	// A newer release than the one asked for is out: it isn't installed unseen, and the answer
	// names it.
	bin, reports, restarted = run(releases(t, "v1.2.5", nil), noEnv)
	if r := reports[1]; r.Installed || !r.Asked || r.Failed || r.Latest != "1.2.5" || !strings.Contains(r.Error, "1.2.5 is the release to install now, not 1.2.4") || bin != "old" || restarted {
		t.Errorf("a newer release than asked for: binary %q, report %+v, restarted %v", bin, r, restarted)
	}

	// MURMUR_NO_UPDATE on the daemon still refuses it.
	env := func(k string) string {
		if k == "MURMUR_NO_UPDATE" {
			return "1"
		}
		return ""
	}
	bin, reports, restarted = run(releases(t, "v1.2.4", nil), env)
	if r := reports[1]; r.Installed || !r.Asked || !r.Failed || !strings.Contains(r.Error, "MURMUR_NO_UPDATE") || bin != "old" || restarted {
		t.Errorf("with MURMUR_NO_UPDATE: binary %q, report %+v, restarted %v", bin, r, restarted)
	}
}

// With updates off, the updater still checks, every time, to learn which release is out (#1099),
// and never installs one: no check downloads a binary or its checksums, replaces the executable or
// restarts the daemon, though a newer release is out on the channel. With MURMUR_NO_UPDATE it asks
// GitHub nothing at all.
func TestOffChecksButNeverInstalls(t *testing.T) {
	global(t)
	gitDir := repo(t)
	ctx := context.Background()
	for _, choice := range []string{ChoiceOn, ChoiceNightly} {
		if _, err := Set(ctx, noEnv, gitDir, "1.2.3", choice); err != nil {
			t.Fatal(err)
		}
		// Off from this repo's own config, the machine's choice aside.
		gitConfig(t, "--file", filepath.Join(gitDir, "config"), "murmur.update", "false")
		srv := releases(t, "v1.2.4", []rel{{"v1.2.5-nightly.20261108", true}, {"v1.2.4", false}})
		inner := srv.Config.Handler
		var mu sync.Mutex
		var asked []string
		srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			asked = append(asked, r.URL.Path)
			mu.Unlock()
			inner.ServeHTTP(w, r)
		})
		run := func(getenv func(string) string) (reports []Status) {
			path := filepath.Join(t.TempDir(), "mur")
			os.WriteFile(path, []byte("old"), 0o755)
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
				Getenv: getenv, Every: 10 * time.Millisecond, Report: func(s Status) {
					if reports = append(reports, s); len(reports) == 4 {
						cancel()
					}
				}}, func() { t.Errorf("%s, off: the daemon restarted onto an update", choice) })
			if b, _ := os.ReadFile(path); string(b) != "old" {
				t.Errorf("%s, off: installed %q", choice, b)
			}
			if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
				t.Errorf("%s, off: left %d files beside the binary", choice, len(entries))
			}
			return reports
		}
		want := map[string]string{ChoiceOn: "1.2.4", ChoiceNightly: "1.2.5-nightly.20261108"}[choice]
		reports := run(noEnv)
		if r := reports[0]; !r.Off || r.Latest != "" {
			t.Errorf("%s, off: the report before the first check: %+v", choice, r)
		}
		for _, r := range reports[1:] {
			if !r.Off || r.Installed || r.Failed || r.Latest != want {
				t.Errorf("%s, off: report %+v, want Off with Latest %s", choice, r, want)
			}
		}
		if got := Newer(gitDir, "1.2.3"); got != want {
			t.Errorf("%s, off: recorded %q, want %s", choice, got, want)
		}
		mu.Lock()
		for _, p := range asked {
			if strings.HasPrefix(p, "/binary/") || strings.HasPrefix(p, "/sums/") {
				t.Errorf("%s, off: downloaded %s", choice, p)
			}
		}
		if len(asked) < 3 {
			t.Errorf("%s, off: %d requests in three checks, want one or more each", choice, len(asked))
		}
		asked = nil
		mu.Unlock()

		env := func(k string) string {
			if k == "MURMUR_NO_UPDATE" {
				return "1"
			}
			return ""
		}
		for _, r := range run(env) {
			if !r.Off || r.Latest != "" {
				t.Errorf("%s, MURMUR_NO_UPDATE: report %+v", choice, r)
			}
		}
		mu.Lock()
		if len(asked) != 0 {
			t.Errorf("%s, MURMUR_NO_UPDATE: asked GitHub for %v", choice, asked)
		}
		mu.Unlock()
		gitConfig(t, "--file", filepath.Join(gitDir, "config"), "--unset", "murmur.update")
	}
}

// Updates just turned off are reported before the Off check asks GitHub anything, so the page stops
// saying "Updating to X" at once rather than when a slow check ends.
func TestOffIsReportedBeforeItsCheck(t *testing.T) {
	was := checkGap
	checkGap = 10 * time.Millisecond
	t.Cleanup(func() { checkGap = was })
	global(t)
	gitDir := repo(t)
	srv := releases(t, "v1.2.3", nil) // nothing newer, so the first check installs nothing
	inner := srv.Config.Handler
	var calls atomic.Int32
	release := make(chan struct{})
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			select { // the Off check waits on GitHub
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		inner.ServeHTTP(w, r)
	})
	path := filepath.Join(t.TempDir(), "mur")
	os.WriteFile(path, []byte("old"), 0o755)
	check := make(chan struct{}, 1)
	reports := make(chan Status, 10)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
		Getenv: noEnv, Every: time.Hour, Check: check, Report: func(s Status) { reports <- s }}, func() { t.Error("restarted") })
	if r := <-reports; r.Off {
		t.Fatalf("the first check, updates on: %+v", r)
	}
	if _, err := Set(context.Background(), noEnv, gitDir, "1.2.3", ChoiceOff); err != nil {
		t.Fatal(err)
	}
	check <- struct{}{}
	select {
	case r := <-reports:
		if !r.Off || r.Latest != "" {
			t.Fatalf("before the Off check: %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Off waited for its check to be reported")
	}
	close(release)
	select {
	case r := <-reports:
		if !r.Off || r.Latest != "1.2.3" {
			t.Fatalf("the Off check: %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the Off check never reported")
	}
}

// With updates on, Update now that finds a newer release than the one asked for isn't a failed
// update, and the next check, checkGap later rather than an hour, installs the newer one.
func TestInstallFindsANewerReleaseWithUpdatesOn(t *testing.T) {
	was := checkGap
	checkGap = 50 * time.Millisecond
	t.Cleanup(func() { checkGap = was })
	global(t)
	gitDir := repo(t)
	srv := releases(t, "v1.2.5", nil)
	inner := srv.Config.Handler
	var latestCalls atomic.Int32
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" && latestCalls.Add(1) == 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable) // the first check fails
			return
		}
		inner.ServeHTTP(w, r)
	})
	path := filepath.Join(t.TempDir(), "mur")
	os.WriteFile(path, []byte("old"), 0o755)
	install := make(chan string, 1)
	reports := make(chan Status, 10)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	restarted := make(chan struct{})
	go Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: srv.URL, OS: "linux", Arch: "amd64", Client: srv.Client(),
		Getenv: noEnv, Every: time.Hour, Install: install, Report: func(s Status) { reports <- s }}, func() { close(restarted) })
	if r := <-reports; !r.Failed {
		t.Fatalf("the first check: %+v", r)
	}
	install <- "1.2.4" // the release the page showed, from before 1.2.5
	if r := <-reports; !r.Asked || r.Failed || r.Installed || r.Latest != "1.2.5" {
		t.Fatalf("Update now: %+v", r)
	}
	select {
	case r := <-reports:
		if !r.Installed || r.Asked || r.Latest != "1.2.5" {
			t.Fatalf("the next check: %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the newer release waited for the hourly check")
	}
	<-restarted
	if b, _ := os.ReadFile(path); string(b) != "binary v1.2.5" {
		t.Errorf("installed %q", b)
	}
}
