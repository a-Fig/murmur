package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/update"
)

// What the page is told of a newer release follows the updater's last check (#240).
func TestReleaseWatch(t *testing.T) {
	w := newReleaseWatch("0.3.0", t.TempDir())
	if v := w.page(); v.Running != "0.3.0" || v.Latest != "" || !v.Auto || v.CanInstall {
		t.Errorf("before any check: %+v", v)
	}
	for _, c := range []struct {
		s      update.Status
		latest string
		auto   bool
	}{
		{update.Status{Latest: "0.3.0"}, "", true},
		{update.Status{Latest: "0.3.1"}, "0.3.1", true},
		{update.Status{Latest: "0.3.1", Failed: true}, "0.3.1", false},
		{update.Status{Off: true}, "", false},
		{update.Status{Latest: "0.2.9"}, "", true},
	} {
		w.report(c.s)
		v := w.page()
		if v.Latest != c.latest || v.Auto != c.auto {
			t.Errorf("after %+v: latest %q auto %v, want %q %v", c.s, v.Latest, v.Auto, c.latest, c.auto)
		}
	}

	// A release out after one is installed doesn't change which one the restart starts.
	w.recorded, w.readAt = "0.3.2", time.Now()
	w.report(update.Status{Latest: "0.3.1", Installed: true})
	if v := w.page(); v.Latest != "0.3.1" {
		t.Errorf("installed 0.3.1, page told of %s", v.Latest)
	}

	// A build from source says nothing of releases.
	dev := newReleaseWatch("0.1.0-dev", t.TempDir())
	dev.report(update.Status{Latest: "0.3.1"})
	if v := dev.page(); v.Latest != "" {
		t.Errorf("dev build told of %s", v.Latest)
	}
}

// The page tells updates turned off from a failed check, and shows a release going back to
// stable installed even though it is older than the one running (#1045).
func TestReleaseWatchOffAndGoingBack(t *testing.T) {
	w := newReleaseWatch("0.3.1-nightly.20261121", t.TempDir())
	w.report(update.Status{Off: true})
	if v := w.page(); !v.Off || v.Auto {
		t.Errorf("off: %+v", v)
	}
	w.report(update.Status{Latest: "0.3.2", Failed: true})
	if v := w.page(); v.Off || v.Auto {
		t.Errorf("failed: %+v", v)
	}
	w.report(update.Status{Latest: "0.3.0", Installed: true})
	if v := w.page(); v.Latest != "0.3.0" || v.Off {
		t.Errorf("gone back to stable: %+v", v)
	}
}

// Going back to stable isn't offered, and is refused, while an update waits for its restart or
// the updater has stopped; a build that can't go back at all says why, not "restart first".
func TestGoingBackWaits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("MURMUR_NO_UPDATE", "")
	_, clone := cloneOf(t, t.TempDir())
	gitDir := filepath.Join(clone, ".git")
	ctx := context.Background()
	const nightly = "0.3.1-nightly.20261121"
	w := newReleaseWatch(nightly, gitDir)
	u := &updateSetting{running: nightly, gitDir: gitDir, check: make(chan struct{}, 1), releases: w}
	if s, _ := u.UpdateSetting(ctx); !s.CanGoBack {
		t.Fatal("not offered from a nightly")
	}
	w.report(update.Status{Latest: "0.3.1-nightly.20261122", Installed: true})
	if s, _ := u.UpdateSetting(ctx); s.CanGoBack {
		t.Error("offered with an update waiting for its restart")
	}
	if _, err := u.BackToStable(ctx); err == nil || !strings.Contains(err.Error(), "restart onto it") {
		t.Errorf("with an update waiting: %v", err)
	}
	w.report(update.Status{})
	u.releases.stopped.Store(true)
	if _, err := u.BackToStable(ctx); err == nil || !strings.Contains(err.Error(), "updater has stopped") {
		t.Errorf("with the updater stopped: %v", err)
	}
	dev := &updateSetting{running: "0.1.0-dev", gitDir: gitDir, check: make(chan struct{}, 1), releases: newReleaseWatch("0.1.0-dev", gitDir)}
	dev.releases.stopped.Store(true)
	if _, err := dev.BackToStable(ctx); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Errorf("a build from source: %v", err)
	}
	u.releases.stopped.Store(false)
	if s, err := u.BackToStable(ctx); err != nil || s.CanGoBack || s.Hold == "" {
		t.Fatalf("going back: %+v, %v", s, err)
	}
	select {
	case <-u.check:
	default:
		t.Error("going back asked for no check")
	}
}

