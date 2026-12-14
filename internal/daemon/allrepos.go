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

func (d *Daemon) allReposLoop(ctx context.Context) {
	t := time.NewTicker(allReposEvery)
	defer t.Stop()
	var (
		said    string // the last failure logged, so one that lasts is logged once
		hasStat bool
		lastMod time.Time
		lastSz  int64
		missing bool
	)
	path := d.allReposPath()
	for {
		// Skip reading and JSON-unmarshaling all-repos.json when os.Stat shows an unchanged file
		// older than 2 s (or still absent), avoiding sub-tick mtime races on rapid same-size edits.
		fi, statErr := os.Stat(path)
		skip := false
		if hasStat {
			unchanged := statErr == nil && !fi.IsDir() && !missing &&
				fi.ModTime().Equal(lastMod) && fi.Size() == lastSz && time.Since(lastMod) > 2*time.Second
			stillMissing := os.IsNotExist(statErr) && missing
			if unchanged || stillMissing {
				d.setMu.Lock()
				skip = d.settings.AllSeq != allUnknown
				d.setMu.Unlock()
			}
		}
		if !skip {
			if err := d.takeAllRepos(); err != nil {
				hasStat = false
				if err.Error() != said {
					d.log.Printf("taking the settings for all repos: %v", err)
					said = err.Error()
				}
			} else {
				said = ""
				switch {
				case statErr == nil && !fi.IsDir():
					hasStat, missing, lastMod, lastSz = true, false, fi.ModTime(), fi.Size()
				case os.IsNotExist(statErr):
					hasStat, missing = true, true
				default:
					hasStat = false
				}
			}
		}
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
