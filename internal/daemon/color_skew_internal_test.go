package daemon

import (
	"testing"
	"time"
)

// colorDate takes the writer's clock, but no earlier than the reader's last good sync, and the
// writer's clock alone before a first one.
func TestColorDate(t *testing.T) {
	t.Parallel()
	now := time.Now()
	week := 8 * 24 * time.Hour
	for _, c := range []struct {
		name              string
		written, lastGood time.Time
		want              time.Time
	}{
		{"an awake reader, a writer a week behind", now.Add(-week), now.Add(-5 * time.Second), now.Add(-5 * time.Second)},
		{"a reader that slept the week", now.Add(-week), now.Add(-week - time.Hour), now.Add(-week)},
		{"a writer ahead of the reader", now.Add(time.Hour), now, now.Add(time.Hour)},
		{"before a first good sync", now.Add(-week), time.Time{}, now.Add(-week)},
	} {
		if got := colorDate(c.written, c.lastGood); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
