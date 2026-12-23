package web

import (
	"context"
	"errors"
	"time"

	"github.com/a-Fig/murmur/internal/tags"
)

// Source is everything the page shows and changes. The daemon implements it; the page reaches
// the daemon through nothing else. Each method's ctx says, through Watched, whether the page that
// called can be seen.
type Source interface {
	// State is this device, every device the daemon knows of with its sessions, and the mutes.
	State(ctx context.Context) (State, error)
	// Messages returns the messages after cursor, oldest first, and the cursor to pass next
	// time. An empty cursor asks for the most recent ones, as many as the source keeps.
	Messages(ctx context.Context, cursor string) (msgs []Message, next string, groups []string, err error)
	// Unread returns the messages the page would show the person as unread, oldest first.
	Unread(ctx context.Context) ([]UnreadMessage, error)
	// Activity returns what sessions did, other than send messages, after cursor, oldest first,
	// and the cursor to pass next time (#448). An empty cursor asks for as much as the source keeps.
	Activity(ctx context.Context, cursor string) (acts []Activity, next string, err error)
	// Settings returns the human's settings for this device.
	Settings(ctx context.Context) (Settings, error)
	// SetSettings replaces them, saved so they outlast a restart, and returns them as saved.
	SetSettings(ctx context.Context, s Settings) (Settings, error)
	// SetRepoPolicy changes one setting in the mesh owner's signed policy.
	SetRepoPolicy(ctx context.Context, change RepoPolicyChange) error
	// Unmute undoes the mute by session by of session muted, both names.
	Unmute(ctx context.Context, by, muted string) error
	// SetTags is a human's change to the tags of the session at addr, its device/session: add, then
	// remove. On another device, the change takes effect when that device reads it.
	SetTags(ctx context.Context, addr string, add, remove []string) error
	// Restart restarts the daemon onto a newer binary that is installed and waiting
	// (Version.Ready), without waiting for the page to close. It returns ErrNoUpdate if none is.
	Restart(ctx context.Context) error
	// SetAccount gives this device's person a name, or a new one, and optionally sets this
	// device's nickname when nick is non-nil ("" clears it, nil leaves any existing nickname as
	// is), and returns the account. An error says why the name or nickname won't do, in words
	// to show them.
	SetAccount(ctx context.Context, name string, nick *string) (Account, error)
	// SetNick gives this device a nickname (#190, #533), as `mur nickname` does, or with "" takes
	// it off, and returns the account. An error says why the nickname won't do, in words to show.
	SetNick(ctx context.Context, nick string) (Account, error)
	// SetColor picks this device's colour (#573), 1 to bus.Colors, or with 0 lets it be chosen, and
	// returns the account. An error says why the colour won't do: another device has it.
	SetColor(ctx context.Context, color int) (Account, error)
	// Send sends text as this device's person to a name, a device/session address, a device or "*",
	// with files if any (#570). It returns once the message is on the remote; an error means it
	// wasn't sent, and says why.
	Send(ctx context.Context, to, text string, files []Upload) (Sent, error)
	// File returns the index'th file of the message with that ID, fetching it if it isn't on this
	// device yet. An error says why it can't be had, in words to show: one that is ErrNoFile if
	// asking again won't help, any other if it might (the remote couldn't be reached).
	File(ctx context.Context, id string, index int) (name string, data []byte, err error)
	// MarkRead takes these messages out of the person's unread.
	MarkRead(ctx context.Context, ids []string) error
	// LeaveGroup takes the person out of a group chat they wrote in (#1267), and returns the
	// account. Sending to the group puts them back.
	LeaveGroup(ctx context.Context, group string) (Account, error)
	// Health is how this device is doing with the remote and its sessions (health.go).
	Health(ctx context.Context) (Health, error)
}

type RepoPolicyChange struct {
	EncryptionMode string `json:"encryptionMode,omitempty"`
	AllowFiles     *bool  `json:"allowFiles,omitempty"`
	AutoRotate     *bool  `json:"autoRotate,omitempty"`
	RequireSigned  *bool  `json:"requireSigned,omitempty"`
	AllowSubagents *bool  `json:"allowSubagents,omitempty"`
}