// Update now (#1045) is offered when updates won't install a newer release on their own, installs
// once through the updater, and the page follows it until the updater answers.
func TestUpdateNow(t *testing.T) {
	t.Setenv("MURMUR_NO_UPDATE", "")
	ctx := context.Background()
	w := newReleaseWatch("0.3.0", t.TempDir())
	u := &updateSetting{running: "0.3.0", gitDir: w.gitDir, check: make(chan struct{}, 1), install: make(chan string, 1), releases: w}
	asked := func() bool {
		select {
		case v := <-u.install:
			if v != "0.3.1" {
				t.Errorf("the updater was asked for %q", v)
			}
			return true
		default:
			return false
		}
	}

	// Updates on and working: no button, and the endpoint refuses.
	w.report(update.Status{Latest: "0.3.1"})
	if v := w.page(); v.CanInstall {
		t.Errorf("offered with updates on: %+v", v)
	}
	if err := u.InstallNow(ctx, "0.3.1"); err == nil || asked() {
		t.Errorf("installed with updates on: %v", err)
	}

	// Off here, or the last attempt failed: offered, with no command to run by hand (#1217).
	for _, s := range []update.Status{{Latest: "0.3.1", Off: true}, {Latest: "0.3.1", Failed: true, Error: "download: 503"}} {
		w.report(s)
		if v := w.page(); !v.CanInstall || v.Install != "" {
			t.Errorf("not offered after %+v: %+v", s, v)
		}
	}
	// Nothing newer: nothing to offer.
	w.report(update.Status{Latest: "0.3.0", Off: true})
	if v := w.page(); v.CanInstall {
		t.Errorf("offered with nothing newer: %+v", v)
	}

	w.report(update.Status{Latest: "0.3.1", Off: true})
	if err := u.InstallNow(ctx, "0.3.2"); err == nil || asked() {
		t.Errorf("installed a release the page didn't show: %v", err)
	}
	if err := u.InstallNow(ctx, "0.3.1"); err != nil || !asked() {
		t.Fatalf("Update now: %v", err)
	}
	if v := w.page(); !v.Installing || v.CanInstall {
		t.Errorf("while installing: %+v", v)
	}
	// A second click while it installs asks for nothing more.
	if err := u.InstallNow(ctx, "0.3.1"); err != nil || asked() {
		t.Errorf("second click: %v", err)
	}
	// An hourly check's answer isn't the one asked for.
	w.report(update.Status{Off: true})
	if v := w.page(); !v.Installing {
		t.Errorf("an hourly check ended the install: %+v", v)
	}
	// It failed: the page says why, and offers it again.
	w.report(update.Status{Latest: "0.3.1", Off: true, Failed: true, Asked: true, Error: "release checksum mismatch"})
	if v := w.page(); v.Installing || v.InstallError != "release checksum mismatch" || !v.CanInstall {
		t.Errorf("after a failed install: %+v", v)
	}
	// Once another release is the one shown, that error isn't about it.
	w.report(update.Status{Latest: "0.3.2", Off: true})
	if v := w.page(); v.InstallError != "" || v.Latest != "0.3.2" {
		t.Errorf("an error about 0.3.1 shown with 0.3.2: %+v", v)
	}
	w.report(update.Status{Latest: "0.3.1", Off: true})
	// Again, and it installed: waiting for the restart, with nothing more to offer.
	if err := u.InstallNow(ctx, "0.3.1"); err != nil || !asked() {
		t.Fatalf("Update now again: %v", err)
	}
	if v := w.page(); v.InstallError != "" {
		t.Errorf("an old error shown while installing again: %+v", v)
	}
	w.report(update.Status{Latest: "0.3.1", Installed: true, Asked: true})
	if v := w.page(); v.Installing || v.CanInstall || v.Install != "" || v.Latest != "0.3.1" {
		t.Errorf("installed: %+v", v)
	}
	if err := u.InstallNow(ctx, "0.3.1"); err == nil || !strings.Contains(err.Error(), "restart onto it") {
		t.Errorf("with an update installed: %v", err)
	}

	// An updater that stops with an install asked for ends it, and then isn't asked again.
	s := newReleaseWatch("0.3.0", t.TempDir())
	su := &updateSetting{running: "0.3.0", gitDir: s.gitDir, check: make(chan struct{}, 1), install: make(chan string, 1), releases: s}
	s.report(update.Status{Latest: "0.3.1", Failed: true})
	if err := su.InstallNow(ctx, "0.3.1"); err != nil {
		t.Fatal(err)
	}
	s.stop()
	// The page can't install it now (#1217). The test binary isn't where the installers write, so
	// the page names it rather than give a command that would install a second copy.
	if v := s.page(); v.CanInstall || v.Installing || !strings.Contains(v.InstallError, "stopped") || v.Install != "" || v.Stuck == "" || v.Stuck != s.exe {
		t.Errorf("after the updater stopped: %+v", v)
	}
	// One the installers wrote gets their command.
	s.fromInstaller = true
	if v := s.page(); v.Install != installLine("0.3.1") || v.Install == "" || v.Stuck != "" {
		t.Errorf("after the updater stopped, on the installer's binary: %+v", v)
	}
	<-su.install
	if err := su.InstallNow(ctx, "0.3.1"); err == nil || !strings.Contains(err.Error(), "stopped") || len(su.install) != 0 {
		t.Errorf("asked of a stopped updater: %v", err)
	}

	// MURMUR_NO_UPDATE on the daemon isn't overridden from the page.
	t.Setenv("MURMUR_NO_UPDATE", "1")
	e := newReleaseWatch("0.3.0", t.TempDir())
	eu := &updateSetting{running: "0.3.0", gitDir: e.gitDir, check: make(chan struct{}, 1), install: make(chan string, 1), releases: e}
	e.report(update.Status{Latest: "0.3.1", Off: true})
	// Nor given a command: the variable may mean a package manager has the binary.
	e.fromInstaller = true
	e.stop()
	if v := e.page(); v.CanInstall || v.Install != "" || v.Stuck != "" {
		t.Errorf("offered with MURMUR_NO_UPDATE: %+v", v)
	}
	if err := eu.InstallNow(ctx, "0.3.1"); err == nil || len(eu.install) != 0 {
		t.Errorf("installed with MURMUR_NO_UPDATE: %v", err)
	}
}

