package catalog

import (
	"time"

	"github.com/terek/merlin/internal/model"
)

// OverheadModel is the model name of the rollup line that carries overhead: spend a
// harness reported inside its windows that no transcript message accounts for. It has no
// model of its own.
const OverheadModel = "(overhead)"

// coverSlack is how far outside a reported window a message may lie and still count as
// inside it.
const coverSlack = time.Second

// recentWindow is how long after its last activity a session is still "recent".
const recentWindow = 10 * time.Minute

// CostFlag says how far a session's best cost is backed by the harness's own figures.
type CostFlag string

const (
	// CostExact: the session has reported windows and nothing it owns lies outside them.
	CostExact CostFlag = "exact"
	// CostPartial: it has reported windows, and some owned spend lies outside them.
	CostPartial CostFlag = "partial"
	// CostEstimated: no reported windows at all; the cost is recomputed from tokens.
	CostEstimated CostFlag = "estimated"
	// CostRecorded: no reported windows, but every priced message the session owns carries the
	// harness's own per-call figure (Message.Recorded). Unless billed, it is the harness's
	// catalog estimate, not an invoice. A mix of recorded and recomputed messages stays
	// CostEstimated.
	CostRecorded CostFlag = "recorded"
	// CostBilled: like CostRecorded, and every one of those figures is also the provider's own
	// charge for the call (Message.Billed), with no unpriced message. A real charge: shown
	// without the estimate marker.
	CostBilled CostFlag = "billed"
	// CostUnknown: the session shows work (a final text or tool calls) but no billed
	// message and no reported window, so its cost is unknown, not zero. Totals skip it.
	CostUnknown CostFlag = "unknown"
)

// Money is a dollar amount split by where it comes from. TotalUSD = ReportedUSD +
// AttributedUSD + RecordedUSD. Reported is the counted spend inside a harness-reported
// window (the window's total less what Merlin does not count, overhead included); attributed is spend outside every window, recomputed
// from tokens; recorded is spend outside every window that is the harness's own per-call
// figure (Pi), not recomputed. BilledUSD is the part of RecordedUSD the provider reported as
// its charge.
type Money struct {
	TotalUSD      float64 `json:"totalUSD"`
	ReportedUSD   float64 `json:"reportedUSD"`
	AttributedUSD float64 `json:"attributedUSD"`
	RecordedUSD   float64 `json:"recordedUSD,omitempty"`
	BilledUSD     float64 `json:"billedUSD,omitempty"`
	// UncountedUSD is reported spend Merlin leaves out of TotalUSD: what a harness reported
	// for a model Merlin has no price for, or beyond the user's own price of it. It is not
	// part of TotalUSD, and a by-model row carries it under the model's name.
	UncountedUSD float64 `json:"uncountedUSD,omitempty"`
	// Compactions is the estimated cost of the compaction calls in the same scope; see
	// CompactionTally for how it relates to TotalUSD.
	Compactions CompactionTally `json:"compactions,omitzero"`
}

// add counts spend. attributed excludes the recorded part; billed is part of recorded.
func (m *Money) add(reported, attributed, recorded, billed float64) {
	m.ReportedUSD += reported
	m.AttributedUSD += attributed
	m.RecordedUSD += recorded
	m.BilledUSD += billed
	m.TotalUSD += reported + attributed + recorded
}

// Money returns the session's best cost split by source: reported windows, recomputed
// attribution, and the harness's recorded per-call figures. Total is BestUSD.
func (c *SessionCost) Money() Money {
	return Money{TotalUSD: c.BestUSD, ReportedUSD: c.ReportedUSD, UncountedUSD: c.UncountedUSD,
		AttributedUSD: c.UncoveredUSD + c.EstimatedUncoveredUSD - c.RecordedUSD,
		RecordedUSD:   c.RecordedUSD, BilledUSD: c.BilledUSD, Compactions: c.Compactions}
}

// CompactionTally sums the estimated cost of compaction calls (model.CompactionCall); a
// recorded call (Compaction.MessageID) is a message like any other and is not tallied.
// A call inside a reported window is already part of ReportedUSD, as overhead; one
// outside every window (UncoveredUSD) is in no total at all, since the harness never
// wrote it down. WarmUSD is what the same calls would have cost had the cache been warm
// each time.
type CompactionTally struct {
	Calls        int     `json:"calls"`
	Cold         int     `json:"cold"`
	USD          float64 `json:"usd"`
	WarmUSD      float64 `json:"warmUSD"`
	UncoveredUSD float64 `json:"uncoveredUSD"`
}

