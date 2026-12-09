package daemon

import (
	"context"
	"maps"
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
	var said string // the last failure logged, so one that lasts is logged once
	for {
		// At the start too: a clone that joined since takes what is there.
		if err := d.takeAllRepos(); err != nil && err.Error() != said {
			d.log.Printf("taking the settings for all repos: %v", err)
			said = err.Error()
		} else if err == nil {
			said = ""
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
//
// A record that can't be used isn't noted (#1349): if it became usable again, its writes would all
// look new. Its digest is kept instead (AllOver), and a record the page saves over it, which says
// so (AllReposRecord.Replaced), is taken whole, as a first record would be.
const allUnknown = -1

// takeAllRepos copies into this clone's settings what the record set since the write they last
// took, and saves them.
func (d *Daemon) takeAllRepos() error {
	rec, err := web.ReadAllRepos(d.allReposPath())
	if err != nil {
		return err
	}
	return d.takeAllReposRecord(rec)
}

// takeAllReposRecord is takeAllRepos, given what reading the record gave. The loop and the page's
// callback each read it before taking setMu, so the one that read it first can come here second,
// with an older write than the clone has taken: that read is dropped.
func (d *Daemon) takeAllReposRecord(rec web.AllReposRecord) error {
	d.setMu.Lock()
	defer d.setMu.Unlock()
	cur := d.settings
	if rec.Unusable != "" {
		// Nothing it holds can be read, so nothing is taken, and the write this clone is at stands:
		// a record saved over it has an ID of its own, and is taken whole.
		if cur.AllSeq == allUnknown {
			d.settings.AllOver = rec.Unusable
		}
		return nil
	}
	mark := cur.allMark()
	if cur.AllSeq == allUnknown {
		if rec.Replaced == "" || rec.Replaced != cur.AllOver {
			// With no record yet, its first write is a later one.
			d.settings.AllID, d.settings.AllSeq, d.settings.AllMissed, d.settings.AllOver = rec.ID, rec.Seq, nil, ""
			return nil
		}
		mark = allMark{} // saved over the record this clone couldn't use: every write is since
	}
	if rec.ID == "" || rec.ID == mark.ID && (rec.Seq < mark.Seq || rec.Seq == mark.Seq && len(mark.Missed) == 0) {
		return nil
	}
	set := cur.view()
	took, missed := rec.SinceMissed(&set, mark.ID, mark.Seq, mark.Missed)
	if !took {
		if rec.ID == mark.ID && rec.Seq == mark.Seq && maps.Equal(missed, mark.Missed) {
			return nil // a write it couldn't read still can't be
		}
		set.FilesSet = nil // nothing new: only the write is noted
	}
	_, err := d.setSettingsLocked(set, allMark{ID: rec.ID, Seq: rec.Seq, Missed: missed})
	return err
}