// An updater that can't write its binary's folder goes on watching for another binary in its
// place, so Run doesn't return. Update now, which would be refused each time, isn't offered all the
// same: the page says how to install by hand (#1217).
func TestUpdateNowIsNotOfferedWhereItCantInstall(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		installer bool
	}{{"in the installers' folder", true}, {"elsewhere", false}} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
			t.Setenv("MURMUR_NO_UPDATE", "")
			if c.installer { // the advice goes by where the running binary is, here the test's
				if err := os.Mkdir(filepath.Join(home, ".local"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(self), filepath.Join(home, ".local", "bin")); err != nil {
					t.Skipf("can't make a link here: %v", err)
				}
			}
			_, clone := cloneOf(t, t.TempDir())
			dir := t.TempDir()
			exe := filepath.Join(dir, "mur")
			if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			lock := exe + ".update.lock"
			if runtime.GOOS == "windows" { // where a folder's mode doesn't stop a write
				if err := os.WriteFile(lock, nil, 0o444); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(lock, 0o600)
			} else {
				if err := os.Chmod(dir, 0o555); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0o755)
			}
			// Some test environments run as root and can write despite the permission bits.
			f, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600)
			if err == nil {
				f.Close()
				t.Skip("permissions do not prevent writing")
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}

			// No release is known from an earlier check: the updater has to find it after the
			// install fails, which is before it looks for one (#1344).
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(`{"tag_name":"v0.3.1","assets":[]}`))
			}))
			defer srv.Close()
			shared := t.TempDir()
			w := newReleaseWatch("0.3.0", filepath.Join(clone, ".git"))
			if v := w.page(); v.Latest != "" {
				t.Fatalf("%s is known already, so this tests nothing", v.Latest)
			}
			u := &updateSetting{running: "0.3.0", gitDir: w.gitDir, check: make(chan struct{}, 1), install: make(chan string, 1), releases: w}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			reported := make(chan struct{}, 16)
			done := make(chan struct{})
			go func() {
				defer close(done)
				update.Run(ctx, update.Options{Version: "0.3.0", GitDir: w.gitDir, Executable: exe, URL: srv.URL, Client: srv.Client(), Shared: shared,
					Check: u.check, Install: u.install, Report: func(s update.Status) {
						w.report(s)
						reported <- struct{}{}
					}}, func() { t.Error("restarted") })
			}()
			defer func() { cancel(); <-done }()
			for range 2 { // that it stopped, then the release it found
				select {
				case <-reported:
				case <-ctx.Done():
					t.Fatal("the updater didn't report the release")
				}
			}
			time.Sleep(50 * time.Millisecond) // a Run that returned after its report would have by now
			select {
			case <-done:
				t.Fatal("the updater returned, so this tests nothing")
			default:
			}
			install, stuck := "", self
			if c.installer {
				install, stuck = installLine("0.3.1"), ""
			}
			if v := w.page(); v.Latest != "0.3.1" || v.CanInstall || v.Install != install || v.Stuck != stuck {
				t.Errorf("the page is told %+v, want 0.3.1 out, no Update now, install %q and stuck %q", v, install, stuck)
			}
			if err := u.InstallNow(ctx, "0.3.1"); !errors.Is(err, errUpdaterStopped) || len(u.install) != 0 {
				t.Errorf("Update now: %v, want %v", err, errUpdaterStopped)
			}
		})
	}
}

// `mur version`'s install line pins a prerelease, since the installers' default is the latest
// stable release, which is older; a stable one isn't pinned.
func TestInstallLinePinsPrereleases(t *testing.T) {
	if l := installLine("0.3.1-nightly.20261109"); !strings.Contains(l, "MURMUR_VERSION") || !strings.Contains(l, "v0.3.1-nightly.20261109") {
		t.Errorf("prerelease: %s", l)
	}
	if l := installLine("0.3.1"); l == "" || strings.Contains(l, "MURMUR_VERSION") {
		t.Errorf("stable release pinned: %s", l)
	}
	// What isn't a release version never reaches a command a person pastes.
	for _, bad := range []string{"0.3.2+';calc", "0.3.2-x'y", "0.3", ""} {
		if l := installLine(bad); l != "" {
			t.Errorf("%q: %s", bad, l)
		}
	}
}