func (t *CompactionTally) add(o CompactionTally) {
	t.Calls += o.Calls
	t.Cold += o.Cold
	t.USD += o.USD
	t.WarmUSD += o.WarmUSD
	t.UncoveredUSD += o.UncoveredUSD
}

// tally is the tally of one compaction call.
func tally(call *model.CompactionCall, covered bool) CompactionTally {
	t := CompactionTally{Calls: 1, USD: call.USD, WarmUSD: call.WarmUSD}
	if call.Cache == model.CacheCold {
		t.Cold = 1
	}
	if !covered {
		t.UncoveredUSD = call.USD
	}
	return t
}

// Inherited says how much of a session's history is billed to another session.
type Inherited struct {
	From     model.SessionKey `json:"from"`
	USD      float64          `json:"usd"`
	Messages int              `json:"messages"`
}

// SessionCost is every cost figure of one session. BestUSD is the one to show and to sum;
// the function that computes it is bestCost in build.go.
type SessionCost struct {
	// BestUSD = ReportedUSD + UncoveredUSD + EstimatedUncoveredUSD.
	BestUSD float64  `json:"bestUSD"`
	Flag    CostFlag `json:"flag"`

	// ReportedUSD is the counted part of the session's reported windows: the sum of their
	// TotalUSD less UncountedUSD (windows another session owns are not included). Windows
	// lists them.
	ReportedUSD float64      `json:"reportedUSD"`
	Windows     []WindowCost `json:"windows,omitempty"`
	// UncountedUSD sums the windows' UncountedUSD: what the harness reported for models
	// Merlin has no price for, or beyond the user's own price of them. It is in no total.
	UncountedUSD float64 `json:"uncountedUSD,omitempty"`

	// OwnUSD is the attributed cost of the messages this session owns, subagents
	// included. CoveredUSD of it lies inside a window, UncoveredUSD outside every window.
	OwnUSD       float64 `json:"ownUSD"`
	CoveredUSD   float64 `json:"coveredUSD"`
	UncoveredUSD float64 `json:"uncoveredUSD"`

	// OverheadUSD = ReportedUSD - CoveredUSD, clamped at 0: what the harness reported
	// (and Merlin counts) that no transcript message and no reported model explains. A session-level figure, never spread over
	// agents or turns.
	OverheadUSD float64 `json:"overheadUSD"`

	// RecordedUSD is the part of UncoveredUSD that is the harness's own per-call figure
	// (Message.Recorded), not a recomputation from tokens. 0 for Claude Code and Codex.
	RecordedUSD float64 `json:"recordedUSD,omitempty"`
	// BilledUSD is the part of RecordedUSD whose messages are Billed: the provider's own
	// charge for the call (Message.Billed).
	BilledUSD float64 `json:"billedUSD,omitempty"`

	// The estimated output truncated messages are missing (Message.EstimatedUSD).
	// EstimatedCoveredUSD is the part inside the windows, capped per window at its overhead:
	// it explains that much of OverheadUSD. EstimatedUncoveredUSD is the part outside every
	// window, which BestUSD includes.
	EstimatedCoveredUSD   float64 `json:"estimatedCoveredUSD,omitempty"`
	EstimatedUncoveredUSD float64 `json:"estimatedUncoveredUSD,omitempty"`
	// RateDiffUSD sums the windows' RateDiffUSD: the part of OverheadUSD that is the harness
	// charging other rates than Merlin's table, not calls missing from the transcript. So
	// OverheadUSD - EstimatedCoveredUSD - RateDiffUSD is what nothing explains.
	RateDiffUSD float64 `json:"rateDiffUSD,omitempty"`

	// InheritedUSD is the attributed cost of messages in this session's files that
	// another session owns, split by owner.
	InheritedUSD  float64     `json:"inheritedUSD"`
	InheritedFrom []Inherited `json:"inheritedFrom,omitempty"`

	OwnMessages       int `json:"ownMessages"`
	InheritedMessages int `json:"inheritedMessages"`
	// TruncatedMessages is how many of the owned messages the harness wrote down before
	// they finished (Message.Truncated): their output tokens are partial, so OwnUSD and
	// the part of the best cost recomputed from tokens are lower bounds when it is non-zero.
	TruncatedMessages int `json:"truncatedMessages,omitempty"`
	// UnpricedMessages is how many of the owned messages were billed on a model with no
	// price (Message.Unpriced): they count $0 in OwnUSD.
	UnpricedMessages int `json:"unpricedMessages,omitempty"`
	// UnrecordedAgents is how many agent runs the harness kept no record of (the digest's
	// Cost.UnrecordedAgents): their spend is unknown, not $0, so every dollar figure is "at least".
	UnrecordedAgents int `json:"unrecordedAgents,omitempty"`
	// LowerBound: BestUSD is a lower bound, because a message the session owns has a model
	// with no price (Message.Unpriced, inside a reported window or outside every one), or a
	// reported window has spend on such a model (UncountedUSD): the harness's own figure for
	// it is not counted.
	LowerBound bool `json:"lowerBound,omitempty"`
	// Compactions is the estimated cost of the session's compaction calls, main agent and
	// sub-agents; see CompactionTally.
	Compactions CompactionTally `json:"compactions,omitzero"`
}

