package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/a-Fig/murmur/internal/brand"
)

const (
	testPageEnv   = "MURMUR_TEST_APP_PAGE"
	testRecordEnv = "MURMUR_TEST_APP_RECORD"
)

// The app's window is on the screen however its process was started (#1672): the way `mur app` and
// the Start menu start it, and by a program that is itself hidden. These are real windows, which
// would open in front of someone at work, so they run only in CI.
func TestTheWindowIsVisible(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("opens the app's window; set CI=1 to run it")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<!doctype html><title>Test</title>"))
	}))
	defer srv.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestAppWindowProcess$"}

	for name, start := range map[string]func(*os.File) (<-chan error, error){
		"mur app": func(out *os.File) (<-chan error, error) { return Detach(exe, args, out) },
		"a hidden parent": func(out *os.File) (<-chan error, error) {
			cmd := exec.Command(exe, args...)
			cmd.Stdout, cmd.Stderr = out, out
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			return waited(cmd), nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			record := filepath.Join(dir, "window.json")
			t.Setenv(testPageEnv, srv.URL)
			t.Setenv(testRecordEnv, record)
			out, err := os.Create(filepath.Join(dir, "app.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			exited, err := start(out)
			if err != nil {
				t.Fatal(err)
			}
			hwnd := titledWindow(t, exited, out.Name())
			defer func() {
				procPostMessageW.Call(hwnd, wmClose, 0, 0)
				select {
				case <-exited:
				case <-time.After(30 * time.Second):
					t.Error("the window's process is still running 30 s after it was closed")
				}
			}()
			if !isVisible(hwnd) {
				t.Error("the window was made, and nobody can see it")
			}
			if win, work, ok := placed(hwnd); !ok || within(win, work) != win {
				t.Errorf("the window is at %v, past the work area %v (%v)", win, work, ok)
			}

			// v0.5.10's process goes on running with its window hidden, and says it came forward.
			procShowWindow.Call(hwnd, swHide)
			if isVisible(hwnd) {
				t.Fatal("the window can't be hidden, so what follows would show nothing")
			}
			if !BringForward(record, "") {
				t.Error("the window didn't answer")
			}
			if !isVisible(hwnd) {
				t.Error("a hidden window that says it came forward is still hidden")
			}
		})
	}
}

// titledWindow waits for this test's app window to have its title, which it is given once it has
// been made and shown.
func titledWindow(t *testing.T, exited <-chan error, logPath string) uintptr {
	t.Helper()
	class, _ := windows.UTF16PtrFromString(windowClass)
	title, _ := windows.UTF16PtrFromString(brand.Product)
	deadline := time.After(2 * time.Minute) // the first web view on a new machine is slow
	for {
		if hwnd, _, _ := procFindWindowExW.Call(0, 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title))); hwnd != 0 {
			return hwnd
		}
		select {
		case err := <-exited:
			b, _ := os.ReadFile(logPath)
			t.Fatalf("the window's process ended (%v):\n%s", err, b)
		case <-deadline:
			b, _ := os.ReadFile(logPath)
			t.Fatalf("no window after two minutes:\n%s", b)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// TestAppWindowProcess is the process TestTheWindowIsVisible starts.
func TestAppWindowProcess(t *testing.T) {
	page := os.Getenv(testPageEnv)
	if page == "" {
		t.Skip("run by TestTheWindowIsVisible")
	}
	in, err := Claim(os.Getenv(testRecordEnv), "")
	if err != nil || in == nil {
		t.Fatalf("Claim: %v, %v", in, err)
	}
	defer in.Close()
	if err := Run(context.Background(), Options{Page: page, Instance: in}); err != nil {
		t.Fatal(err)
	}
}