// ErrNoUpdate is Restart's answer when no installed update is waiting.
var ErrNoUpdate = errors.New("no update is waiting to be restarted onto")

// State is what the page's sessions view and mute list show.
type State struct {
	// Repo is the name of the repository this page is a clone of, as the repo picker shows it.
	Repo string `json:"repo,omitempty"`
	// Slug is the repository's owner/name from its remote's address ("a-Fig/murmur"), which the page
	// shows where it says which repo it is. Without an owner in the address it is Repo.
	Slug             string   `json:"slug,omitempty"`
	Device           string   `json:"device"` // this device's ID
	Devices          []Device `json:"devices"`
	Mutes            []Mute   `json:"mutes"`
	Version          Version  `json:"version"`
	Account          Account  `json:"account"`
	MeshOwner        string   `json:"meshOwner,omitempty"` // verified owner's device ID
	OwnsMesh         bool     `json:"ownsMesh,omitempty"`
	EncryptionMode   string   `json:"encryptionMode,omitempty"`
	RepoFilesOff     bool     `json:"repoFilesOff,omitempty"`
	RepoSubagentsOff bool     `json:"repoSubagentsOff,omitempty"`
	AutoRotate       bool     `json:"autoRotate,omitempty"`    // the owner's automatic team key rotation
	RequireSigned    bool     `json:"requireSigned,omitempty"` // the owner's "require signed messages" (#1430)
	// Receipts is, for each of the person's recent messages, by its ID, how far it got with each of
	// its recipients (#26). It changes after the message is sent, so it rides on the state, which
	// the page asks for every few seconds, and not on the message.
	Receipts map[string][]Receipt `json:"receipts,omitempty"`
	// Mode is this device's mode in this repo (Settings.Mode): while it is ModeInvisible the page
	// shows none of its agents, and sends nothing.
	Mode string `json:"mode,omitempty"`
	// SendFiles, ReceiveFiles and AllowSubagents are this device's switches (Settings, #765, #1499),
	// here as well so every open page follows a change made on another, and none saves back what it last saw.
	SendFiles        bool `json:"sendFiles,omitempty"`
	ReceiveFiles     bool `json:"receiveFiles,omitempty"`
	AgentsSendOff    bool `json:"agentsSendOff,omitempty"`
	AgentsReceiveOff bool `json:"agentsReceiveOff,omitempty"`
	AllowSubagents   bool `json:"allowSubagents,omitempty"`
}

// Receipt is how far one of the person's messages got with one recipient (#26).
type Receipt struct {
	Addr   string `json:"addr"` // the recipient's device/session
	Name   string `json:"name"` // what to call them: a session's name, a person's, or the address
	Person bool   `json:"person,omitempty"`
	// State is the furthest mark from the recipient's device: queued, handed, delivered or read
	// (bus.Mark*). "" is none yet.
	State string    `json:"state,omitempty"`
	At    time.Time `json:"at,omitzero"` // the recipient device's clock when it got there
}

// Version is this daemon's version, and what is known of a newer one (#240).
type Version struct {
	Running string `json:"running"`
	// Latest is the newest release, when it is newer than Running; else "". When Ready, it is the
	// version installed, which a later release doesn't change: that is what a restart starts.
	Latest string `json:"latest,omitempty"`
	// Ready says a newer binary is installed, and the daemon restarts onto it once no page has
	// been open for a while, or when Restart asks it to.
	Ready bool `json:"ready,omitempty"`
	// Auto says Latest is being installed without the user: updates are on and the last check
	// went through.
	Auto bool `json:"auto,omitempty"`
	// Off says the last check found updates off here, so Latest isn't coming on its own; else a
	// Latest that isn't Auto is one whose check or install failed.
	Off bool `json:"off,omitempty"`
	// CanInstall says a person can install Latest from the page (Updates.InstallNow, #1045):
	// updates won't, since they are off here or the last attempt failed, and this daemon's updater
	// is running to do it.
	CanInstall bool `json:"canInstall,omitempty"`
	// Install is the command that installs Latest by hand, for this OS (#1217), when this daemon's
	// updater has stopped and the installers write the binary running here. Stuck is that binary's
	// path when they don't: it is updated where it lives.
	Install string `json:"install,omitempty"`
	Stuck   string `json:"stuck,omitempty"`
	// Installing says a person asked for Latest to be installed and the daemon is at it.
	Installing bool `json:"installing,omitempty"`
	// InstallError is why the install a person last asked for failed, in words to show.
	InstallError string `json:"installError,omitempty"`
	// Daemon tells this daemon from the one that replaces it, even at the same version (a
	// reinstall by hand): the page reloads when it changes.
	Daemon string `json:"daemon,omitempty"`
}

