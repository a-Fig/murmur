// Package daemon is the per-clone process that owns the bus for its device: the only process
// that polls the remote and the only one that writes this device's refs. Sessions on the device
// reach it through package client.
package daemon

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a-Fig/murmur/internal/atomicfile"
	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/gitx"
	"github.com/a-Fig/murmur/internal/proc"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/publicrepo"
	"github.com/a-Fig/murmur/internal/t3db"
	"github.com/a-Fig/murmur/internal/tags"
	"github.com/a-Fig/murmur/internal/title"
	"github.com/a-Fig/murmur/internal/web"
)

// Options configure a daemon. Zero values take the defaults in docs/design/.
type Options struct {
	GitDir string // the clone's git common dir, absolute
	// TempDir is the temp folder a send may read files from, besides the clone's worktrees (#690):
	// "" is the system's, os.TempDir, and on macOS and Linux /tmp as well.
	TempDir string
	Poll    time.Duration // how often to check the remote; 3 s
	// QuietPoll is how often to check it while no session is live and no page is open: 30 s. A
	// daemon that is only waiting to wake a T3 thread (see Idle) needn't look as often as one with
	// an agent working; it is never faster than Poll.
	QuietPoll  time.Duration
	Heartbeat  time.Duration // how often to re-push presence when nothing changed, give or take a fifth; 2 min
	StaleAfter time.Duration // presence unchanged this long means the device is gone; 6 min
	ColorHold  time.Duration // presence unchanged this long lets the device's picked colour go; a week (color.go)
	// FetchLimit is how long one fetch may take within a sync: 15 s. A ref that runs past it on its
	// own is set aside; SlowFetchLimit is how long its fetch may then take, outside the syncs: 10 min.
	FetchLimit, SlowFetchLimit time.Duration
	// TidyEvery is how often the refs fetches leave are removed (tidyLoop): 30 s.
	TidyEvery time.Duration
	// OwnTipWait is how long a write to this device's log, once pushed, waits for a running sync
	// before leaving the sync to queue it for this device's own sessions (leaveOwnTip): 2 s,
	// longer than a sync takes when nothing is slow.
	OwnTipWait time.Duration
	// PendingRetry is the first wait before a send whose push ended unsure is pushed again, doubled
	// each time to a minute; PendingGiveUp how long it is tried before it is given up (pending.go).
	PendingRetry, PendingGiveUp time.Duration
	// PendingPush is how long one such push again may take, pushTimeout by default.
	PendingPush time.Duration
	// OwnFetchLimit bounds the fetch of this device's own log's tip when a write to it is refused
	// (overRemoteTip): a send waits on it, and every other write behind writeMu. 20 s.
	OwnFetchLimit time.Duration
	// ReadFirstLimit is how long a sync may take over the names registry and every presence, which
	// it reads before the logs: 15 s, and never more than half of what is left of the sync.
	// A registry read that stalls (the check of one missing from the listing asks the remote again)
	// then can't use up the time the logs it fetched need.
	ReadFirstLimit time.Duration
	// FirstSyncLimit is how long the daemon's first sync may take before the background loops start
	// and a later sync tries again: 10 s. The daemon answers before it, but a registration and the
	// requests that want what it reads (who, send, lookup) wait for it, as long as this at most (#372).
	FirstSyncLimit time.Duration
	// PollCap is the slowest the poll gets while a session is live and nothing is happening: 15 s.
	// FastFor is how long after a conversation moves (this device sends a message, or queues one
	// for a session here or hands one over to it, or a session starts) the poll stays at Poll: 3 min (#93).
	// Neither is ever below Poll.
	PollCap, FastFor time.Duration
	// Idle is how long a daemon with no sessions, no open page and no T3 thread to wake (see
	// holdsRouteLocked) goes on before it exits: 10 min. Negative: never.
	Idle time.Duration
	// SessionGrace is how long a session whose connection dropped stays registered, for the same
	// session ID to take it over: 60 s. Its MCP server restarts while the conversation carries on.
	SessionGrace time.Duration
	// StoppedInbox is how long a stopped session's inbox is kept for it to come back to: 24 h.
	StoppedInbox time.Duration
	// FileKeep is how long a sender leaves a message's files on the remote, and how long a receiver
	// keeps its copies (#570): 7 days. The remote holds a ref's objects for as long as the ref is
	// there. FilePrune is how often the daemon looks for files past it: an hour.
	FileKeep  time.Duration
	FilePrune time.Duration
	// FilesPerDay is how many bytes of files this device uploads in 24 hours at most, and FilesHeld
	// how many it keeps of the files it sent and fetched, the oldest going first past it (#739):
	// 200 MB and 1 GB.
	FilesPerDay int64
	FilesHeld   int64
	// MuteGrace is how long after a session mutes another it still gets that session's direct
	// messages (see mutedHereLocked): 30 s. Negative: none.
	MuteGrace time.Duration
	// NameSource is where the randomness for session names comes from: crypto/rand's reader.
	// Tests give two devices the same one, to make them pick the same name.
	NameSource io.Reader
	// NameRetry is how long the first retry after a failed name assignment waits: 15 s. It
	// doubles with each failure in a row.
	NameRetry time.Duration
	// NamePool is how many names a daemon keeps registered ahead for sessions it has yet to start,
	// so that a new session has its name at once, without the remote: 10, enough for a burst of new
	// sessions (T3 reopening several threads at once) while the remote is slow or down. Whenever it
	// holds fewer, the daemon sets more aside. Negative: none, and every session waits for its name
	// to land in the registry.
	NamePool int
	// PushRetry is how long a handoff of a message as a turn that never got started (no `t3`
	// to run, no socket to connect to) waits before its one retry: 2 s. Any other failure may have
	// handed the message over, so it is not repeated, and a second failure of this kind too leaves
	// the message to the hook's notice.
	PushRetry time.Duration
	// ReceiptGather is how long the marks this device's sessions make on messages that asked for
	// receipts gather before they go on the bus as one receipt (#26): 3 s. A message queued and handed
	// over within it costs one mark, not two.
	ReceiptGather time.Duration
	// ReceiptGap is the least time between two receipts from this device: 15 s.
	ReceiptGap time.Duration
	// TellWait is how long a sender that asked to be told how far its message got (#276) waits
	// before it is told that not every recipient has got that far: 30 min.
	TellWait time.Duration
	// ContinueHold is how long a Stop's continuation of a turn counts as at work outside T3 before
	// another hook of the session shows the turn went on: 2 min (see continueTurnLocked).
	ContinueHold time.Duration
	// PageAddr is where the page for humans is served: 127.0.0.1:0, a random port on loopback.
	// A host other than 127.0.0.1 is refused: off loopback anyone on the network could reach the
	// page, and on another loopback address the page's Host check would refuse every request.
	PageAddr string
	// PageListener is the page's listening socket, inherited from a daemon that restarted onto an
	// update (#255). Run takes it, and closes it if it doesn't serve the page on it.
	PageListener *os.File
	// PageOpen is how recently a page someone can see must have called its API to count as open,
	// which keeps the daemon running like a session does: 2 min. A hidden tab's calls don't count.
	PageOpen time.Duration
	// PageMessages is how many messages the page can look back on: 500. A daemon that starts reads
	// that many back from the logs it has (history.go).
	PageMessages int
	// SnapshotTimeout bounds the git a snapshot of a tool call's worktree runs (#21): 4 s. Tests on a
	// loaded machine raise it.
	SnapshotTimeout time.Duration
	// TitleEvery is how often the titles of the sessions' conversations are read from their
	// clients' state, and the least time between two reads of one: 5 s (#66).
	TitleEvery time.Duration
	// ThreadState reads a T3 thread's state from T3's database, for whether it is settled and how
	// long it has been idle (see threads.go). Nil uses batched t3db.StatesOf / t3db.StateOf; tests
	// put a stand-in here. It is read every TitleEvery.
	ThreadState func(ctx context.Context, cli, home, thread string) (t3db.State, error)
	// ThreadOf finds a T3 thread from a provider session's native ID in T3's database, used as a
	// fallback when a hook learns the native ID for a T3 session whose MCP server had neither
	// T3CODE_THREAD_ID nor Native (see threads.go, #886). Nil uses t3db.ThreadOf; tests put a
	// stand-in here.
	ThreadOf func(ctx context.Context, cli, home, native string) (string, error)
	// CodexLineage reads who started a Codex thread from Codex's state (title.CodexLineage), for
	// the sessions another session started (codexkids.go). Tests put a stand-in here.
	CodexLineage func(ctx context.Context, dir, thread string) (title.Lineage, error)
	// Consent says whether the user has joined Murmur in this clone (nil: always). A daemon exists
	// only for a user who did: it won't start without it, refuses requests once it is gone, and
	// stops within ConsentPoll of it going, so a leave that races a daemon still starting ends that
	// daemon too.
	Consent     func() bool
	ConsentPoll time.Duration // how often to look; 1 s
	Log         *log.Logger
	// Report, if set, runs in the background for as long as the daemon serves: it tells
	// murmur.afig.dev the repo's address if the repo is public and nobody has yet
	// (internal/publicrepo). Tests leave it unset.
	Report func(context.Context)
	// Update installs releases, then requests a safe restart.
	Update func(context.Context, func())
	// ListCollaborators lists GitHub collaborators for automatic rotation. Tests can supply
	// a stand-in for the authenticated GitHub CLI.
	ListCollaborators func(context.Context, string) ([]string, error)
	// MeshSigning is for tests that need a mesh with the setting explicitly "off" or left unset
	// by an "older" owner. The default turns signing on in new meshes only; an existing policy with
	// no setting keeps none (#1588).
	MeshSigning string
	// Version, if set, is this binary's version and what is known of a newer release, for the
	// page (#240). The daemon adds whether an installed update is waiting. The page calls for
	// it every few seconds, so it must not reach the network.
	Version func() web.Version
	// Updates, if set, lets the page show and change how this machine updates itself (#1045).
	Updates web.Updates
	// Clones, if set, is the user's record of this machine's joined clones (internal/clones): the
	// daemon adds its clone there as it starts, so a clone that joined before the record existed
	// is on it too. Tests leave it unset.
	Clones string
	// Joined, if set, reports whether a clone on Clones is still in Murmur (join.Joined), so left
	// clones aren't offered on the page (#1277). Nil means all recorded clones count.
	Joined func(gitDir string) bool
	// Repos, if set, lets the page list this machine's clones and switch to another's page (#348).
	Repos web.Repos
	// ThemePath is the user's theme file shared across clones.
	ThemePath string
}

const defaultPageAddr = "127.0.0.1:0"