// WindowCost is a reported window with what the session's own messages inside it add up to.
type WindowCost struct {
	model.ReportedWindow
	// CoveredUSD is the attributed cost of the session's own messages inside the window.
	CoveredUSD float64 `json:"coveredUSD"`
	// OverheadUSD = TotalUSD - UncountedUSD - CoveredUSD: what the harness reported in the
	// window that no message and no reported model explains, negative when the messages add
	// up to more. Not clamped, so the windows add up to ReportedUSD - CoveredUSD. TotalUSD
	// (the embedded window's) stays the harness's raw figure; UncountedUSD sits beside it.
	OverheadUSD float64 `json:"overheadUSD"`
	// EstimatedUSD is the estimated output of the window's truncated messages, capped at
	// OverheadUSD - RateDiffUSD (never below 0): the part of the overhead it explains. EstimateScale is set
	// when the cap applies: the share of each message's EstimatedUSD that is counted.
	EstimatedUSD  float64  `json:"estimatedUSD,omitempty"`
	EstimateScale *float64 `json:"estimateScale,omitempty"`
}

// LinkKind says whether a child session took over from its parent, branched off it or was
// started by it.
type LinkKind string

const (
	// LinkFork: both sessions go on from the copy point (the copy carries a forkedFrom
	// marker, or the parent has turns of its own after it).
	LinkFork LinkKind = "fork"
	// LinkContinuation: the parent stops where the child's copy ends.
	LinkContinuation LinkKind = "continuation"
	// LinkSpawned: the parent started the child through a tool (a bash call running a child
	// Pi). The two share no messages; the link is a heuristic (directory, start time within
	// the call, exact first prompt), never explicit. AtTurn is the parent's turn of the call.
	LinkSpawned LinkKind = "spawned"
)

// Link joins a parent session to a child that starts with a copy of its history.
type Link struct {
	Parent         model.SessionKey `json:"parent"`
	Child          model.SessionKey `json:"child"`
	SharedMessages int              `json:"sharedMessages"`
	SharedTurns    int              `json:"sharedTurns"`
	// AtTurn is the index, in the parent, of the last turn the child copied; -1 if none.
	AtTurn int `json:"atTurn"`
	// Explicit: a marker in the child (forkedFrom, inheritedFrom) names the parent.
	Explicit bool     `json:"explicit"`
	Kind     LinkKind `json:"kind"`
}

// State is the liveness of a session.
type State string

const (
	StateBusy   State = "busy"   // running, working
	StateIdle   State = "idle"   // running, waiting for input
	StateRecent State = "recent" // not running, activity within the last 10 minutes
	StateEnded  State = "ended"
)

// Running reports whether the state is busy or idle.
func (s State) Running() bool { return s == StateBusy || s == StateIdle }

// SessionInfo is everything the catalog derives about one session, besides its digest
// (see Catalog.Digest). It is a value; the slices in it are shared and must not be
// modified.
type SessionInfo struct {
	Key        model.SessionKey  `json:"key"`
	Project    string            `json:"project"`
	ProjectKey string            `json:"projectKey"`
	Cwd        string            `json:"cwd,omitempty"`
	Branch     string            `json:"branch,omitempty"`
	Title      string            `json:"title,omitempty"`
	Name       string            `json:"name,omitempty"`
	Kind       model.SessionKind `json:"kind"`

	StartedAt      time.Time      `json:"startedAt,omitzero"`
	LastActivityAt time.Time      `json:"lastActivityAt,omitzero"`
	EndState       model.EndState `json:"endState,omitempty"`
	SourceMissing  bool           `json:"sourceMissing,omitempty"`

	Turns int         `json:"turns"`
	Cost  SessionCost `json:"cost"`

	// InheritedTurns are the indexes of turns copied from the parent (matched by prompt
	// uuid), ascending. FirstOwnTurn is the index of the first turn that is not
	// inherited, -1 when every turn is.
	InheritedTurns []int `json:"inheritedTurns,omitempty"`
	FirstOwnTurn   int   `json:"firstOwnTurn"`

	// Parent is the link to the session this one continues or forks from; Children are
	// the links to the sessions that copied from this one, oldest first.
	Parent   *Link  `json:"parent,omitempty"`
	Children []Link `json:"children,omitempty"`
	// Root is the root of the session's family (itself when it has no parent).
	Root model.SessionKey `json:"root"`
	// Leaf: no session continues from this one (it may still have fork children). The
	// leaves of a family are the candidates to resume.
	Leaf bool `json:"leaf"`

	// State is filled by List (and StateOf) when liveness is supplied.
	State State `json:"state,omitempty"`
}