// Account is this device's person (#242).
type Account struct {
	Name string `json:"name,omitempty"` // "" until they choose one
	Addr string `json:"addr,omitempty"`
	// Taken is the device whose person holds this name in the names registry, "" if this device
	// does or nobody does (#268). They are asked to choose another.
	Taken string `json:"taken,omitempty"`
	// Suggested is the name to offer someone who has none, from their git user name. "" if that
	// makes no name, or one already taken.
	Suggested string `json:"suggested,omitempty"`
	// Unread is the IDs of the messages sent to them that they haven't opened.
	Unread []string `json:"unread,omitempty"`
	// Nick is the nickname this device's person gave it (#190), "" if none: not the name it is
	// called by without one, which Device.Nick gives.
	Nick string `json:"nick,omitempty"`
	// Color is the colour this device's person picked (#573), 1 to bus.Colors, 0 if none.
	// ColorLost is what the device that took their last pick is called, "" if none did: a pick
	// that loses a race, or that someone made while this device was away, is given up.
	Color     int    `json:"color,omitempty"`
	ColorLost string `json:"colorLost,omitempty"`
	// Left is the group chats they have left (#1267): their posts there no longer make the chat
	// theirs or them a member, until they write in it again.
	Left []string `json:"left,omitempty"`
	// Groups is the group chats they have posted in (#1266), least recently posted first: kept
	// apart from the message log so a group stays theirs even after their own post ages out.
	Groups []string `json:"groups,omitempty"`
	// Offers are names and device nicknames this person chose in other joined clones on this
	// machine (#1277), most recently active first. Empty once they pick a name here.
	Offers []AccountOffer `json:"offers,omitempty"`
}

// AccountOffer is a person name and device nickname chosen in another joined clone on this
// machine (#1277), offered when the person hasn't named themselves in this repo yet. It is read
// locally and sent nowhere until they accept.
type AccountOffer struct {
	Name string `json:"name"`
	// Nick is the offered device nickname, or "" when that clone used the default or NickProblem is
	// non-empty (so clients never submit an unusable nickname by accident).
	Nick        string `json:"nick,omitempty"`
	Repo        string `json:"repo"`                  // owner/name slug when known, or repo name
	Taken       string `json:"taken,omitempty"`       // device whose person already holds Name here
	Problem     string `json:"problem,omitempty"`     // any other reason Name can't be used here
	NickProblem string `json:"nickProblem,omitempty"` // why the other clone's nickname can't be used here
}

// Person is a person on a device.
type Person struct {
	Name       string     `json:"name"`
	Addr       string     `json:"addr"`
	LastActive time.Time  `json:"lastActive,omitzero"` // when a page someone could see last called its daemon
	Tags       []tags.Tag `json:"tags,omitempty"`      // human, always (#267)
}

// Sent is what became of a message a person sent.
type Sent struct {
	ID string `json:"id"`
	// Note says something the sender should know, such as that the recipient is on do not disturb.
	Note string `json:"note,omitempty"`
}

// Device is one device: one clone's daemon.
type Device struct {
	ID    string `json:"id"`
	Host  string `json:"host"`
	Owner string `json:"owner,omitempty"`
	// Nick is what the device is called (#190): the nickname its user gave it, else its person's name.
	Nick string `json:"nick,omitempty"`
	Self bool   `json:"self,omitempty"`
	// Reachable says the device's heartbeat is current, so its sessions can get messages now.
	Reachable bool      `json:"reachable"`
	LastSeen  time.Time `json:"lastSeen"` // when this daemon last saw the device's presence change
	Sessions  []Session `json:"sessions"`
	// Person is the person on this device, nil if they have no account.
	Person *Person `json:"person,omitempty"`
	// Color is the colour of the device's faces (#560, #573), a place in the page's palette, 0 to
	// bus.Colors-1. Picked says its person picked it; otherwise it was chosen for them.
	Color  int  `json:"color"`
	Picked bool `json:"picked,omitempty"`
	// DND says the device is on do not disturb (Settings.Mode): its sessions get no message yet.
	DND bool `json:"dnd,omitempty"`
	// Older says the device is on a version from before signed messages while the repo requires
	// them (#1430): what its sessions send isn't delivered.
	Older bool `json:"older,omitempty"`
}

