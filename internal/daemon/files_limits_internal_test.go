package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
)

// Files that come to too much together are refused for their size before any of them is checked
// for secrets, which reads every byte (#1075). A key in the first file shows which came first: the
// refusal names the size, not the file with the key.
func TestFilesTooLargeTogetherAreRefusedBeforeTheyAreChecked(t *testing.T) {
	t.Parallel()
	key := append([]byte("AWS=AKIAIOSFODNN7EXAMPLE\n"), make([]byte, bus.MaxFile/2)...)
	half := make([]byte, bus.MaxFile-1)
	err := checkSendFiles([]sendFile{{"key.txt", key}, {"b.bin", half}, {"c.bin", half}})
	if err == nil || !strings.Contains(err.Error(), "MB together") {
		t.Errorf("files over the limit together, a key in the first: %v, want them refused for their size", err)
	}
	// Within the limits, the key is still found.
	if err := checkSendFiles([]sendFile{{"key.txt", key}}); err == nil || !strings.Contains(err.Error(), "key.txt") {
		t.Errorf("a file with a key, within the limits: %v, want it refused, naming the file", err)
	}
}

// An upload saved while the clock was ahead counts as made now once the clock is put right, so it
// leaves the day's count a day from now, not a day from the date it was saved with (#1382).
func TestAnUploadFromAClockAheadAgesFromNow(t *testing.T) {
	t.Parallel()
	d := &Daemon{opt: Options{FilesPerDay: 10}}
	d.st.Uploads = []fileUpload{{At: time.Now().Add(7 * 24 * time.Hour), Bytes: 10}}
	if err := d.uploadRoomLocked(1, "r"); err == nil || !strings.Contains(err.Error(), "tomorrow") {
		t.Errorf("a full day's count, one upload saved a week ahead: %v, want it refused until tomorrow", err)
	}
	if at := d.st.Uploads[0].At; at.After(time.Now()) {
		t.Errorf("the upload is still dated %v, in the future", at)
	}
}