// Family is a tree of linked sessions.
type Family struct {
	Root model.SessionKey
	// Members in tree order (a parent before its children, siblings oldest first).
	Members []model.SessionKey
	// Leaves are the members nobody continues from, newest first by last activity.
	Leaves []model.SessionKey
}

// Dim is a rollup dimension.
type Dim int

const (
	ByProject Dim = iota
	ByDay
	ByModel
	ByKind
	// The groupings (places.go). ByRepo puts a session's whole spend under its repository;
	// ByBranch splits it over its turns' branches, ByBead over the beads it worked on (the
	// rest under NoBead) and ByFamily over those beads' families, in proportion to the
	// attributed cost of its messages.
	ByRepo
	ByBranch
	ByBead
	ByFamily
	// ByCheckout and ByRemote put a session's whole spend under its primary checkout or remote
	// (location.go), like ByRepo.
	ByCheckout
	ByRemote
	// ByClass splits spend over the price classes (input, output, cache read, cache write) and ByAgent over
	// the main thread and the agents (spendsplit.go).
	ByClass
	ByAgent
	// ByDir puts a session's whole spend under its folder (location.go).
	ByDir
	// ByHour groups by local hour (2006-01-02T15, Row.Hour); the spend is the ByDay spend, finer.
	ByHour
	// ByDepth groups by the context band of the call (depth.go); overhead has none.
	ByDepth
)

// facet reports whether the dimension needs the groupings.
func (d Dim) facet() bool { return d >= ByRepo && d <= ByRemote || d == ByDir }

