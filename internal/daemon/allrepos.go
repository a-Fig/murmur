package daemon

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/web"
)

// Settings for all repos (#816): the page's All repos tab writes them to one record for the
// machine (clones.AllReposFile), and each daemon takes a write newer than
// the last it took into its own settings, as if its own page had saved them. web/allrepos.go has
// the whole of it.

// allReposEvery is how often a daemon looks at the record. The daemon whose page made the change
// takes it at once (takeAllRepos), and the others within this.
var allReposEvery = 5 * time.Second

func (d *Daemon) allReposPath() string { return filepath.Join(d.opt.Clones, clones.AllReposFile) }

// allReposStat tracks the last observed stat of all-repos.json so allReposLoop skips opening and
// JSON-unmarshaling the file when nothing changed. A file's stat is only trusted if its mtime was
// already older than allReposSettle when it was read, preventing a same-size overwrite within one
// filesystem mtime tick from being silently skipped on later ticks.
type allReposStat struct {
	said    string // the last failure logged, so one that lasts is logged once
	hasStat bool
	lastMod time.Time
	lastSz  int64
	missing bool
}

const allReposSettle = 2 * time.Second

func (s *allReposStat) poll(d *Daemon, now time.Time) (read bool) {
	path := d.allReposPath()
	fi, statErr := os.Stat(path)
	if s.hasStat {
		unchanged := statErr == nil && !fi.IsDir() && !s.missing &&
			fi.ModTime().Equal(s.lastMod) && fi.Size() == s.lastSz
		stillMissing := os.IsNotExist(statErr) && s.missing
		if unchanged || stillMissing {
			d.setMu.Lock()
			skip := d.settings.AllSeq != allUnknown
			d.setMu.Unlock()
			if skip {
				return false
			}
		}
	}
	if err := d.takeAllRepos(); err != nil {
		s.hasStat = false
		if err.Error() != s.said {
			d.log.Printf("taking the settings for all repos: %v", err)
			s.said = err.Error()
		}
		return true
	}
	s.said = ""
	switch {
	case statErr == nil && !fi.IsDir():
		// Only cache the stat once the file's mtime has settled past allReposSettle so a rapid
		// same-size rewrite sharing this mtime tick is still re-read on the next tick.
		if now.Sub(fi.ModTime()) > allReposSettle {
			s.hasStat, s.missing, s.lastMod, s.lastSz = true, false, fi.ModTime(), fi.Size()
		} else {
			s.hasStat = false
		}
	case os.IsNotExist(statErr):
		s.hasStat, s.missing = true, true
	default:
		s.hasStat = false
	}
	return true
}

func (d *Daemon) allReposLoop(ctx context.Context) {
	t := time.NewTicker(allReposEvery)
	defer t.Stop()
	var st allReposStat
	for {
		// At the start too: a clone that joined since takes what is there.
		st.poll(d, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// allUnknown is AllSeq when settings.json couldn't be used (loadSettings), so which write it last
// took isn't known. Taken as none, every write would be taken again at the start and saved over the
// file: files the person had turned off in this repo came back on, and their other choices were
// lost (Opus's review of 8dd57383). The next read of the record notes the write it is at instead,
// in memory alone, and takes only later ones. A save before that read keeps allUnknown in the file,
// so a restart does the same.
const allUnknown = -1

// takeAllRepos copies into this clone's settings what the record set since the write they last
// took, and saves them.
func (d *Daemon) takeAllRepos() error {
	rec, err := web.ReadAllRepos(d.allReposPath())
	if err != nil {
		return err
	}
	d.setMu.Lock()
	defer d.setMu.Unlock()
	cur := d.settings
	if cur.AllSeq == allUnknown {
		// With no record yet, its first write is a later one.
		d.settings.AllID, d.settings.AllSeq = rec.ID, rec.Seq
		return nil
	}
	if rec.ID == "" || rec.ID == cur.AllID && rec.Seq <= cur.AllSeq {
		return nil
	}
	set := cur.view()
	if !rec.Since(&set, cur.AllID, cur.AllSeq) {
		set.FilesSet = nil // nothing new: only the write is noted
	}
	_, err = d.setSettingsLocked(set, rec.ID, rec.Seq)
	return err
}
