package join

import "testing"

// isWrittenHookCommand knows each form agentHookCommand writes, on any system, for an absolute path
// to Murmur's binary, and nothing more.
func TestIsWrittenHookCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		// What join wrote from each installer's place (install.sh: ~/.local/bin/mur; install.ps1:
		// %USERPROFILE%\.local\bin\mur.exe), on Linux, macOS and Windows.
		`'/home/me/.local/bin/mur' hook grok`:              true,
		`'/Users/me/.local/bin/mur' hook grok`:             true,
		`C:\Users\me\.local\bin\mur.exe hook grok`:         true,
		`C:\Users\TYLERD~1\.local\bin\mur.exe hook grok`:   true, // the short form of a path with a space
		`& 'C:\Users\me (x)\.local\bin\mur.exe' hook grok`: true,
		`'/home/me/it'\''s/mur' hook grok`:                 true,
		`& 'C:\Users\it''s\mur.exe' hook grok`:             true,
		`& 'C:\Users\it’’s\mur.exe' hook grok`:             true, // since 89d8fc31
		`& 'C:\Users\it’s\mur.exe' hook grok`:              true, // before it
		`C:\Users\me\bin\MUR.EXE hook grok`:                true,
		`C:/Users/me/bin/mur.exe hook grok`:                false, // cmd reads a / as a switch: join never writes one bare
		`\\server\share\mur.exe hook grok`:                 true,
		// Forms join never writes (#1401's re-check): sh's quotes round a Windows path, PowerShell's &
		// before a Unix path or one with forward slashes.
		`'C:\Users\me\.local\bin\mur.exe' hook grok`:      false,
		`& '/home/me/.local/bin/mur' hook grok`:           false,
		`& 'C:/Users/me/.local/bin/mur.exe' hook grok`:    false,
		`/home/me/.local/bin/mur hook grok`:               false,
		`mur hook grok`:                                   false, // not absolute
		`'mur' hook grok`:                                 false,
		`bin\mur.exe hook grok`:                           false,
		`'/home/me/bin/mur-with-logging.sh' hook grok`:    false, // a wrapper
		`wrapper.cmd hook grok`:                           false,
		`C:\tools\wrapper.cmd hook grok`:                  false,
		`'/home/me/bin/mur-dev' hook grok`:                false, // a renamed build: left, with the note
		`'/home/me/bin/mur' hook codex`:                   false,
		`'/home/me/bin/mur' hook grok --x`:                false,
		`nice '/home/me/bin/mur' hook grok`:               false,
		`'/home/me/it's/mur' hook grok`:                   false,
		`& 'C:\Users\it's\mur.exe' hook grok`:             false,
		`C:\Program Files\mur.exe hook grok`:              false,
		` hook grok`:                                      false,
		`/usr/bin/env MUR=1 '/home/me/bin/mur' hook grok`: false,
	} {
		if got := isWrittenHookCommand(cmd, "grok"); got != want {
			t.Errorf("%s: %v, want %v", cmd, got, want)
		}
	}
}