func (o *Options) defaults() {
	if o.Poll == 0 {
		o.Poll = 3 * time.Second
	}
	if o.QuietPoll == 0 {
		o.QuietPoll = 30 * time.Second
	}
	if o.PollCap == 0 {
		o.PollCap = 15 * time.Second
	}
	if o.OwnTipWait == 0 {
		o.OwnTipWait = 2 * time.Second
	}
	if o.PendingRetry == 0 {
		o.PendingRetry = 5 * time.Second
	}
	if o.OwnFetchLimit == 0 {
		o.OwnFetchLimit = 20 * time.Second
	}
	if o.PendingPush == 0 {
		o.PendingPush = pushTimeout
	}
	if o.PendingGiveUp == 0 {
		o.PendingGiveUp = pendingGiveUp
	}
	if o.FetchLimit == 0 {
		o.FetchLimit = 15 * time.Second
	}
	if o.SlowFetchLimit == 0 {
		o.SlowFetchLimit = 10 * time.Minute
	}
	if o.TidyEvery == 0 {
		o.TidyEvery = 30 * time.Second
	}
	if o.ReadFirstLimit == 0 {
		o.ReadFirstLimit = 15 * time.Second
	}
	if o.FirstSyncLimit == 0 {
		o.FirstSyncLimit = 10 * time.Second
	}
	if o.FastFor == 0 {
		o.FastFor = 3 * time.Minute
	}
	if o.Heartbeat == 0 {
		o.Heartbeat = 2 * time.Minute
	}
	if o.ReceiptGather == 0 {
		o.ReceiptGather = 3 * time.Second
	}
	if o.ReceiptGap == 0 {
		o.ReceiptGap = 15 * time.Second
	}
	if o.TellWait == 0 {
		o.TellWait = 30 * time.Minute
	}
	if o.StaleAfter == 0 {
		o.StaleAfter = 6 * time.Minute
	}
	if o.Idle == 0 {
		o.Idle = 10 * time.Minute
	}
	if o.SessionGrace == 0 {
		o.SessionGrace = time.Minute
	}
	if o.StoppedInbox == 0 {
		o.StoppedInbox = 24 * time.Hour
	}
	if o.FileKeep == 0 {
		o.FileKeep = 7 * 24 * time.Hour
	}
	if o.FilePrune == 0 {
		o.FilePrune = time.Hour
	}
	if o.FilesPerDay == 0 {
		o.FilesPerDay = 200 << 20
	}
	if o.FilesHeld == 0 {
		o.FilesHeld = 1 << 30
	}
	if o.MuteGrace == 0 {
		o.MuteGrace = 30 * time.Second
	}
	if o.NameSource == nil {
		o.NameSource = rand.Reader
	}
	if o.NameRetry == 0 {
		o.NameRetry = 15 * time.Second
	}
	if o.NamePool == 0 {
		o.NamePool = 10
	}
	if o.PushRetry == 0 {
		o.PushRetry = 2 * time.Second
	}
	if o.ContinueHold == 0 {
		o.ContinueHold = 2 * time.Minute
	}
	if o.PageAddr == "" {
		o.PageAddr = defaultPageAddr
	}
	if o.PageOpen == 0 {
		o.PageOpen = 2 * time.Minute
	}
	if o.PageMessages == 0 {
		o.PageMessages = 500
	}
	if o.TitleEvery == 0 {
		o.TitleEvery = 5 * time.Second
	}
	if o.CodexLineage == nil {
		o.CodexLineage = title.CodexLineage
	}
	if o.ConsentPoll == 0 {
		o.ConsentPoll = time.Second
	}
	if o.Log == nil {
		o.Log = log.New(os.Stderr, "", log.LstdFlags)
	}
}

// ErrUpdated means a verified binary is installed and Run released the clone lock; the caller can restart it.
var ErrUpdated = errors.New("daemon binary updated")

// Updated is the ErrUpdated Run returns when it served the page: Page holds the page's listening
// socket open, for the new daemon to inherit, and the caller closes it once that has started. The
// port stays bound from one daemon to the next, so nothing else can take it in between and be sent
// what an open tab sends there (#255).
type Updated struct{ Page *os.File }

func (*Updated) Error() string { return ErrUpdated.Error() }
func (*Updated) Unwrap() error { return ErrUpdated }

// ErrRunning means another daemon already holds this clone's lock.
var ErrRunning = errors.New("a daemon is already running for this clone")

// ErrNoConsent means the user hasn't joined Murmur in this clone, or has left since.
var ErrNoConsent = errors.New("this clone hasn't joined " + brand.Product)

// push publishes to the bus, if the user still has this clone joined. The checks at start and on
// each request leave a window for a leave to land in, and the loops that publish on their own (the
// device's presence, the names registry) would put the device on the remote in it: the watcher
// stops the daemon only a second later, and a daemon that was still starting has no daemon.json
// for Stop to find. goodbye is not a publication in that sense and doesn't come through here: it
// takes the device off the remote.
//
// A device pushes one ref at a time. Its presence, its log and the names registry used to be pushed
// each from its own goroutine, and a session starting or stopping set off two or three pushes in
// the same second; GitHub then refused one of them now and then with "[remote rejected] (failed)",
// which is not a lease refusal and cost a retry (see "Pushes" in docs/design/transport.md).
// Pushes from other devices still meet this device's on GitHub; bus.Push sends a push refused that
// way again, within this device's turn.
func (d *Daemon) push(ctx context.Context, sha, ref string, mode bus.PushMode, expect string) error {
	return d.pushFrom(ctx, d.repo, sha, ref, mode, expect, nil)
}

// pushFrom is push from repo, which is d.repo or a copy of it that keeps its objects elsewhere
// (bus.Repo.Scratch).
//
// still, if not nil, is asked once the turn is had: false, and nothing is pushed.
func (d *Daemon) pushFrom(ctx context.Context, repo *bus.Repo, sha, ref string, mode bus.PushMode, expect string, still func() bool) error {
	if !d.takePush(ctx) {
		return notPushedError{ctx.Err()}
	}
	defer d.donePush()
	// After the wait, which can be a push or two long: a leave may have landed meanwhile.
	if !d.consented() {
		return ErrNoConsent
	}
	if d.hidden.Load() {
		return ErrInvisible
	}
	if err := ctx.Err(); err != nil {
		return notPushedError{err} // git isn't started for it
	}
	if still != nil && !still() {
		return notPushedError{errSendOff} // turned off while this send waited its turn (#765)
	}
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	var err error
	if push := func() error { return repo.Push(ctx, sha, ref, mode, expect) }; d.testPush != nil && ref == d.meshRef() {
		err = d.testPush(push) // the caller holds writeMu, which guards it
	} else {
		err = push()
	}
	d.health.pushed(ctx, ref, err)
	if cut := ctx.Err(); err != nil && cut != nil && !errors.Is(err, cut) {
		// Git, stopped at the push's time, says only how it ended. A caller can tell from this
		// that the push was cut off, and so may land yet (uploadLost).
		err = fmt.Errorf("%w: %w", cut, err)
	}
	return err
}

// notPushedError is what a push ends with when its time ran out, or the daemon stopped, before
// git was started for it: nothing was sent, which the same error from a push under way doesn't
// say (pushRefused). It reads as what it wraps.
type notPushedError struct{ error }

func (e notPushedError) Unwrap() error { return e.error }

// pushTimeout bounds one push, so a push that hangs doesn't hold up the device's others for good.
const pushTimeout = time.Minute

