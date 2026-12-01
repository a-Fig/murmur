package daemon_test

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The stand-in for the messaging socket a Claude Code session outside T3 offers (#57), which the
// tests of handing a message over in deliver_test.go write to: a unix socket that records the
// lines written to it.

// fakeSocket records every line written to it, from every connection, and when the first came.
type fakeSocket struct {
	path  string
	ln    net.Listener
	mu    sync.Mutex
	got   []string
	first time.Time
	// answer, if set, is the line the socket answers a user line with, as Murmur's Hermes plugin's
	// does (#1258): given the line, it returns the answer, or "" for none.
	answer func(line string) string
}

func useFakeSocket(t *testing.T) *fakeSocket { t.Helper(); return useAnsweringSocket(t, nil) }

// useAnsweringSocket is useFakeSocket for a socket that answers each user line with answer's line.
func useAnsweringSocket(t *testing.T, answer func(line string) string) *fakeSocket {
	t.Helper()
	dir, err := os.MkdirTemp("", "murs") // short: macOS limits the path of a unix socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeSocket{path: filepath.Join(dir, "s"), answer: answer}
	ln, err := net.Listen("unix", f.path)
	if err != nil {
		t.Skipf("no unix sockets here: %v", err)
	}
	f.ln = ln
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				sc := bufio.NewScanner(conn)
				sc.Buffer(nil, 1<<21)
				for sc.Scan() {
					f.mu.Lock()
					if len(f.got) == 0 {
						f.first = time.Now()
					}
					f.got = append(f.got, sc.Text())
					f.mu.Unlock()
					if f.answer != nil && strings.HasPrefix(sc.Text(), `{"type":"user"`) {
						if a := f.answer(sc.Text()); a != "" {
							conn.Write([]byte(a + "\n"))
						}
					}
				}
			}()
		}
	}()
	return f
}

// stop closes the socket, as a client that has gone does: nothing answers at its address.
func (f *fakeSocket) stop() { f.ln.Close() }

func (f *fakeSocket) lines() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

// firstAt is when the socket got its first line, zero if it has none.
func (f *fakeSocket) firstAt() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.first
}

// socketTurn reads what a session got on its socket as the daemon's one handoff: the auth line
// with the token, then the user line, whose content it returns.
func socketTurn(t *testing.T, lines []string, token string) string {
	t.Helper()
	if len(lines) != 2 {
		t.Fatalf("the socket got %d lines, want the auth line and the message: %q", len(lines), lines)
	}
	var auth map[string]string
	if err := json.Unmarshal([]byte(lines[0]), &auth); err != nil || auth["type"] != "auth" || auth["token"] != token {
		t.Fatalf("auth line %q: %v", lines[0], err)
	}
	var msg struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &msg); err != nil || msg.Type != "user" || msg.Message.Role != "user" {
		t.Fatalf("user line %q: %v", lines[1], err)
	}
	return msg.Message.Content
}