// Row is one line of a rollup. Only the fields of the requested dimensions are set.
// Sessions counts the distinct sessions that contributed spend to the row.
type Row struct {
	Project  string `json:"project,omitempty"`
	Dir      string `json:"dir,omitempty"`
	Day      string `json:"day,omitempty"`  // local date, 2006-01-02
	Hour     string `json:"hour,omitempty"` // by=hour: local hour, 2006-01-02T15
	Model    string `json:"model,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Checkout string `json:"checkout,omitempty"`
	Remote   string `json:"remote,omitempty"`
	Branch   string `json:"branch,omitempty"` // repository#branch (SplitBranchKey)
	Bead     string `json:"bead,omitempty"`
	Family   string `json:"family,omitempty"` // the root bead of the family
	Class    string `json:"class,omitempty"`  // by=class: input, output, cacheRead, cacheWrite or (unsplit)
	Agent    string `json:"agent,omitempty"`  // by=agent: main, agents or (unsplit)
	Depth    string `json:"depth,omitempty"`  // by=depth: 0-100k, 100k-200k, 200k-500k, 500k+ or (overhead)
	Sessions int    `json:"sessions"`
	// UnrecordedAgents is how many agent runs the harness kept no record of, in the sessions
	// behind the row (SessionCost.UnrecordedAgents; a session that spans several rows counts in
	// each). Their spend is unknown, not $0, so a row with any is "at least".
	UnrecordedAgents int `json:"unrecordedAgents,omitempty"`
	Money
}

// ScriptedLine is the aggregate that stands in for scripted (sdk) sessions in listings:
// one per project and local day. Count is the number of scripted sessions that started on
// that day; Money is the spend of that day, which can include a session that started the
// day before.
type ScriptedLine struct {
	Project string `json:"project"`
	Day     string `json:"day"`
	Count   int    `json:"count"`
	// Refused is how many of Count ended on a call refused at a usage limit and made no
	// billed call: runs that never got past the limit. They stay in Count.
	Refused int `json:"refused,omitempty"`
	Money
}

// Listing is the result of List.
type Listing struct {
	Sessions []SessionInfo // never scripted sessions; last activity, newest first
	Scripted []ScriptedLine
}

// Tree is one family of linked sessions as the list shows it. A tree is selected when any
// of its members is; it then holds all of them.
type Tree struct {
	Root model.SessionKey
	// Open is the member to resume: the newest leaf.
	Open model.SessionKey
	// LastActivityAt is the newest last activity of any member.
	LastActivityAt time.Time
	// BestUSD is the sum of the members' best costs (each counts only what it owns).
	BestUSD float64
	// Members in tree order (a parent before its children, siblings oldest first), State
	// filled when liveness is known.
	Members []SessionInfo
}

// Filter selects sessions. The zero value selects everything.
type Filter struct {
	Harness string
	// Account selects an opaque account key, or "unknown" for unassigned spend.
	Account string
	// Project is a project directory (or a harness storage key).
	Project string
	Kinds   []model.SessionKind
	// Since and Until bound the session's last activity: Since <= lastActivityAt < Until.
	Since, Until time.Time
	// States keeps sessions in one of these liveness states; it needs the Liveness
	// passed to List.
	States []State
	// DayFrom and DayTo (local dates, inclusive) restrict rollups and scripted lines to
	// spend on those days. They do not select sessions.
	DayFrom, DayTo string
	// From and To (instants) restrict rollups to spend with From <= minute < To, where a fact's
	// minute is the UTC minute of its message and both bounds are rounded down to the minute. They
	// combine with DayFrom/DayTo. A fact without a time passes only when both are zero.
	From, To time.Time
	// Repo keeps the sessions that count under a repository (its git common dir), Checkout
	// those under a checkout and Remote those under a remote; NoneFilter selects the sessions
	// with none. Touched widens the most specific of them from the primary value to every value
	// the session touched: Checkout when it is set (Repo and Remote then stay primary), else Repo
	// and Remote (a none filter stays primary). Branch keeps those with a
	// turn on a branch; Bead those that worked on a bead or on one below it in its family,
	// or, when it is a bead prefix (merlin), on any bead of that prefix. See places.go and
	// location.go.
	Repo, Checkout, Remote, Branch, Bead string
	Touched                              bool
	// Place and In are the Overview's scope: the sessions whose primary value of the place key (dir,
	// checkout, repo, remote or bead) sits at or under the path In (see scope.go). Only, when not nil,
	// keeps those sessions. NoScripted leaves the scripted lines out.
	Place, In  string
	Only       map[model.SessionKey]bool
	NoScripted bool

	facet func(Filter, *sess) bool // set by Catalog.prepare when one of the three is
}

// Field names the part of a session a search hit matched.
type Field string

const (
	FieldTitle      Field = "title"
	FieldPrompt     Field = "prompt"
	FieldFinal      Field = "final"
	FieldCompaction Field = "compaction"
	FieldProject    Field = "project"
	FieldCwd        Field = "cwd"
	FieldBranch     Field = "branch"
)

// rank orders fields: lower comes first in results.
func (f Field) rank() int {
	switch f {
	case FieldTitle, FieldPrompt:
		return 0
	case FieldFinal:
		return 1
	case FieldCompaction:
		return 2
	}
	return 3
}

// Hit is one search result.
type Hit struct {
	Session model.SessionKey `json:"session"`
	// Root is the root of the session's tree (the session itself when it has no parent).
	Root    model.SessionKey `json:"root"`
	Title   string           `json:"title,omitempty"`
	Project string           `json:"project"`
	At      time.Time        `json:"at,omitzero"`
	Field   Field            `json:"field"`
	// Turn is the turn index (prompt, final) or compaction index (compaction); -1 for
	// session-level fields.
	Turn      int    `json:"turn"`
	Abandoned bool   `json:"abandoned,omitempty"`
	Snippet   string `json:"snippet"`
	// ContinuedIn lists the other sessions that contain the same turn or compaction:
	// the family's leaves first, then the rest, newest first.
	ContinuedIn []model.SessionKey `json:"continuedIn,omitempty"`
}

// SearchOptions narrows a search. Limit <= 0 means no limit.
type SearchOptions struct {
	Filter Filter
	Limit  int
}

// Diagnostics summarises what the last rebuild saw.
type Diagnostics struct {
	Sessions         int // sessions in the catalog (stubs excluded)
	Stubs            int // error stubs, not indexed
	Scripted         int
	Messages         int // distinct message ids
	SharedMessages   int // message ids found in more than one session
	Links            int
	CycleBreaks      int     // parent links dropped because markers formed a cycle
	SharedWindows    int     // reported windows found in more than one session
	OverheadClamped  int     // sessions whose covered spend exceeded the reported total
	ReportedUSD      float64 // sum of owned windows
	CoveredUSD       float64 // attributed cost of owned messages inside windows
	BestUSD          float64 // sum of best costs
	SessionsUncover  int     // sessions with owned spend outside every window
	SessionsEstimate int     // sessions without reported windows
	SessionsUnknown  int     // sessions with work but no messages and no windows: cost unknown
}