// takePush waits for this device's turn to push, and reports whether it got it before ctx ended.
// donePush gives the turn back.
func (d *Daemon) takePush(ctx context.Context) bool {
	select {
	case d.pushOne <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (d *Daemon) donePush() { <-d.pushOne }

// consented reports whether the user's consent to run in this clone stands.
func (d *Daemon) consented() bool { return d.opt.Consent == nil || d.opt.Consent() }

// maxInbox caps each session's unread messages; the oldest go first.
const maxInbox = 200

// Daemon is one running daemon. Lock order: syncMu, then advMu, then mu; or writeMu, then advMu,
// then mu. leaveOwnTip tries advMu with mu held, which never waits.
type Daemon struct {
	opt     Options
	repo    *bus.Repo
	dir     string
	device  string
	signKey ed25519.PrivateKey // seals this device's presence (keys.go)
	boxKey  *ecdh.PrivateKey   // opens what is encrypted for this device
	host    string
	owner   string
	token   string // the sessions' secret, in daemon.json
	pageTok string // the page's secret (#42): the address carries it, so it opens the page, not the sessions' port
	// repoName is the repository's name from its remote's address; repoSlug is its owner/name
	// (clones.SlugOf). The page shows both.
	repoName, repoSlug string
	// repoAddr is the remote as github.com/<owner>/<name> (publicrepo.Address), or "" when it isn't
	// on GitHub. A registry entry's commit fingerprint is made from it (authorPrint).
	repoAddr string
	// page is the page's server, nil until it is made and when the page isn't served. OpPageKey
	// asks it for a key.
	page    atomic.Pointer[web.Server]
	started time.Time
	log     *log.Logger

	// maxRecord and maxSnapshot are the largest commits read from a device's log or presence, and
	// from the names registry (bus.MaxRecord, bus.MaxSnapshot; tests lower them).
	maxRecord, maxSnapshot int64

	// savesHeld puts off saveLocked while a page of a log is applied, under mu throughout, so the
	// page saves state.json once and not once for each tags event in it (see applyPageLocked).
	savesHeld bool
	// keptState is where the start kept a copy of a state.json that doesn't decode, before the
	// identity could rewrite it (keepDamagedState), so loadState keeps no second one.
	keptState string

	mu            sync.Mutex
	sessions      map[string]*session
	peers         map[string]*peer
	known         map[string]string // local copy of each bus ref: ref → SHA last fetched
	st            state
	recent        []proto.EventView
	lastActive    time.Time
	registrations uint64 // gives each hello a distinct in-memory generation
	mode          syncMode
	pending       []bus.Event // what arrived while down, for sessions that reconnect
	heldTags      []bus.Event // changes to tags read then for sessions not known yet (holdForLocked)
	// heldPrompts are turns' prompts that came while no session of their client was connected, kept
	// for the session's return (holdPromptLocked).
	heldPrompts []heldPrompt
	caughtUp    map[string]bool // sessions already given pending
	// backlog lists the mesh refs the first listing showed that haven't been read yet: they are
	// read under the mode the daemon started in, and the mode turns normal once all have been.
	// nil until that listing.
	backlog     map[string]bool
	backlogAt   time.Time     // when the backlog was taken
	backlogHold time.Time     // when the backlog began waiting for team history
	backlogHeld time.Duration // time already spent waiting for team history
	unfetched   map[string]fetchFail
	// slowRef is the ref being fetched outside the syncs, "" if none, and slowCancel stops that fetch.
	slowRef    string
	slowCancel context.CancelFunc
	junkTried  map[string]time.Time // blocking refs clearOwnJunk last tried to delete, and when
	lastPollOK time.Time            // when the last successful sync listed the remote (monotonic)
	othersAged time.Time            // when the notes of others' files refs were last aged (monotonic)
	// uploads is the files this device pushed within uploadReuse, by their sum (filesSum), for a send
	// of the same ones to take the same ref (reuseFilesLocked, #739).
	uploads map[[32]byte]*recentUpload
	// sending is, by the files' sum, the send that is uploading those files: closed, and gone,
	// when its message is out or has failed. A send of the same files waits for it (putFiles, #763).
	sending map[[32]byte]chan struct{}
	// filesBusy is the directories of files a send or a fetch is writing, which holdFilesHeld
	// leaves alone (pinFilesDir).
	filesBusy map[string]int
	// filesEvicting is the directories holdFilesHeld is deleting, each closed when the delete is
	// over, which pinFilesDir waits for.
	filesEvicting map[string]chan struct{}
	// convAt is when a conversation last moved, for how fast to poll (see pollEvery); zero if none
	// has since the daemon started.
	convAt time.Time
	// namesChecked says the registry has been looked at since this daemon started, even if its
	// tip is the one state.json recorded.
	namesChecked bool
	// assigning says the assigner has a push of session names (wants) in flight. While it is true,
	// pendingShares records unnamed (t3, claude) key pairs seen by shareNameLocked and
	// pendingRekeys records unnamed keys moved by rekeyLocked, so a name landing from that push
	// reaches the session's new key and its conversation's other key instead of causing a second
	// name (#874). stoppedKeys is, by ID, the key each session whose grace ran out meanwhile was
	// on, so a name landing for a stopped session is its last only if it was asked for the key the
	// session stopped on (noteStoppedNameLocked). Under mu.
	assigning     bool
	pendingShares []pendingShare
	pendingRekeys []pendingRekey
	stoppedKeys   map[string]string
	// presenceCut is how many sessions the last presence left out to keep to bus.MaxSessions (see
	// capSessions), so that is logged when it changes, not on every heartbeat.
	presenceCut int
	// presenceFirst, when not nil, is closed once a presence listing the sessions started since it
	// was made has been pushed or has failed. A session's start on the log and its name's
	// assignment wait for it, so the push that shows the session goes first (see awaitPresence).
	presenceFirst chan struct{}
	// presenceSending is presenceFirst once a presence has taken it, until that presence has been
	// pushed or has failed.
	presenceSending chan struct{}
	// personClashes is the people's names a second device's presence has said since this daemon
	// started, logged once each (see notePersonLocked).
	personClashes map[string]bool
	// lastPage is when a page someone can see last called its API, zero if none has. msgs is the
	// page's messages, oldest first, msgSeq the number of the newest, msgIDs the IDs the page
	// knows those in msgs by (pageMsg.id) and msgKeys which messages they are (msgKey).
	lastPage time.Time
	// lastApp is when the desktop app's page last called, seen or not: it keeps the daemon from
	// exiting, and does nothing else lastPage does (docs/design/desktop.md).
	lastApp time.Time
	msgs    []pageMsg
	msgSeq  uint64
	msgIDs  map[string]bool
	msgKeys map[string]bool
	// idOwner is, by event ID, which message (msgKey) the page knows by that ID plain, for as
	// long as a page may hold it: while it is in msgs, and until idKeep more have been dropped
	// since it was. idGone is the IDs whose owner was dropped, oldest first (pageIDLocked).
	idOwner map[string]string
	idGone  []string
	// ownMsgs is how many of msgs are to or from this device's person (direct, capped by
	// maxPersonLog), and groupMsgs is how many are other senders' messages in groups they have
	// posted in (capped apart by maxGroupLog), neither counted against PageMessages (#1266).
	// personLogLines and groupLogLines track the line counts of person-messages.jsonl and
	// group-messages.jsonl so both can be cut back at runtime; groupLogged tracks which retained
	// group message keys have actually reached group-messages.jsonl.
	ownMsgs        int
	groupMsgs      int
	personLogLines int
	groupLogLines  int
	groupLogged    map[string]bool
	savedGroups    []string // last membership saved to person-groups.json
	// historyKick wakes historyLoop, which reads the page's earlier messages back from the logs
	// (history.go). historyWant is closed, by historyAsked, when a page or a lookup first asks for
	// them, and historyRead once they have been read for the first time, done or not; both are nil
	// for a daemon Run didn't start. historyOwed is the logs whose backlog was given up on before
	// it was fetched, which are read back once it is; under mu.
	historyKick  chan struct{}
	historyWant  chan struct{}
	historyRead  chan struct{}
	historyAsked sync.Once
	historyOwed  map[string]bool
	// historyLate says a call waited historyWait for the first read and it hadn't come, so no
	// other call waits for it (awaitHistory).
	historyLate atomic.Bool
	// acts is what sessions did other than send messages, for the page (activity.go), oldest
	// first; actSeq the number of the newest, actIDs the IDs in acts, and actSeen what each
	// session's presence last said of it, by address.
	acts    []pageAct
	actSeq  uint64
	actIDs  map[string]bool
	actSeen map[string]sessSeen
	// brackets holds the tool calls in flight whose start was snapshotted, by Claude session and
	// tool-use ID (see toolStart). snapLogged is when a failed snapshot was last logged.
	brackets   map[string]*bracket
	snapLogged time.Time
	// ending counts the calls whose end is being judged in the background (see toolEnd).
	ending int
	// panicLogged is when a panic in judging a call was last logged. survivePanics keeps such a
	// panic from crashing a test binary, for the test that causes one on purpose (see toolEnd).
	panicLogged   time.Time
	survivePanics bool
	// unsnapped holds a channel for each ended call whose worktree hasn't been snapshotted again
	// yet, closed when it has; the next call's start waits for them (see toolStart).
	unsnapped []chan struct{}
	// pushing is the sessions a handoff goroutine is working for, and pushWarned those whose last
	// handoff failed or that have no way to be handed a message, so that is logged once, not for every
	// message (see deliver.go).
	updating bool // under mu: no new handoffs after the safe restart point
	// updateReady says an update is installed and restartWhenIdle is waiting to restart onto it;
	// restartAsked, that the page asked for the restart, so an open page no longer holds it back.
	updateReady, restartAsked bool
	pushing                   map[string]bool
	pushWarned                map[string]bool
	// unsavedWait is how long handoffs wait after one that wasn't tried because its mark couldn't
	// be saved (errUnsaved): PushRetry after the first, doubling with each failed retry up to
	// unsavedWaitMax (#952). No handoff starts before unsavedUntil. Both are zero again once a mark
	// is saved, and the first failure after that is logged.
	unsavedWait  time.Duration
	unsavedUntil time.Time
	// introduced is, for each conversation, the senders it has had a message from as a turn, so
	// later turns from them can say less (#216). It is keyed by the session's key, not its ID: a
	// Claude Code session that /clears keeps its ID but starts a conversation that has seen nothing,
	// and one that /resumes goes back to a conversation that has. It is kept in memory only: a daemon
	// that restarts introduces each sender once more, which errs the safe way.
	introduced map[string]map[string]bool
	// pushedAt is when a message last went into each session as a turn: the session is at work from
	// then, as far as the wake setting goes, before anything else says so (see idleSinceLocked).
	pushedAt map[string]time.Time
	// threads is what T3's database last said about each T3 thread a session here is in, and
	// threadWarned the threads whose state couldn't be read, logged once (see threads.go).
	// threadRead is when the read that gave each thread's state began: a read that began after
	// the hook last saw a session at work, and finds no run, ends its turn (see hookBusyLocked).
	threads      map[threadKey]t3db.State
	threadRead   map[threadKey]time.Time
	threadWarned map[threadKey]bool
	// handedTo is, for each T3 thread, the messages lately handed to it as a turn, oldest first, so
	// another session's copy of one is not handed to it again (see noteHandedLocked), and handing
	// the messages on their way into one now, so another copy isn't handed over at the same time.
	handedTo map[threadKey][]handed
	handing  map[handing]bool
	// The sessions another session started, where T3 doesn't say so (codexkids.go): kids the
	// sessions here that are one, kidNative the children a hook named, by their client's ID,
	// with their parent's, codexLin who started each Codex thread read so far, and codexWarned
	// the threads whose read failed, logged once. All are made where they are first written.
	kids        map[string]kid
	kidNative   map[string]string
	codexLin    map[codexThread]title.Lineage
	codexWarned map[codexThread]bool

	// refused is when a presence claiming each device was last refused (see checkPresenceLocked), to
	// log it once a minute.
	refused    map[string]time.Time
	refusedSHA map[string]string // the presence last refused for each device, not read again; under mu
	// presenceListed is, for each device, the presence SHA the remote last listed and this daemon's
	// last good sync when it first did (colorDate's clamp): a presence read a sync or more after it
	// was listed, its fetch having failed or been cut short, is dated from before the gap, not from
	// the sync that read it (#1169). Under mu.
	presenceListed map[string]listedPresence

	// The team key (team.go). teamKeys is the team private keys this device holds, by TeamID;
	// teamChanged is closed and replaced when an epoch is read. Under mu. teamMu serializes the team
	// ref's writes; teamKick wakes teamLoop.
	teamKeys        bus.Keyring
	teamChanged     chan struct{}
	teamMu          sync.Mutex
	rotationMu      sync.Mutex // one collaborator comparison and rotation at a time
	teamKick        chan struct{}
	rotateKick      chan struct{}        // wakes autoRotate when the owner or its AutoRotate setting changes
	waitWarned      map[string]bool      // logs already said to be waiting for a key or signing check; under mu
	keyWaits        map[string]keyWait   // logs stopped for want of a team key, by ref; under mu
	missingPinSince map[string]time.Time // first wait for a missing signing pin, by log ref; under mu

	missingSigningTips map[string]missingSigningTip // by log ref; under mu
	// What the automatic check (auto_rotate.go) runs by, under mu: autoRev counts changes of owner,
	// mode and AutoRotate, and autoCancel stops the collaborator lookup in flight. autoWaitVerify
	// says a check was put off while the team history was being verified, and autoWaitKeys that one
	// is waiting until this device holds every team key: each wait ends only by what it waits for.
	autoRev        uint64
	autoCancel     context.CancelFunc
	autoWaitVerify bool
	autoWaitKeys   bool
	// syncSeq counts the syncs that got a listing, and teamReadSeq is the last of them that read the
	// team ref up to what it listed. unknownAt is, for each log stopped at a record encrypted for a
	// team key the team ref doesn't show, that record and the sync it was first met in
	// (openEventLocked). Under mu.
	syncSeq       int64
	teamReadSeq   int64
	repoModeStamp atomic.Uint64 // synchronizes the send queue with encryption mode changes
	teamReopen    bool          // restore lost keys from verified history on the next team read
	unknownAt     map[string]unknownKey
	signNoticed   map[string]time.Time // when each device's senders were last told their message was refused (signed.go); under mu
	signNoticeAt  time.Time            // when this hour of notices began, and how many were sent in it (signNoticeCap); under mu
	signNoticeN   int
	signsKick     chan struct{} // wakes signsLoop (signed.go)
	signsPages    int           // pages signsLoop has read, so it saves how far it got every so many; under mu

	polls atomic.Int64 // the remote listings tried, so a test can see the rate

	health health // what the page's health snapshot counts (health.go)

	syncMu sync.Mutex // serializes syncs, so an older listing is never applied after a newer one
	advMu  sync.Mutex // serializes processing of fetched refs
	// syncing says a sync holds advMu, or is about to take it, and ownLater is the tip of this
	// device's log that an append left for that sync to read (leaveOwnTip), "" if none. Both
	// under mu.
	syncing  bool
	ownLater string
	writeMu  sync.Mutex // serializes appends to this device's log
	// ownTip is the tip of this device's log that the next write builds on: the remote's, as last
	// known, or a send's still pending on top of it (pending.go). Under writeMu, as is the rest.
	ownTip    string
	pendSends []pendingSend
	pendBase  string    // the tip the first pending send was built on, which had landed
	pendFrom  time.Time // when the first pending send's push ended unsure
	pendRun   bool      // pendingLoop is running
	// testPush, set only by tests, stands in for a push of this device's log: it is given the real
	// one to call, or not.
	testPush func(push func() error) error
	// testFetch, set only by tests, stands in for the fetch of this device's own log (fetchOwn).
	testFetch func(ctx context.Context) error
	// testFetched, set only by tests, is called after each fetch of a sync (fetch).
	testFetched func(refs []string)

	// setMu guards settings and settings.json. No other lock is held while it is taken; a mode's
	// change (setMode) takes mu inside it.
	setMu    sync.Mutex
	settings pageSettings
	// settingsMove says st.SettingsMoves has names to move; wakeSnapshot looks before it copies.
	// settingsMoveFailed, under setMu, that the last try couldn't save, and the log has said so.
	settingsMove       atomic.Bool
	settingsMoveFailed bool
	// hidden and dnd say the device is invisible, or on do not disturb (settings.Mode, mode.go),
	// read without setMu by everything that writes to the bus or answers an agent.
	hidden, dnd atomic.Bool
	// The file switches (#765), read without setMu: Send files and Receive files for this device's
	// agents, and for its person on the page, each its own (Tyler, 2026-11-16).
	agentSend, pageSend atomic.Bool
	agentRecv, pageRecv fileSwitch
	repoFiles           *fileSwitch // signed repo policy, independent of the device switches
	// agentsSendOff and agentsReceiveOff are the settings that keep each from the agents, as saved,
	// for the page's state: they stand while the main switch is off too (Sol's review of #769).
	agentsSendOff, agentsReceiveOff atomic.Bool
	// deviceSubagents is this device's "Let subagents on this device use Murmur" switch (off by
	// default), repoSubagentsOff is the mesh owner's verified "Subagents can use Murmur" policy (on
	// by default, #1499), and subagentPolicyKnown says the clone has verified the repo's policy (via
	// a sync or verified cached TeamTip). Subagents may use Murmur only when deviceSubagents &&
	// subagentPolicyKnown && !repoSubagentsOff. subagentsEpoch increments whenever subagents turn
	// off so a queued subagent send cannot survive an off/on cycle.
	deviceSubagents, repoSubagentsOff, subagentPolicyKnown atomic.Bool
	subagentsEpoch                                         atomic.Uint64
	// presenceGone says this device's presence has been deleted since it went invisible.
	presenceGone atomic.Bool
	// lookNow says a sync begun from here on is wanted at once, whatever the poll's rate: the
	// device came back from invisible (setMode), and its colour waits for that sync. A sync that
	// begins clears it (pollOnce), and so does pollLoop's next wake (wakeEndsWait), which it ends
	// unless the poll is failing.
	lookNow atomic.Bool

	kick       chan struct{}
	pollWake   chan struct{} // wakes pollLoop when a session or a page comes, so it looks at once
	pushKick   chan struct{} // wakes pushLoop, which hands messages over to sessions as turns
	threadKick chan struct{} // wakes threadLoop when a hook learns a T3 session's native ID (#886)
	fileKick   chan struct{} // wakes fileLoop, which fetches the files messages for sessions here carry
	// pruneOwed says a prune of the remote's files refs was passed over, or cut short, because
	// the device was invisible (pruneFiles), and is run once it no longer is. Only fileLoop's
	// goroutine writes it.
	pruneOwed atomic.Bool
	fileOne   chan struct{} // held for a fetch of a message's files (fetchFiles)
	// fileMiss is the fetches for the page that failed, by files ref: when, and how. Guarded by mu.
	fileMiss map[string]fileMiss
	markKick chan struct{} // wakes receiptLoop, which writes this device's marks (receipts.go)
	pushSem  chan struct{} // bounds the handoffs running at once
	nameKick chan struct{} // wakes nameLoop, the only user of nameSrc
	nameSrc  io.Reader
	pushOne  chan struct{} // held while this device pushes to the remote (see push)
	quit     chan struct{}
	quitOnce sync.Once

	// bg tracks connection handlers and background writes, so Run returns only after they
	// have; bgCtx is cancelled when the daemon starts shutting down.
	bg    sync.WaitGroup
	bgCtx context.Context
	// unwriting says writeUnwritten is writing st.Unwritten; unwrittenWarned that a write of it
	// has failed since the last that landed, and was logged.
	unwriting, unwrittenWarned bool

	// firstSync is closed once Run's first sync is over, done or not (see awaitFirstSync). Nil for
	// a daemon Run didn't start, which has no first sync to wait for.
	firstSync chan struct{}
	// colorSettled says a full sync has checked this device's picked colour against its peers',
	// so its presence may carry it (color.go). presenceLanded is when the last presence of this
	// device's to reach the remote was built, and colorAwayAt when it was last found to have been
	// away so long that its colour must be settled again (colorAwayLocked), or came back from
	// invisible (setMode).
	colorSettled   bool
	presenceLanded time.Time
	colorAwayAt    time.Time
	// presenceCopied says the clone's own copy of this device's presence ref was written with a
	// presence of this run, and no fetch has brought the ref since, so later presences needn't be
	// written to it; presenceFetches counts those fetches (publishPresence).
	presenceCopied  bool
	presenceFetches uint64
	// hasPerson caches d.st.Person != "" so State() skips reading peer clones once named (#1277);
	// offerMu guards offerCache, which caches parsed state of other joined clones by (modTime, size).
	hasPerson  atomic.Bool
	offerMu    sync.Mutex
	offerCache map[string]offerCacheEntry
}

type session struct {
	// missedPrompt is the last prompt of the session that was no turn it waits on, and missedAt
	// when it came (missedPromptLocked).
	missedPrompt                                 string
	missedAt                                     time.Time
	id, agent, cwd, branch, doing, claudeSession string
	started                                      time.Time
	reconnect                                    bool // registered before, with a daemon that went away
	// worktree is the name of the folder the session's worktree is in, found when it registered.
	worktree string
	// since is, for a session back within StoppedInbox, when it stopped: what was sent after that
	// is its, however late this daemon reads it. Zero otherwise.
	since time.Time
	// dropped is when the session's connection dropped, zero while it is connected. Until the
	// grace runs out the session stays registered, and a hello with its ID takes it over; that
	// closes takeover, which the connection waiting out the grace is watching.
	dropped  time.Time
	takeover chan struct{}
	// key is what the session's name follows (see nameKey); name is "" until it lands.
	key, name string
	// clientPID is the MCP server's parent process, 0 if its hello gave none. A hook run by the
	// same process speaks for this session (see hookSessionsLocked).
	clientPID int
	// lastActive is when the session last made a request, or a hook of its did: its last tool call.
	// It is kept in memory and goes out with the next presence write, never as a write of its own.
	// Zero until its first.
	lastActive time.Time
	// route is how a message gets into the session as a turn (see deliver.go). It is local, like
	// claudeSession: the token in it opens the session's messaging socket, so it is never logged
	// or put on the page or the bus.
	route proto.Route
	// registration changes each time a hello takes over this address. A handoff started
	// under an earlier connection can finish after the new one has registered.
	registration uint64
	// transcript is where Claude Code keeps the session's conversation, as its hook reported it;
	// it holds the title. title is the conversation's title as last read from its client (see
	// titles.go), "" if it has none. It is shown where doing, the status the agent set, is empty.
	transcript, title string
	// titleWarned says reading the title has been logged as failing, so that is logged once.
	titleWarned bool
	// hooked says Murmur's hook has run for the session: it can be told of a message after any
	// tool call, so a message isn't handed to T3 while it is at work (#202). busyAt is when the
	// hook last saw it at work, a prompt or a tool call, zero once a turn ended (Stop) or before
	// the hook first ran; a subagent's tool call doesn't set it, as a background subagent works on
	// after its parent's turn ended. turnStart is when the hook first saw the current turn. stopSeen says the hook has reported the end of a turn: a session whose
	// clone was joined before #202 has no Stop hook until join runs again, and outside T3 nothing
	// else would ever end its turn. stopContinues says its last Stop could keep the turn going
	// with messages (proto.Request.Continues), which is a way in, inside T3 or out. toldUnread is
	// the unread count the hook last showed it. continuedAt is when a Stop last kept its turn going,
	// zero once another hook of the session showed the turn went on (see continueTurnLocked), and
	// continuations how many times in a row it did, which Claude Code caps (stopBlockCap).
	// endedAt is when its turn last ended (Stop, or T3's database), handedAt when a message last
	// went to its T3 thread as a turn, and unseenAt when a read after endedAt first found a run of
	// the thread going: a turn the hook hasn't seen start yet (see runUnseen, #607). runSeenAt is,
	// for a session in T3 with no hook, when the run its thread has going began, zero when none is
	// (see noteHooklessLocked, #699).
	hooked, stopSeen, stopContinues bool
	busyAt, turnStart, continuedAt  time.Time
	endedAt, handedAt, unseenAt     time.Time
	runSeenAt                       time.Time
	toldUnread, continuations       int
	museTurn                        string // the turn ID from the latest Muse prompt or model call
	// sending is the start of the turn a `t3 thread send` is handing the session, as a prompt shows
	// it (turnStart), while the send runs, and sendingSeen says a prompt that is that turn came
	// meanwhile: finishPush then sets no handedAt (#677).
	sending     string
	sendingSeen bool
	// hookSeen says a hook of the session has reported, a subagent's included; toolCalled is when
	// the session first called one of Murmur's tools (see hookOffLocked, #225). hookNative is the
	// conversation's own ID as a hook of an agent other than Claude Code reported it, for a session
	// whose MCP server hasn't learned it (see agentHookSessionsLocked).
	hookSeen   bool
	toolCalled time.Time
	hookNative string
	// hookThread tracks fallback lookups of route.T3Thread from hookNative (#886). Under mu.
	hookThread hookThreadLookup
	// unlogged says the session was a child when it registered, so neither its start nor its stop
	// goes on the bus (#487).
	unlogged bool
	// noWake is what the last presence written said of whether a message would wake the session
	// (bus.SessionInfo.NoWake), so that a change is published (see wakeChangedLocked).
	noWake string
	// byCommand says a shell command registered the session (proto.Hello.Command, #913), and hold
	// is what keeps it live, nil once let go (commands.go).
	byCommand bool
	hold      *commandHold
}

// shownDoing is the status line other sessions see for s: what the agent set, else its
// conversation's title. Caller holds mu.
func (s *session) shownDoing() string {
	if s.doing != "" {
		return s.doing
	}
	return s.title
}

// syncMode says what a sync does with events this daemon hasn't processed.
type syncMode int

const (
	// modeSkip records every ref's tip without queueing anything: the first sync of a new
	// clone, or after a long gap, when no session is still waiting for what it missed.
	modeSkip syncMode = iota
	// modeCatchUp queues what arrived while the daemon was down, but only for sessions that
	// were running before it went down and reconnected: the first sync after a restart.
	modeCatchUp
	modeNormal
)

// catchUpLimit is the longest outage after which a restarted daemon still queues what it
// missed; past it, the sessions that were waiting have moved on. catchUpWindow is how long after
// starting it holds what it missed for sessions still reconnecting.
const (
	catchUpLimit  = 10 * time.Minute
	catchUpWindow = 30 * time.Second
)

// listedPresence is a presence SHA the remote listed, and this daemon's last good sync before it
// first did.
type listedPresence struct {
	sha   string
	after time.Time
}

// peer is another device as its presence ref shows it.
type peer struct {
	pres bus.Presence
	sha  string // the presence last read, or found unreadable
	// listed is the presence SHA last seen in a listing, read or not. lastChange is when this
	// daemon saw it change, on this machine's clock, so that staleness never compares two
	// machines' clocks.
	listed     string
	lastChange time.Time
	// written is the committer time of the presence read: the writer's clock when git wrote it
	// (groupAddWhyLocked). writtenOf is that presence's SHA: sha moves on past one found unreadable,
	// and written doesn't (colorGoneLocked).
	written   time.Time
	writtenOf string
	// colorFrom is written, but no earlier than this daemon's last good sync before the presence
	// was first listed (colorDate, presenceListed): what colorGoneLocked dates a presence by, so
	// that a writer's clock a week behind doesn't make a live device's colour look a week old.
	colorFrom time.Time
	// sealed says the presence read was sealed: only such a one earns a grant of the team keys
	// (grantsDueLocked). locked says it was encrypted for a team key this device doesn't hold yet, to
	// read again once it does.
	sealed bool
	locked bool
	// read is what the last presence read with its box open said of files, kept through newer ones
	// not read, not opened or refused; nil before one is (peerFilesLocked).
	read *readFiles
}

// readFiles is what a device's presence said of files (#859).
type readFiles struct {
	off, personOff bool // bus.Presence's FilesOff and PersonFilesOff
}

// fetchFail is a ref whose fetch failed: at which listed SHA, and when. It is fetched again on
// its own a minute after at; a zero at means at the next poll. A slow one ran past FetchLimit, and is
// fetched outside the syncs instead, not before at, which tries have pushed back. Once that fetch has
// landed, the next sync reads what it brought.
type fetchFail struct {
	sha    string
	at     time.Time
	slow   bool
	tries  int
	landed bool
	got    string // what the fetch that landed brought
}

// fetchRetry is how long after its failure a ref that failed to fetch is tried again on its own.
const fetchRetry = time.Minute

// staleTempAge is how long a temporary download has gone unwritten before it is taken for one a
// stopped git left behind (see clearStaleTemp).
const staleTempAge = 10 * time.Minute

type inMsg struct {
	Event   bus.Event `json:"event"`
	Arrived time.Time `json:"arrived"`
	Noticed bool      `json:"noticed"`
	// NoticedAt is when the hook's notice told the session of the message. The turn that gives it
	// whole later says so, so the agent doesn't take it for a second message (#355). Zero for one
	// noticed by a daemon from before this.
	NoticedAt time.Time `json:"noticedAt,omitzero"`
	// Pushing says the message is being handed over to its session as a turn, so the hook's notice
	// and inbox leave it alone: it either arrives as the turn, and is gone from the inbox, or the
	// handoff fails and it is theirs again. PushFailed says that handoff failed. Neither is kept
	// over a restart.
	Pushing    bool `json:"-"`
	PushFailed bool `json:"-"`
	// Attempted says the message was handed to T3 or the socket, and it may be in the session's
	// conversation, though the daemon doesn't know (see deliver.go). It is saved before the handoff
	// and taken off only when the attempt provably went nowhere, so a restart in the middle of a
	// handoff, or after one that failed, finds it, and the message is left to the hook's notice
	// instead of being handed over a second time.
	Attempted bool `json:"attempted,omitempty"`
	// Held says the hook told the session of the message while it was at work, where it would
	// otherwise have gone in as a turn (#202). It goes in as one when the turn ends, if it is still
	// unread, however long the turn took: the agent knows it is there, and it mustn't wait for good.
	Held bool `json:"held,omitempty"`
	// Released is when do-not-disturb came off the session, for a message queued through it:
	// how old it is, for whether it may still go in as a turn, counts from then (see pushable).
	Released time.Time `json:"released,omitzero"`
	// FilesDone says the message's files aren't fetched for it again (fetchKeptLocked): it was
	// queued with Receive files letting them in, or a fetch of them has ended. Saved, so that a
	// fetch that failed, or files deleted to stay under FilesHeld, isn't repeated at every start.
	FilesDone bool `json:"filesDone,omitempty"`
}

// state is what survives a restart, in state.json.
type state struct {
	// Initialized is set once the first syncs have read the backlog, recording every log's tip
	// as processed without queueing it: history from before this device joined isn't replayed.
	Initialized bool              `json:"initialized"`
	Processed   map[string]string `json:"processed"` // mesh ref → last SHA processed
	// Junked holds the logs that were junk when this device first looked, with nothing read from
	// them yet, and when that look was: what was sent before it is history, not to be queued.
	Junked map[string]time.Time `json:"junked,omitempty"`
	// TagsFrom holds the logs whose backlog was given up on before it could be fetched, each with
	// the last SHA read from it, or "" for none. Processed has moved past their messages, which are
	// history by then, but tags don't expire, so the tags events from here on are still to be read.
	TagsFrom map[string]string   `json:"tagsFrom,omitempty"`
	Inbox    map[string][]*inMsg `json:"inbox"` // session → unread messages
	// Stopped holds the sessions that stopped, and when. Their inboxes are kept for StoppedInbox,
	// in case the session comes back; they are the only inboxes kept for sessions not running.
	Stopped map[string]time.Time `json:"stopped,omitempty"`
	// Downed is the stopped sessions that were still connected when the daemon stopped (#736),
	// or was killed (#762). What is kept for them doesn't run out while the next daemon is young
	// (stopSpentLocked).
	// their servers may reconnect to the next daemon, which waits a little for them before it
	// hands their threads anything (awaitedLocked). A session leaves it when it registers or its
	// stop runs out, and the next daemon takes it out once it has stopped waiting.
	Downed map[string]bool `json:"downed,omitempty"`
	// Registered is the sessions registered with the running daemon, those in their grace
	// included. A session leaves it as its stop is recorded, so a daemon that stops has none
	// left once every session's stop is written. One that is killed (a crash, a forced shutdown,
	// the power), or whose stop ran out of time, leaves some, and the next daemon records their
	// stop from it (stopKilledLocked, #762).
	Registered map[string]bool `json:"registered,omitempty"`
	// LastSync tells the next daemon how long this one was down.
	LastSync time.Time `json:"lastSync"`
	// Unwritten holds this device's sessions' starts and stops not yet on its log, oldest first
	// (appendSoon, #434).
	Unwritten []bus.Event `json:"unwritten,omitempty"`

	// Person is the name this device's human chose on the page, "" until they do, and PersonSince
	// is when (#242). People is the address of every person's name this daemon has seen in a presence
	// or the registry: the first address seen with it, unless the registry gives the name to another
	// (see notePersonLocked). A message's name never goes in it. It only grows, so a person's earlier
	// name still reaches them.
	Person string `json:"person,omitempty"`
	// Nick is the nickname this device's user gave it (#190), "" if none.
	Nick string `json:"nick,omitempty"`
	// Color is the colour this device's user picked for its faces on the page (#573), 1 to
	// bus.Colors, 0 if none; ColorAt is when they picked it.
	Color   int       `json:"color,omitempty"`
	ColorAt time.Time `json:"colorAt,omitzero"`
	// ColorLostTo is what the device that took this one's picked colour is called, "" if none
	// did since its person last picked.
	ColorLostTo string `json:"colorLostTo,omitempty"`
	// Left is the group chats this device's person has left on the page (#1267), oldest first, at
	// most maxLeft. Writing to one again takes it off.
	Left []string `json:"left,omitempty"`
	// Groups is the group chats this device's person has posted in (#1266), least recently posted
	// first, at most maxPersonGroups. Also saved in person-groups.json for older-daemon round trips.
	Groups      []string          `json:"groups,omitempty"`
	PersonSince time.Time         `json:"personSince,omitzero"`
	People      map[string]string `json:"people,omitempty"`
	// PersonClaims is every person's name in the names registry, to the address that claimed it
	// first (#268). It only grows, as Used does, and a name in it is that person's: a name chosen
	// elsewhere at the same time is refused, and one held from before the registry had people is
	// asked to change.
	PersonClaims map[string]string `json:"personClaims,omitempty"`
	// PersonLogged is the last message in the person's log when this was saved. Anything after it
	// in the log was written by a daemon that stopped before it could save, so their inbox doesn't
	// have it yet.
	PersonLogged string `json:"personLogged,omitempty"`

	// Used is every session name this daemon has ever seen, in the registry's history or in
	// another device's presence, with the session's address where known. It only grows.
	Used map[string]string `json:"usedNames,omitempty"`
	// PeerNames is, by address, the name another device's session was last shown by in that
	// device's presence, its pending one's Was included, and when it was last seen (#602): neither
	// the registry nor Used says which of an address's names is the latest. Kept sessionNameKeep.
	PeerNames map[string]peerName `json:"peerNames,omitempty"`
	// PeerHolders is, by "<device>/<name>", the session ID on that peer device last shown holding
	// name when it differs from the registry's address (Used[name]), and when it was last seen
	// (#875). Kept for sessionNameKeep (and capped by maxPeerHolders) so a receiver restart does
	// not forget that a still-unnamed session gave its name up even after the taker has left
	// presence.
	PeerHolders map[string]peerHolder `json:"peerHolders,omitempty"`
	// NameKeys is the name each of this device's session keys was given, for good.
	NameKeys map[string]string `json:"nameKeys,omitempty"`
	// NamesLeft is, by session key, the name the key had on the device this clone was before it
	// lost its keys, where that name has tags, mutes or an explained list kept, a session here
	// muted it, or the page has a wake or busy choice for it: the name the key gets next takes
	// them (adoptLeftLocked, #827), and a session
	// whose new name is pending goes by the old one's meanwhile (keptByLocked). dropOldNames
	// writes it.
	NamesLeft map[string]string `json:"namesLeft,omitempty"`
	// SettingsMoves is the names, old then new, whose own wake and busy choices on the page are
	// still to be moved from the first to the second in settings.json (moveSettings, #836).
	SettingsMoves [][2]string `json:"settingsMoves,omitempty"`
	// SettingsMoved is the moves made, old name to new. A page that read the settings before a
	// move sends the old name's choice back with its next save, and no choice for the new one
	// (SetSettings).
	SettingsMoved map[string]string `json:"settingsMoved,omitempty"`
	// NameHolders is the session on this device that took each name last, and SessionNames the
	// name each session took last: running or stopped, and never taken back. The registry records
	// the session a name was first given to, which can have a different ID from the one that
	// holds the name now; these two are how a message for the first is found its holder
	// (see forwardLocked).
	NameHolders  map[string]string `json:"nameHolders,omitempty"`
	SessionNames map[string]string `json:"sessionNames,omitempty"`
	// NamesSeen is when each session in SessionNames last took its name, to the hour: one long
	// gone, that nothing else points at, is forgotten sessionNameKeep after it
	// (pruneSessionNamesLocked). T3 makes a new session for a thread each time its MCP server
	// restarts, so without that SessionNames only grew (#747).
	NamesSeen map[string]time.Time `json:"namesSeen,omitempty"`
	// ThreadLeft is, by session ID, the name key of the Codex thread the session gave up to
	// another process that went on with it (yieldThreadLocked, #568). Kept so that the session,
	// registering again after a daemon restart with the thread it still knows, doesn't take the
	// thread's name back.
	ThreadLeft map[string]string `json:"threadLeft,omitempty"`
	// PiFiles is, by Pi session file, the session ID a server on that file registers at, where it
	// isn't the ID the server makes from the file (piIDLocked, #1145). A session that moves to a
	// file keeps its own ID there, and the file it left gets an ID of its own, so that a Pi on that
	// file is never taken for the session that left it. Forgotten sessionNameKeep after its last
	// use (pruneSessionNamesLocked).
	PiFiles map[string]piFile `json:"piFiles,omitempty"`
	// NamedFromCLI is each T3 thread's name key that took its name from the command line's Claude
	// session (shareNameLocked, #643). The registry has such a name at the command-line session's
	// address, which a thread's session doesn't take for its own (threadIDLocked): the command line
	// goes on using that ID. Kept for good, as NameKeys is.
	NamedFromCLI map[string]bool `json:"namedFromCLI,omitempty"`
	// NamedInT3 is each name given first to a Claude Code session in T3 that didn't know its thread
	// yet, whose key was its Claude session's (noteNamedInT3Locked, #643). Such a session has an ID
	// made from its Claude session, as the command line's is, so the registry's address for a name
	// can't say which of the two the name was given to: this does (shareNameLocked, Sol's reviews).
	// It only grows, as Used does.
	NamedInT3 map[string]bool `json:"namedInT3,omitempty"`
	// Later is, by session ID, the name keys the session shares with another MCP server of its
	// client process that had them first (uniqueKeyLocked, #38). Kept as long as ThreadLeft is,
	// so that whichever of the two comes back first, each comes back to its own name.
	Later map[string][]string `json:"later,omitempty"`
	// NamesTip is the registry's tip as last examined, readable or not: the lease for the next
	// push. NamesGood is the last tip that was a commit and was read in full. NamesRepair says the
	// registry lost names, and the next commit must be a new root holding every one.
	NamesTip    string `json:"namesTip,omitempty"`
	NamesGood   string `json:"namesGood,omitempty"`
	NamesRepair bool   `json:"namesRepair,omitempty"`
	// NamesRecheck says a presence showed a name never seen here, and the registry is to be read
	// again from its start, to see whether it lost that name (see notePresenceNameLocked).
	NamesRecheck bool `json:"namesRecheck,omitempty"`
	// NamePool is the names the registry has set aside for this device that no session has taken
	// yet, oldest first. NameBinds is each name a session took from the pool whose assignment to it
	// isn't in the registry yet, with the session's ID. Reserved is each name the registry has set
	// aside for a device, this one or another, that no session is known to have, with the device.
	NamePool  []string          `json:"namePool,omitempty"`
	NameBinds map[string]string `json:"nameBinds,omitempty"`
	Reserved  map[string]string `json:"reservedNames,omitempty"`

	// Commits is the commits credited to each session on this device (see credit), oldest first, by
	// the session's ID. They are kept as long as the session's inbox is, and never leave the device.
	Commits map[string][]commitRec `json:"commits,omitempty"`

	// T3Routes is the T3 thread each session on this device is, with T3's command line, for the
	// sessions that are in T3: a thread outlives its MCP server, which T3 stops when the thread has
	// been idle for 30 minutes, and a message is still handed to the thread, which wakes it.
	// Local only, like NameKeys. It is kept as long as the session's inbox is.
	T3Routes map[string]t3Route `json:"t3Routes,omitempty"`

	// Tags is what is kept about the tags of this device's sessions, by the session's name ("id:"
	// and its ID while the name is pending): the tags each set for itself and a human's marks
	// (#198). Derived tags aren't kept.
	Tags map[string]*tags.State `json:"tags,omitempty"`
	// Mutes is, for each of this device's sessions, by its name as Tags is, the sessions it has
	// muted (#27): their names, and when.
	Mutes map[string]map[string]time.Time `json:"mutes,omitempty"`

	// Pins is each device's keys as this device first pinned them (keys.go), this device's own
	// included, by device ID. A pin is never undone.
	Pins map[string]*keyPin `json:"pins,omitempty"`
	// Signs is, for each device, the first event on its log sealed with its pinned key that this
	// device took, or the tip it passed over to while the device's presence said it seals: after it, an
	// unsealed event there is refused whatever the policy says (signed.go).
	Signs map[string]string `json:"signs,omitempty"`
	// SignsLook is, for each device whose log this device looks along for its sealed events, how far
	// the look has got, so a restart goes on from there (signed.go).
	SignsLook map[string]*signsLook `json:"signsLook,omitempty"`
	// PresenceAt is the time this device's last presence was signed with, which the next one's must
	// pass (see nextPresenceAtLocked).
	PresenceAt time.Time `json:"presenceAt,omitzero"`
	// The team ref as read (team.go): its tip, its epochs in order, and the team keys each device
	// has been given, by device ID. GrantMark is, for each device a grant was read for, the time its
	// newest presence was signed with when this daemon read the grant (grantsDueLocked).
	TeamTip   string     `json:"teamTip,omitempty"`
	TeamOwner *meshOwner `json:"teamOwner,omitempty"`
	// The old teamOwnerChecked flag predates transfer and legacy ownership.
	TeamOwnerChecked  bool                 `json:"teamHistoryVerified,omitempty"`
	TeamReplayThrough string               `json:"teamReplayThrough,omitempty"` // target to finish verifying before writing
	Epochs            []teamEpoch          `json:"epochs,omitempty"`
	TeamGranted       map[string][]string  `json:"teamGranted,omitempty"`
	GrantMark         map[string]time.Time `json:"grantMark,omitempty"`
	// TeamPolicyV is the RepoPolicy schema TeamOwner was cached with. Older writers drop this
	// marker when they save, so the next startup verifies the cached policy against team history.
	TeamPolicyV int `json:"teamPolicyCacheV,omitempty"`
	// SubagentPolicyCached records that TeamOwner.Policy was cached by a daemon that knows
	// SubagentsOff (#1499). v0.5.7 keeps teamPolicyCacheV >= 2 intact when saving state.json while
	// dropping unknown policy fields; it drops this unknown top-level field too, so re-upgrading
	// forces a team history replay and restores SubagentsOff.
	SubagentPolicyCached bool `json:"subagentPolicyCached,omitempty"`
	// SigningPolicyCached is dropped by pre-34 daemons, which can lose the last explicit
	// signing policy and cutoff when a later policy omits them.
	SigningPolicyCached bool `json:"signingPolicyCached,omitempty"`
	// Explained is, for each of this device's sessions, by its name as Tags is, the people whose
	// first message to it said in full that they see only what the session sends (#345); their
	// later messages end with the line an agent's do (see explained.go).
	// So are the groups whose messages have told it, in full, that it is in them (#184).
	Explained map[string][]string `json:"explained,omitempty"`

	// Marks is what this device's sessions have done with messages from other devices that asked
	// for receipts, not yet on the bus (#26, receipts.go). Sent is this device's messages that asked
	// for them, by ID, with how far each got with each recipient: its person's, and those whose
	// sender asked to be told (#276).
	Marks []queuedMark           `json:"marks,omitempty"`
	Sent  map[string]*sentRecord `json:"sent,omitempty"`
	// MuteDrops is, by this device's session ID, the messages from other devices dropped on arrival
	// as the session had muted their sender, newest last, listed in its presence; Outgoing is this
	// device's sessions' recent messages, by ID, so a sender is told when another device lists one
	// of them so (#466, mutedrop.go).
	MuteDrops map[string][]muteDrop `json:"muteDrops,omitempty"`
	Outgoing  map[string]*outgoing  `json:"outgoing,omitempty"`

	// FileRefs is the files refs this device pushed, by name (bus.FilesRef), and when (#570,
	// files.go): each is deleted from the remote FileKeep after. FilesWait is the messages for
	// sessions here that wait for their files to be fetched before they are queued, by ID.
	FileRefs  map[string]time.Time `json:"fileRefs,omitempty"`
	FilesWait map[string]*fileWait `json:"filesWait,omitempty"`
	// OthersFiles is the files refs other devices pushed, by name, as read of in their logs: deleted
	// from the remote once their device is gone and they are well past FileKeep (#708).
	OthersFiles map[string]othersFile `json:"othersFiles,omitempty"`
	// Uploads is what this device pushed to files refs in the last day, for FilesPerDay (#739).
	Uploads []fileUpload `json:"uploads,omitempty"`
	// AwaitingRead is, by session ID, the messages handed to it as a turn that asked for receipts,
	// until a prompt shows the turn started (#611, turnread.go).
	AwaitingRead map[string][]awaitingRead `json:"awaitingRead,omitempty"`
}

// t3Route is where a message for a session in T3 goes: T3's command line, its data directory if
// the session had one set, and the thread. Command says the session has only the shell commands
// (#913), so its turns say to answer with `mur send`.
type t3Route struct {
	CLI     string `json:"cli"`
	Home    string `json:"home,omitempty"`
	Thread  string `json:"thread"`
	Command bool   `json:"command,omitempty"`
}

// Run runs a daemon until ctx is done, it is told to stop, or it has been idle too long.
func Run(ctx context.Context, opt Options) error {
	opt.defaults()
	inherited := opt.PageListener
	opt.PageListener = nil
	defer func() {
		if inherited != nil {
			inherited.Close()
		}
	}()
	dir := filepath.Join(opt.GitDir, brand.StateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// On every start, before daemon.json is written: a directory an older version made is
	// tightened too. A clone whose state another user made can't be, and runs as before.
	if err := proc.Protect(dir); err != nil {
		opt.Log.Printf("keeping other users out of %s: %v", dir, err)
	}
	lock, err := proc.Lock(filepath.Join(dir, "daemon.lock"))
	if errors.Is(err, proc.ErrLocked) {
		return ErrRunning
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	// A daemon.json here now is a dead daemon's, as a live one would hold the lock. It goes at once,
	// not when this one's is written: until then a client would ping its address, find the lock
	// held, and take whatever answers there for this daemon.
	infoPath := filepath.Join(dir, "daemon.json")
	os.Remove(infoPath)

	d, err := open(ctx, opt, dir)
	if err != nil {
		return err
	}
	if !d.consented() {
		return ErrNoConsent
	}
	// From here the daemon's reads of commits share a git (#623). Deferred first, so it is closed
	// last: the goodbye and whatever else runs on the way out can still read.
	d.repo.KeepReader()
	d.repo.KeepConnection(d.log.Printf)
	defer d.repo.Close()
	clearStaleTemp(d.opt.GitDir, d.log) // a daemon stopped mid-fetch leaves no one else to do it
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	// A daemon that restarted onto an update handed this one the page's socket, and left the page's
	// address and token beside it. The handoff is taken whether or not it is used: one left lying
	// about would be no good to a later daemon, which has no socket to go with it.
	h, handed := takePageHandoff(dir)
	// A page that can't be served costs the page, not the daemon: sessions don't need it.
	pageLn, keep, err := d.listenPage(inherited, h, handed)
	inherited = nil
	if err != nil {
		d.log.Printf("the page for humans isn't served: %v", err)
	}
	if pageLn != nil {
		defer pageLn.Close()
	}
	defer func() {
		if keep != nil {
			keep.Close()
		}
	}()
	info := proto.Info{Addr: ln.Addr().String(), Token: d.token, PID: os.Getpid(), Device: d.device}
	if pageLn != nil {
		info.Web, info.PageToken = pageLn.Addr().String(), d.pageTok
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.bgCtx = ctx
	d.firstSync = make(chan struct{})
	// Before the page is served: its calls read these (awaitHistory).
	d.historyRead, d.historyWant = make(chan struct{}), make(chan struct{})
	// On the record of this machine's clones before the daemon answers, not after: whoever finds it
	// answering, `mur join` that started it or another clone's page, then finds the record as this
	// daemon leaves it, and not the join's version being replaced (#479).
	if d.opt.Clones != "" {
		if err := clones.Add(d.opt.Clones, clones.Clone{GitDir: d.opt.GitDir, Name: d.repoName, Slug: d.repoSlug}); err != nil {
			d.log.Printf("this clone isn't on the record of this machine's clones, so other clones' pages can't switch to it: %v", err)
		}
		// The settings for all repos are taken before the page is served: one taken only once the
		// first sync ends (allReposLoop) would overwrite a choice made on this repo's own tab before.
		if err := d.takeAllRepos(); err != nil {
			d.log.Printf("taking the settings for all repos: %v", err)
		}
	}
	if pageLn != nil {
		d.servePage(ctx, pageLn) // first, so a page key asked for at once finds the page
	}
	go d.serve(ctx, ln)
	// The daemon answers, and daemon.json says where, before its first sync rather than after it
	// (#372). That sync takes seconds, and on a slow link or a loaded machine it ran past the 15 s a
	// client that starts a daemon waits for it to answer: `mur ui` then said the daemon didn't come
	// up when it had. What wants the sync waits for it instead (see awaitFirstSync).
	if err := writeJSON(infoPath, info); err != nil {
		return err
	}
	defer os.Remove(infoPath)
	d.log.Printf("device %s, remote %q, listening on %s", d.device, d.repo.Remote, info.Addr)
	if info.Web != "" {
		d.log.Printf("page for humans on %s", info.Web)
	}
	if opt.Consent != nil {
		go d.consentLoop(ctx)
	}
	// The page's earlier messages are read back from the logs already here (history.go), apart
	// from the first sync: a page opened on a daemon that has just started, or has no network, has
	// them, and no session waits for them. The read begins when a page or a lookup first asks.
	d.bg.Add(1)
	go func() {
		defer d.bg.Done()
		d.historyLoop(ctx)
	}()
	d.kickHistory()
	d.bg.Add(1)
	go func() {
		defer d.bg.Done()
		d.tidyLoop(ctx)
	}()
	d.bg.Add(1)
	go func() {
		defer d.bg.Done()
		d.signsLoop(ctx) // looks along logs for their sealed events, outside the syncs (signed.go)
	}()

	// Sync once before sessions register (they wait for it), so whatever this sync finds was sent
	// before any of them registered: it is the backlog, and nothing a new session should get. A stop
	// asked for meanwhile cuts it short.
	d.repairRefs() // a ref a crash left unreadable would fail this sync (#644)
	sctx, scancel := context.WithTimeout(ctx, d.opt.FirstSyncLimit)
	go func() {
		select {
		case <-d.quit:
		case <-sctx.Done():
		}
		scancel()
	}()
	if err := d.pollOnce(sctx); err != nil && !d.stopping() {
		d.log.Printf("first sync failed; retrying in the background: %v", err)
	}
	scancel()
	// The sync can take seconds, long enough for a leave to have come and gone. The consent loop
	// would stop the daemon soon, but nothing should start for a user who has left. Decided before
	// what waits for the sync goes on: since the daemon answers before it (#372), a client can have
	// found it and the user left meanwhile, and a request that waited for the sync must find the
	// daemon as this leaves it, stopping or not, not see it stop a moment later.
	noConsent := !d.stopping() && !d.consented()
	if noConsent {
		d.stop()
	}
	close(d.firstSync)
	d.mu.Lock()
	d.lastActive = time.Now() // the first sync may have taken a while; the idle time starts here
	d.mu.Unlock()

	if !d.stopping() {
		// Tracked, as the syncs it runs start background work of their own (clearOwnJunk).
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.pollLoop(ctx)
		}()
		// The presence loop is drained like other background work: a push still in flight when
		// the goodbye deletes presence could otherwise land after it and bring the device back.
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.presenceLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.nameLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.pushLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.fileLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.teamLoop(ctx)
		}()
		if d.repoAddr != "" {
			d.bg.Add(1)
			go func() {
				defer d.bg.Done()
				d.autoRotate(ctx)
			}()
		}
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.receiptLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.tellLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.titleLoop(ctx)
		}()
		d.bg.Add(1)
		go func() {
			defer d.bg.Done()
			d.threadLoop(ctx)
		}()
		if opt.Clones != "" {
			d.bg.Add(1)
			go func() {
				defer d.bg.Done()
				d.allReposLoop(ctx)
			}()
		}
		if opt.Idle > 0 {
			go d.idleLoop(ctx)
		}
		if opt.Report != nil {
			go opt.Report(ctx)
		}
		if opt.Update != nil {
			d.bg.Add(1)
			go func() { defer d.bg.Done(); opt.Update(ctx, func() { d.restartWhenIdle(ctx) }) }()
		}
	}
	select {
	case <-ctx.Done():
	case <-d.quit:
	}
	// daemon.json goes before the port does. A client trusts the address in it while the lock is
	// held, and the lock is held until the drain and the goodbye are done, which can take seconds:
	// with the port given up first, another user's process could take it and be trusted. Sessions
	// reconnect in that time, as their connections drop now, and find no daemon.
	os.Remove(infoPath)
	cancel()
	ln.Close() // no new connections, so nothing joins bg while it drains
	drained := make(chan struct{})
	go func() { d.bg.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(proto.DrainTimeout):
		d.log.Printf("background work still running at exit")
	}
	d.goodbye()
	d.mu.Lock()
	updated := d.updating
	d.mu.Unlock()
	if updated {
		// The page's server has stopped, but keep still holds its socket, which the next daemon
		// inherits: a tab's requests wait in the socket's queue until that daemon answers them.
		if keep != nil {
			if err := writeJSON(filepath.Join(dir, pageHandoffFile), pageHandoff{Web: info.Web, Token: info.PageToken}); err != nil {
				d.log.Printf("the page won't carry over the restart: %v", err)
				return ErrUpdated
			}
			page := keep
			keep = nil
			return &Updated{Page: page}
		}
		return ErrUpdated
	}
	if noConsent {
		return ErrNoConsent
	}
	return nil
}

// pageHandoffFile is where a daemon restarting onto an update leaves the page's address and token
// for the daemon that replaces it, so a tab open on the page reconnects to the new one (#240). The
// new daemon takes them only with the page's socket, inherited (#255).
const pageHandoffFile = "page.json"

// pageHandoffAge is how old a handoff may be and still be taken up: a restart takes seconds.
const pageHandoffAge = 2 * time.Minute

type pageHandoff struct {
	Web   string `json:"web"`
	Token string `json:"token"`
}

// takePageHandoff reads and removes the handoff a restarting daemon left, if it is recent.
func takePageHandoff(dir string) (pageHandoff, bool) {
	path := filepath.Join(dir, pageHandoffFile)
	st, err := os.Stat(path)
	if err != nil {
		return pageHandoff{}, false
	}
	b, err := os.ReadFile(path)
	os.Remove(path)
	var h pageHandoff
	if err != nil || time.Since(st.ModTime()) > pageHandoffAge || json.Unmarshal(b, &h) != nil || h.Web == "" || h.Token == "" {
		return pageHandoff{}, false
	}
	return h, true
}

func open(ctx context.Context, opt Options, dir string) (*Daemon, error) {
	now := time.Now()
	d := &Daemon{
		opt: opt, dir: dir, maxRecord: bus.MaxRecord, maxSnapshot: bus.MaxSnapshot, log: opt.Log, token: bus.RandHex(32), pageTok: bus.RandHex(32), started: now, lastActive: now,
		sessions: map[string]*session{}, peers: map[string]*peer{}, known: map[string]string{},
		caughtUp: map[string]bool{}, unfetched: map[string]fetchFail{}, junkTried: map[string]time.Time{},
		kick: make(chan struct{}, 1), pollWake: make(chan struct{}, 1), nameKick: make(chan struct{}, 1), nameSrc: opt.NameSource,
		pushKick: make(chan struct{}, 1), threadKick: make(chan struct{}, 1), fileKick: make(chan struct{}, 1), fileOne: make(chan struct{}, 1), fileMiss: map[string]fileMiss{}, markKick: make(chan struct{}, 1), pushSem: make(chan struct{}, maxPushes), pushOne: make(chan struct{}, 1),
		actIDs: map[string]bool{}, actSeen: map[string]sessSeen{}, historyKick: make(chan struct{}, 1),
		pushing: map[string]bool{}, pushWarned: map[string]bool{}, introduced: map[string]map[string]bool{}, pushedAt: map[string]time.Time{},
		threads: map[threadKey]t3db.State{}, threadRead: map[threadKey]time.Time{}, threadWarned: map[threadKey]bool{},
		handedTo: map[threadKey][]handed{}, handing: map[handing]bool{}, quit: make(chan struct{}), msgIDs: map[string]bool{}, msgKeys: map[string]bool{}, idOwner: map[string]string{}, brackets: map[string]*bracket{},
		refused: map[string]time.Time{}, refusedSHA: map[string]string{},
		waitWarned: map[string]bool{}, keyWaits: map[string]keyWait{}, unknownAt: map[string]unknownKey{}, signNoticed: map[string]time.Time{}, signsKick: make(chan struct{}, 1), teamChanged: make(chan struct{}), teamKick: make(chan struct{}, 1), rotateKick: make(chan struct{}, 1),
	}
	// A damaged state.json is kept before the identity can rewrite it (#1380).
	kept, why, err := keepDamagedState(filepath.Join(dir, "state.json"), time.Now())
	if err != nil {
		return nil, err
	}
	if kept != "" {
		// Said here, as the identity may mend the file (dropOldNames takes out the field that was
		// wrong), and loadState then reads it whole and says nothing.
		d.log.Printf("state.json doesn't decode (%v); the file as it was is kept as %s", why, kept)
	}
	d.keptState = kept
	device, signKey, boxKey, err := loadIdentity(dir, opt.Log, sealedLocally(ctx, gitx.Git{Dir: opt.GitDir}))
	if err != nil {
		return nil, err
	}
	d.device, d.signKey, d.boxKey = device, signKey, boxKey
	if d.teamKeys, err = loadTeamKeys(dir); err != nil {
		return nil, err
	}
	d.host, _ = os.Hostname()
	d.repo = &bus.Repo{Git: gitx.Git{Dir: opt.GitDir}, Name: device, Email: device + "@" + brand.Name + ".invalid"}
	if d.repo.Remote, err = bus.RemoteFor(ctx, d.repo.Git); err != nil {
		return nil, err
	}
	d.owner = d.repo.Config(ctx, "user.name")
	remoteURL := d.repo.Config(ctx, "remote."+d.repo.Remote+".url")
	d.repoName, d.repoSlug = clones.NameOf(remoteURL), clones.SlugOf(remoteURL)
	d.repoAddr = publicrepo.Address(remoteURL)
	if err := d.loadState(); err != nil {
		return nil, err
	}
	d.hasPerson.Store(d.st.Person != "")
	d.pinSelfLocked() // nothing else runs yet
	d.rereadTeamIfKeysLostLocked()
	d.repoFiles = &fileSwitch{}
	d.refreshRepoFilesLocked()
	d.refreshRepoSubagentsLocked()
	d.loadSettings()
	// With the switches read: refreshRepoFilesLocked, before them, refused every message. A daemon
	// from before #1316 left one that came while Receive files was off without its files for good.
	d.fetchKeptLocked()
	d.settingsMove.Store(len(d.st.SettingsMoves) > 0) // a move the last daemon didn't get to
	d.loadPersonLog()
	d.loadGroupLog()
	d.savePersonGroupsLocked()
	wall := now.Round(0)
	if !d.st.Initialized || wall.Sub(d.st.LastSync) > catchUpLimit {
		d.mode = modeSkip
	} else {
		d.mode = modeCatchUp
	}
	clearStaleLocks(opt.GitDir, d.log)
	if err := d.restore(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

// restore rebuilds what the daemon knows from the local copies of bus refs, so it can answer
// before its first sync completes, or while the network is down.
func (d *Daemon) restore(ctx context.Context) error {
	local, err := d.repo.LocalRefs(ctx)
	if err != nil {
		return err
	}
	d.advMu.Lock()
	defer d.advMu.Unlock()
	for ref, sha := range local {
		d.known[ref] = sha
	}
	d.ownTip = local[d.meshRef()]
	if d.ownTip != "" {
		// Junk pushed over this device's log: build on the last commit read from it instead. On a
		// failure to tell, the same: a tip that is behind gets its push refused, and the next
		// try builds on the remote's.
		if ok, _ := d.repo.IsCommit(ctx, d.ownTip); !ok {
			d.ownTip = d.st.Processed[d.meshRef()]
			if ok, _ := d.repo.IsCommit(ctx, d.ownTip); d.ownTip != "" && !ok {
				d.ownTip = ""
			}
		}
	}
	for ref, sha := range local {
		if strings.HasPrefix(ref, brand.PresencePrefix) {
			d.updatePeer(ctx, ref, sha)
		}
	}
	return nil
}

func (d *Daemon) meshRef() string     { return brand.MeshPrefix + d.device }
func (d *Daemon) presenceRef() string { return brand.PresencePrefix + d.device }

// stop asks Run to return.
func (d *Daemon) stop() { d.quitOnce.Do(func() { close(d.quit) }) }

// stopping reports whether the daemon has been told to stop.
func (d *Daemon) stopping() bool {
	select {
	case <-d.quit:
		return true
	default:
		return false
	}
}

// awaitFirstSync waits until Run's first sync is over, done or not, for a request that wants what it
// reads: a registration, as what that sync reads is the backlog, which a session shouldn't be given
// (Run); who, send and lookup, which on a new clone would know no other device until then; and the
// page's send and name claim, which resolve names, push, and may sync on their own. It
// waits FirstSyncLimit at most, as the sync does, and less if ctx ends first. The daemon answers
// before that sync (#372), so a starter needn't wait for it.
func (d *Daemon) awaitFirstSync(ctx context.Context) {
	if d.firstSync == nil {
		return
	}
	select {
	case <-d.firstSync:
		return
	default:
	}
	t := time.NewTimer(d.opt.FirstSyncLimit)
	defer t.Stop()
	select {
	case <-d.firstSync:
	case <-ctx.Done():
	case <-t.C:
	}
}

// goodbye deletes this device's presence, so other devices drop it at their next sync instead of
// finding it stale six minutes later.
func (d *Daemon) goodbye() {
	ctx, cancel := context.WithTimeout(context.Background(), proto.GoodbyeTimeout)
	defer cancel()
	// In turn with the device's other pushes, as push does, but not through it: the goodbye takes
	// the device off the remote, which a leave wants too. A push still holding the turn, from work
	// that didn't drain in time, gets half the goodbye's time to finish; then it goes anyway.
	wait, stopWait := context.WithTimeout(ctx, proto.GoodbyeTimeout/2)
	if d.takePush(wait) {
		defer d.donePush()
	}
	stopWait()
	if err := d.repo.Push(ctx, "", d.presenceRef(), bus.FastForward, ""); err != nil {
		d.log.Printf("removing presence: %v", err)
	}
	d.log.Printf("stopped")
}

// clearStaleLocks removes .lock files under the bus refs. A git killed mid-write leaves one,
// and every later fetch of that ref fails until it is gone. The daemon holds the clone's lock
// and is the only writer of these refs, so one older than a few seconds is stale.
func clearStaleLocks(gitDir string, l *log.Logger) (removed bool) {
	root := filepath.Join(gitDir, filepath.FromSlash(brand.RefRoot))
	filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, ".lock") {
			return nil
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 30*time.Second {
			if os.Remove(path) == nil {
				l.Printf("removed stale lock %s", path)
				removed = true
			}
		}
		return nil
	})
	return removed
}

// clearBrokenRefs removes loose bus refs whose file holds no object ID (#644). A machine or
// process killed while git wrote one can leave it full of null bytes (seen 2026-11-03, after a T3
// restart). Git then fails every fetch in the clone with "bad object refs/murmur/…", the user's own
// `git fetch` too, and the daemon receives nothing. Bus refs are copies of the remote's, which the
// next sync writes again, so nothing is lost. The file is removed directly, as git may refuse to
// delete a ref it can't read. A complete ref file is an object ID, or "ref: " for a symbolic one;
// git writes it under a .lock and renames it into place, so a half-written one isn't seen here.
func clearBrokenRefs(gitDir string, l *log.Logger) (removed []string) {
	root := filepath.Join(gitDir, filepath.FromSlash(brand.RefRoot))
	filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || strings.HasSuffix(path, ".lock") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil || refFileOK(b) {
			return nil
		}
		if os.Remove(path) == nil {
			l.Printf("removed %s, which held no object ID (%d bytes); the next sync writes it again", path, len(b))
			if rel, err := filepath.Rel(gitDir, path); err == nil {
				removed = append(removed, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return removed
}

// repairRefs removes the bus refs clearBrokenRefs finds, and forgets what was fetched into them,
// so the next sync fetches each again even if the remote's hasn't moved. It says whether it
// removed any. The clone's copy of this device's own presence is written again by the next
// presence, as after a fetch: with the remote's presence gone, while the device is invisible,
// no fetch would bring it back, and loadIdentity needs it (#1165). Takes mu.
func (d *Daemon) repairRefs() bool {
	removed := clearBrokenRefs(d.opt.GitDir, d.log)
	if len(removed) == 0 {
		return false
	}
	d.mu.Lock()
	for _, ref := range removed {
		delete(d.known, ref)
		d.presenceFetchedLocked(ref)
	}
	d.mu.Unlock()
	return true
}

// refFileOK says b is what git writes for a loose ref: an object ID (SHA-1 or SHA-256, in hex) or a
// symbolic ref, with its newline.
func refFileOK(b []byte) bool {
	s := strings.TrimRight(string(b), "\r\n")
	if strings.HasPrefix(s, "ref: ") {
		return len(s) > len("ref: ")
	}
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// consentLoop stops the daemon once the user's consent is gone.
func (d *Daemon) consentLoop(ctx context.Context) {
	t := time.NewTicker(d.opt.ConsentPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !d.consented() {
			d.log.Printf("this clone is no longer joined; exiting")
			d.stop()
			return
		}
	}
}

func (d *Daemon) idleLoop(ctx context.Context) {
	t := time.NewTicker(min(30*time.Second, d.opt.Idle/4+time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		wake := d.wakeSnapshot() // before mu: setMu is taken alone
		d.mu.Lock()
		// An open page keeps the daemon up as a session does: the idle time counts from the last
		// session going, or from the page no longer counting as open.
		quiet := d.lastActive
		for _, last := range []time.Time{d.lastPage, d.lastApp} {
			if gone := last.Add(d.opt.PageOpen); gone.After(quiet) {
				quiet = gone
			}
		}
		idle := len(d.sessions) == 0 && !d.holdsRouteLocked(wake) && time.Since(quiet) > d.opt.Idle
		d.mu.Unlock()
		if idle {
			d.log.Printf("no sessions, no page open and no T3 thread to wake for %s; exiting", d.opt.Idle)
			d.stop()
			return
		}
	}
}

// holdsRouteLocked says the daemon has a T3 thread it could still wake with a message: the session
// of a thread stopped within StoppedInbox, whose route is kept (T3Routes) so that a message for it
// still reaches the thread though its MCP server is gone. T3 stops an idle thread's MCP server
// after about 30 minutes, and the thread is the one most worth waking (#87). The daemon stays up
// for it, as no other daemon reads the bus for this clone, and it ends when the route's inbox is
// no longer kept. A thread the page's wake setting says not to wake now has nothing to stay up for:
// one set to never, one idle longer than its setting allows (it can only be busy again if someone
// types in it, which starts its MCP server, and with it a daemon), and one that is settled. One on
// do not disturb still counts: the tag may come off from another device's page, and only this
// daemon reads that and hands over what stayed queued.
// Caller holds mu.
func (d *Daemon) holdsRouteLocked(wake pageSettings) bool {
	for id := range d.st.T3Routes {
		if d.sessions[id] == nil && d.receivesLocked(id) && d.mayWakeLocked(id, wake) {
			return true
		}
	}
	return false
}

// loadDevice reads this clone's device ID, creating it on first run: "device-" and eight random hex
// digits, so two clones on one machine are two devices. The ID names the device's ref and authors
// its commits, so anyone who can read the repo sees it, and on a public repo a hostname in it would
// often show its owner's full name (#330). Teammates tell devices apart by what the encrypted
// presence says (owner, host, nickname), not by the ID. A clone made before keeps its ID, which
// began with its hostname.
func loadDevice(dir string) (string, error) {
	path := filepath.Join(dir, "device")
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); bus.ValidDevice(id) {
			return id, nil
		}
	}
	id := "device-" + bus.RandHex(8)
	return id, os.WriteFile(path, []byte(id+"\n"), 0o600)
}

func validName(s string) bool { return bus.ValidName(s) }

func (d *Daemon) statePath() string {
	if d.dir == "" {
		panic("daemon: statePath called with empty dir")
	}
	return filepath.Join(d.dir, "state.json")
}

func (d *Daemon) loadState() error {
	d.st = state{Processed: map[string]string{}, Inbox: map[string][]*inMsg{}, Junked: map[string]time.Time{},
		TagsFrom: map[string]string{}, Stopped: map[string]time.Time{}, Used: map[string]string{}, NameKeys: map[string]string{},
		NameHolders: map[string]string{}, SessionNames: map[string]string{}, Commits: map[string][]commitRec{},
		T3Routes: map[string]t3Route{}, NameBinds: map[string]string{}, Reserved: map[string]string{},
		Tags: map[string]*tags.State{}, People: map[string]string{}, PersonClaims: map[string]string{},
		Pins: map[string]*keyPin{}, TeamGranted: map[string][]string{}, GrantMark: map[string]time.Time{},
		FileRefs: map[string]time.Time{}, FilesWait: map[string]*fileWait{}, OthersFiles: map[string]othersFile{}}
	// When the last daemon last wrote its state, read before anything here writes it.
	var written time.Time
	if info, err := os.Stat(d.statePath()); err == nil {
		written = info.ModTime()
	}
	b, err := os.ReadFile(d.statePath())
	if errors.Is(err, os.ErrNotExist) {
		d.st.TeamPolicyV = teamPolicyVersion
		d.st.SubagentPolicyCached = true
		d.st.SigningPolicyCached = true
		d.loadPersonGroups(written)
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &d.st); err != nil {
		if len(b) == 0 {
			d.log.Printf("state.json is empty, starting fresh: %v", err)
		} else {
			// Kept before anything here saves over it, so a person can look at what was in it: by
			// the start, before the identity could rewrite it (keepDamagedState), else here.
			if kept := d.keptState; kept != "" {
				d.log.Printf("state.json unreadable, starting fresh; its copy is the one kept above, %s: %v", kept, err)
			} else if kept, kerr := keepBadState(d.statePath(), b, time.Now()); kerr != nil {
				return badStateError(d.statePath(), err, kerr)
			} else {
				d.log.Printf("state.json unreadable, starting fresh; the damaged file is kept as %s: %v", kept, err)
			}
		}
		d.st = state{}
	}
	if d.st.TeamPolicyV < teamPolicyVersion || !d.st.SubagentPolicyCached || !d.st.SigningPolicyCached {
		// Older daemons can drop fields or lose the last explicit setting even when they keep
		// teamPolicyCacheV intact. Restore the policy from signed history before writing.
		if d.st.TeamOwner != nil {
			d.st.TeamOwnerChecked = false
		}
		d.st.TeamPolicyV = teamPolicyVersion
		d.st.SubagentPolicyCached = true
		d.st.SigningPolicyCached = true
	}
	if d.st.TeamTip != "" && !d.st.TeamOwnerChecked && d.st.TeamReplayThrough == "" {
		// The read from the root goes to the cached tip at least. With it named as the target, a
		// sync reads it even while the remote has no team ref: without one, nothing did, and writes
		// waited on "still verifying the team history" for good (Sol's re-review of #1289).
		d.st.TeamReplayThrough = d.st.TeamTip
	}
	d.loadPersonGroups(written)
	defer d.stopKilledLocked(written) // once the maps below are there
	if d.st.Processed == nil {
		d.st.Processed = map[string]string{}
	}
	if d.st.Junked == nil {
		d.st.Junked = map[string]time.Time{}
	}
	if d.st.TagsFrom == nil {
		d.st.TagsFrom = map[string]string{}
	}
	if d.st.Inbox == nil {
		d.st.Inbox = map[string][]*inMsg{}
	}
	if d.st.Stopped == nil {
		d.st.Stopped = map[string]time.Time{}
	}
	if d.st.FileRefs == nil {
		d.st.FileRefs = map[string]time.Time{}
	}
	if d.st.FilesWait == nil {
		d.st.FilesWait = map[string]*fileWait{}
	}
	if d.st.OthersFiles == nil {
		d.st.OthersFiles = map[string]othersFile{}
	}
	if d.st.Used == nil {
		d.st.Used = map[string]string{}
	}
	if d.st.NameKeys == nil {
		d.st.NameKeys = map[string]string{}
	}
	if d.st.NameHolders == nil {
		d.st.NameHolders = map[string]string{}
	}
	if d.st.SessionNames == nil {
		d.st.SessionNames = map[string]string{}
	}
	if d.st.Commits == nil {
		d.st.Commits = map[string][]commitRec{}
	}
	if d.st.T3Routes == nil {
		d.st.T3Routes = map[string]t3Route{}
	}
	if d.st.NameBinds == nil {
		d.st.NameBinds = map[string]string{}
	}
	if d.st.Reserved == nil {
		d.st.Reserved = map[string]string{}
	}
	if d.st.Tags == nil {
		d.st.Tags = map[string]*tags.State{}
	}
	if d.st.Mutes == nil {
		d.st.Mutes = map[string]map[string]time.Time{}
	}
	if d.st.PersonClaims == nil {
		d.st.PersonClaims = map[string]string{}
	}
	if d.st.People == nil {
		d.st.People = map[string]string{}
	}
	if d.st.Pins == nil {
		d.st.Pins = map[string]*keyPin{}
	}
	if d.st.TeamGranted == nil {
		d.st.TeamGranted = map[string][]string{}
	}
	if d.st.GrantMark == nil {
		d.st.GrantMark = map[string]time.Time{}
	}
	return nil
}

// saveLocked writes state.json, unless a page of a log is being applied (see applyPageLocked), which
// saves once at its end. Caller holds mu.
func (d *Daemon) saveLocked() {
	if d.savesHeld {
		return
	}
	d.savePersonGroupsLocked()
	if err := writeJSON(d.statePath(), d.st); err != nil {
		d.log.Printf("saving state: %v", err)
	}
}

// writeJSON writes a file atomically, so a crash never leaves half of one. The JSON is what
// json.MarshalIndent makes, but goes to the file as it is made: state.json is rewritten at nearly
// every event and can be megabytes, and building it in memory first, at several times its size, was
// nine tenths of everything the daemon allocated (#1580).
func writeJSON(path string, v any) error {
	return atomicfile.WriteFunc(path, func(w io.Writer) error {
		return encodeJSON(w, v)
	}, 0o600, stateFile())
}

// encodeJSON writes v to w as json.MarshalIndent makes it. An error means w has part of it, or none.
func encodeJSON(w io.Writer, v any) error {
	b := bufio.NewWriterSize(w, 32<<10)
	if err := jsonv2.MarshalWrite(b, v, json.DefaultOptionsV1(), jsontext.WithIndent("  ")); err != nil {
		return err
	}
	return b.Flush()
}

// noteLocked adds a line to the recent-events log that `log` shows. Caller holds mu.
func (d *Daemon) noteLocked(at time.Time, line string) {
	d.recent = append(d.recent, proto.EventView{At: at, Line: line})
	if drop := len(d.recent) - 500; drop > 0 {
		copy(d.recent, d.recent[drop:])
		clear(d.recent[500:])
		d.recent = d.recent[:500]
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// restartWhenIdle waits without cancelling a handoff or stranding an open page. The
// same mutex keeps pushLoop from starting a handoff after the safe restart point.
func (d *Daemon) restartWhenIdle(ctx context.Context) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		d.updateReady = true
		// A page key handed out for a tab on its way here (#348) dies with this daemon's page server:
		// the restart waits out its minute, so the tab isn't turned away.
		if len(d.pushing) == 0 && (d.restartAsked || !d.pageOpenLocked(time.Now())) && !d.pageKeysOut() {
			d.updating = true
			d.mu.Unlock()
			d.stop()
			return
		}
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
