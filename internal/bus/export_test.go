package bus

import "context"

// SetTestBeforeSet sets testBeforeSet for the package's external tests.
func SetTestBeforeSet(f func(refs []string)) { testBeforeSet = f }

// TeamGenesis is teamGenesis for the package's external tests.
func TeamGenesis() string { return teamGenesis }

// ReadCommits reads the commits named, in one read, as Log reads a page.
func (r *Repo) ReadCommits(ctx context.Context, shas []string, max int64) ([]Commit, error) {
	sizes, err := r.sizes(ctx, shas)
	if err != nil {
		return nil, err
	}
	return r.readCommits(ctx, shas, sizes, max)
}

// HoldSet takes the lock setRefs takes, as a Fetch setting refs would hold it, and returns its
// release.
func (r *Repo) HoldSet() func() {
	if err := r.setMu.lock(context.Background()); err != nil {
		panic(err)
	}
	return r.setMu.unlock
}
