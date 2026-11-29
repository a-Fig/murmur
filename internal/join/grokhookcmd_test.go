package join

import "testing"

// isWrittenHookCommand knows each form agentHookCommand writes, on any system, and nothing more.
func TestIsWrittenHookCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		`'/home/me/bin/mur' hook grok`:                    true,
		`'/home/me/it'\''s/mur' hook grok`:                true,
		`C:\Users\me\bin\mur.exe hook grok`:               true,
		`C:\Users\ME~1\bin\mur.exe hook grok`:             true,
		`& 'C:\Users\me (x)\bin\mur.exe' hook grok`:       true,
		`& 'C:\Users\it''s\mur.exe' hook grok`:            true,
		`& 'C:\Users\it’’s\mur.exe' hook grok`:            true, // since 89d8fc31
		`& 'C:\Users\it’s\mur.exe' hook grok`:             true, // before it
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