// Session is one agent session.
type Session struct {
	Name string `json:"name"` // two words, like quiet-otter; also its address
	// Addr is its address on the bus, device/session. Name is Addr until the session has a name,
	// which can land after its first messages; the page goes by Addr to tie the two together.
	Addr   string `json:"addr,omitempty"`
	Agent  string `json:"agent"` // claude-code, codex, ...
	Branch string `json:"branch,omitempty"`
	// Committed is the branches the session has committed to, most recent first (#21).
	Committed []string `json:"committed,omitempty"`
	Doing     string   `json:"doing,omitempty"` // the status line the session set, else its conversation's title
	// Worktree is the name of the session's worktree folder. Only sessions on this device have
	// one: it never leaves the machine.
	Worktree   string    `json:"worktree,omitempty"`
	Started    time.Time `json:"started"`
	LastActive time.Time `json:"lastActive,omitzero"` // its last tool call or request; zero if unknown
	// Tags is the session's tags, in order of name, each with where it came from: the session,
	// derived by its daemon, or a human (#198).
	Tags []tags.Tag `json:"tags,omitempty"`
	// HookOff says Murmur's hook doesn't run for the session, so it isn't told of messages while
	// it works (#225).
	HookOff bool `json:"hookOff,omitempty"`
}

// UnreadMessage is a message to the person that they haven't opened, as much of it as a
// notification shows.
type UnreadMessage struct {
	ID      string `json:"id"`
	From    string `json:"from"` // the sender's name
	Subject string `json:"subject"`
}

// Message is one message between sessions.
type Message struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`   // the sender's name
	To      string    `json:"to"`     // a name, a device ID, a group's tag, or "*"
	ToKind  string    `json:"toKind"` // ToSession, ToDevice, ToGroup or ToAll
	Subject string    `json:"subject"`
	Body    string    `json:"body,omitempty"`
	At      time.Time `json:"at"` // the sender's clock
	// FromAddr and ToAddr are what the bus carried: the sender's device/session, and the
	// recipient's device/session, device ID or "*". A name that lands later then reaches a
	// message the page already holds.
	FromAddr string `json:"fromAddr,omitempty"`
	ToAddr   string `json:"toAddr,omitempty"`
	// FromPerson and ToPerson say that end is a person, not an agent's session.
	FromPerson bool `json:"fromPerson,omitempty"`
	ToPerson   bool `json:"toPerson,omitempty"`
	// Files is the files the message carries (#570), which the page asks for one at a time
	// (/api/file) when it shows them.
	Files []File `json:"files,omitempty"`
}

// File is one file a message carries, as the page lists it.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ErrNoFile is what a Source's File error is when the file can't be had at all: its message has
// no such file, or it is gone from the remote. The page says so and stops asking.
var ErrNoFile = errors.New("no such file")

// Upload is a file a person sends with a message from the page.
type Upload struct {
	Name string
	Data []byte
}

// Message.ToKind values.
const (
	ToSession = "session"
	ToDevice  = "device"
	ToAll     = "all"
	ToGroup   = "group" // a group's tag (#184): every session that has it
)

// Mute is one session's mute of another: the muted session's messages never reach it.
type Mute struct {
	By    string    `json:"by"`
	Muted string    `json:"muted"`
	At    time.Time `json:"at"`
	// CanUnmute says this device may undo the mute, so the page offers to.
	CanUnmute bool `json:"canUnmute"`
}

// Settings are the human's choices for this device.
type Settings struct {
	// Wake is the device-wide default for whether a message may wake an idle session.
	Wake Wake `json:"wake"`
	// SessionWake overrides Wake for single sessions on this device, by name.
	SessionWake map[string]Wake `json:"sessionWake,omitempty"`
	// Busy is the device-wide default for what a busy session is given by Murmur's hook when a
	// message arrives (#204): BusySubject or BusyWhole, "" standing for BusySubject. Only a session
	// the hook runs in, Claude Code's, is affected.
	Busy string `json:"busy"`
	// SessionBusy overrides Busy for single sessions on this device, by name.
	SessionBusy map[string]string `json:"sessionBusy,omitempty"`
	// Mode is this device's mode in this repo (#681): ModeOnline ("" too), ModeDND, where the
	// device and its agents are seen but no message reaches them, or ModeInvisible, as if offline.
	Mode string `json:"mode,omitempty"`
	// SendFiles and ReceiveFiles say this device sends and takes the files a message carries, in
	// this repo (#765, Tyler, 2026-11-16): both off until its person turns them on, here or in All
	// repos, whose choices a repo joined later takes too (#816, Tyler, 2026-11-28). With sending
	// off, a send with files is refused; with receiving off, a message from another device arrives
	// as its text, its files neither fetched nor shown. Each is for the person and their agents
	// alike, unless AgentsSendOff or AgentsReceiveOff keeps it to the person.
	SendFiles        bool `json:"sendFiles"`
	ReceiveFiles     bool `json:"receiveFiles"`
	AgentsSendOff    bool `json:"agentsSendOff"`
	AgentsReceiveOff bool `json:"agentsReceiveOff"`
	// AllowSubagents lets this device's subagents join Murmur in this repo when the repo's policy
	// also allows them (#1499). Off by default.
	AllowSubagents bool `json:"allowSubagents"`
	// FilesSet names the file switches a save sets (sendFiles, agentsReceiveOff, ...); the daemon
	// keeps the rest as they are, so a page that hasn't yet seen another's change can't undo it
	// (Sol's review of #769). Only a save carries it.
	FilesSet []string `json:"filesSet,omitempty"`
	// Set names which of the device-wide wake and busy choices ("wake", "busy") a save sets, and the
	// daemon keeps the other as it has it: a page that loaded its settings before the daemon took a
	// change for all repos (#816) would otherwise put back the old one with any save, such as a
	// session's own choice. nil sets both, for a client that doesn't name them; the page always does.
	Set []string `json:"set,omitempty"`
	// DefaultMinutes is what Wake.Minutes 0 stands for: 5, or the prompt-cache length if known.
	// The source reports it; SetSettings ignores it.
	DefaultMinutes int `json:"defaultMinutes"`
}

// Wake is one choice of whether a message from another session may wake an idle session.
type Wake struct {
	When string `json:"when"` // WakeAlways, WakeWithin or WakeNever
	// Minutes, for WakeWithin, is how long a session may have been idle and still be woken.
	// 0 means Settings.DefaultMinutes.
	Minutes int `json:"minutes,omitempty"`
}

// The device's modes (Settings.Mode, #681).
const (
	ModeOnline    = "online"
	ModeDND       = "dnd"
	ModeInvisible = "invisible"
)

// Wake.When values.
const (
	WakeAlways = "always"
	WakeWithin = "within"
	WakeNever  = "never"
)

// Busy values. With BusySubject the hook shows the sender and subject, and the agent reads the
// body with inbox; with BusyWhole it shows the message as it would go in as a turn, and the
// message is read. A message with no body is shown the second way under either (#355).
const (
	BusySubject = "subject"
	BusyWhole   = "whole"
)

func validBusy(b string) bool { return b == BusySubject || b == BusyWhole }

// MaxWakeMinutes bounds Wake.Minutes: a day.
const MaxWakeMinutes = 24 * 60

func (w Wake) valid() bool {
	switch w.When {
	case WakeAlways, WakeNever:
		return w.Minutes == 0
	case WakeWithin:
		return w.Minutes >= 0 && w.Minutes <= MaxWakeMinutes
	}
	return false
}

// PR is the open pull request a branch heads, as GitHub reports it. Only humans need it, so it
// comes from GitHub when the page is viewed, never from the bus.
type PR struct {
	Number int    `json:"number"`
	Draft  bool   `json:"draft"`
	URL    string `json:"url"`
}
