package server

import (
	"time"

	"github.com/terek/merlin/internal/catalog"
	"github.com/terek/merlin/internal/model"
)

// Every response body of the API is one of the types in this file (or a catalog or model
// type embedded in one). Keys are camelCase, times RFC 3339, USD float64.

// Error codes of ErrorBody.
const (
	CodeInvalidParameter = "invalid_parameter"      // 400
	CodeForbiddenHost    = "forbidden_host"         // 403
	CodeForbiddenOrigin  = "forbidden_origin"       // 403
	CodeNotFound         = "not_found"              // 404
	CodeMethodNotAllowed = "method_not_allowed"     // 405
	CodeAmbiguousID      = "ambiguous_id"           // 409
	CodeConflict         = "conflict"               // 409
	CodeUnsupportedMedia = "unsupported_media_type" // 415
	CodeInternal         = "internal"               // 500
	CodeUnavailable      = "unavailable"            // 503
)

// ErrorBody is the body of every non-2xx response.
type ErrorBody struct {
	Error ErrorInfo `json:"error"`
}

// ErrorInfo says what went wrong. Candidates is set for CodeAmbiguousID.
type ErrorInfo struct {
	Code       string      `json:"code"`
	Message    string      `json:"message"`
	Candidates []Candidate `json:"candidates,omitempty"`
}

// Candidate is a session an ambiguous id prefix matches.
type Candidate struct {
	Key            model.SessionKey `json:"key"`
	Title          string           `json:"title,omitempty"`
	Project        string           `json:"project"`
	LastActivityAt time.Time        `json:"lastActivityAt,omitzero"`
}

// CostBrief is the cost of a session as the list shows it. BestUSD is the figure to show
// and to sum; Flag says how it is backed (exact, partial, estimated). The full breakdown
// is catalog.SessionCost in SessionDetail.
type CostBrief struct {
	BestUSD      float64          `json:"bestUSD"`
	Flag         catalog.CostFlag `json:"flag"`
	ReportedUSD  float64          `json:"reportedUSD"` // the counted part: the windows' totalUSD less their uncountedUSD
	UncoveredUSD float64          `json:"uncoveredUSD"`
	OverheadUSD  float64          `json:"overheadUSD"`
	InheritedUSD float64          `json:"inheritedUSD"`
	// LowerBound, TruncatedMessages and UnpricedMessages are catalog.SessionCost's.
	LowerBound        bool `json:"lowerBound,omitempty"`
	TruncatedMessages int  `json:"truncatedMessages,omitempty"`
	UnpricedMessages  int  `json:"unpricedMessages,omitempty"`
	UnrecordedAgents  int  `json:"unrecordedAgents,omitempty"`
}

// LineageBrief is the lineage of a session as the list shows it.
type LineageBrief struct {
	Parent     *model.SessionKey `json:"parent,omitempty"`
	ParentKind catalog.LinkKind  `json:"parentKind,omitempty"`
	Children   int               `json:"children"`
	Root       model.SessionKey  `json:"root"`
	// Leaf: no session continues from this one.
	Leaf bool `json:"leaf"`
	// InheritedTurns is how many turns were copied from the parent; FirstOwnTurn is the
	// index of the first turn that is not (-1 when every turn is).
	InheritedTurns int `json:"inheritedTurns"`
	FirstOwnTurn   int `json:"firstOwnTurn"`
}

// SessionSummary is a session without its turns and messages: one row of the session
// list, the payload of the session-updated event, and the head of SessionDetail.
type SessionSummary struct {
	Key            model.SessionKey  `json:"key"`
	Project        string            `json:"project"`
	ProjectKey     string            `json:"projectKey"`
	Cwd            string            `json:"cwd,omitempty"`
	Branch         string            `json:"branch,omitempty"`
	Title          string            `json:"title,omitempty"`
	Name           string            `json:"name,omitempty"`
	Kind           model.SessionKind `json:"kind"`
	StartedAt      time.Time         `json:"startedAt,omitzero"`
	LastActivityAt time.Time         `json:"lastActivityAt,omitzero"`
	EndState       model.EndState    `json:"endState,omitempty"`
	SourceMissing  bool              `json:"sourceMissing,omitempty"`
	// State: busy, idle (running), recent, ended.
	State catalog.State `json:"state"`
	Turns int           `json:"turns"`
	// HumanTurns is the digest's stats.humanTurns: turns a person typed.
	HumanTurns int `json:"humanTurns"`
	Agents     int `json:"agents"` // sub-agents and teammates, compaction calls excluded
	// LastPrompt is the last human turn that was not abandoned (the last human turn when
	// all are); omitted when the session has no human turn. Recap is the last recap,
	// omitted when there is none. Both texts are previews (see Preview).
	LastPrompt *PromptPreview `json:"lastPrompt,omitempty"`
	Recap      *RecapPreview  `json:"recap,omitempty"`
	// PRs are the pull requests the session created or linked (Digest.PRs).
	PRs []model.PRLink `json:"prs,omitempty"`
	// Repo is the repository the session counts under; Beads the beads it worked on, most
	// spent on first (catalog.SessionPlaces). Both omitted when unknown.
	Repo     *catalog.RepoRef `json:"repo,omitempty"`
	Checkout string           `json:"checkout,omitempty"`
	Remote   string           `json:"remote,omitempty"`
	Beads    []BeadBrief      `json:"beads,omitempty"`
	Cost     CostBrief        `json:"cost"`
	Lineage  LineageBrief     `json:"lineage"`
}

// BeadBrief names a bead a session worked on.
type BeadBrief struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
	Root   string `json:"root"`
}

// PromptPreview is the last human prompt of a session. Text is shortened (see Preview);
// the whole text is Digest.Turns[Turn].UserText in the detail.
type PromptPreview struct {
	Turn      int       `json:"turn"`
	At        time.Time `json:"at,omitzero"`
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated"`
}

// RecapPreview is the last recap of a session, shortened like PromptPreview.
type RecapPreview struct {
	At        time.Time `json:"at,omitzero"`
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated"`
}

// SessionList is the body of GET /api/sessions.
type SessionList struct {
	Sessions []SessionSummary `json:"sessions"`
	// Total is the number of sessions matching the filters, over all pages.
	Total int `json:"total"`
	// NextCursor is set when more sessions follow; pass it as ?cursor=.
	NextCursor string `json:"nextCursor,omitempty"`
	// Scripted holds the aggregate lines of scripted runs (per project and day). It is
	// filled on the first page only (no cursor).
	Scripted []catalog.ScriptedLine `json:"scripted"`
}

// TreeSummary is one tree of linked sessions in GET /api/sessions?by=tree.
type TreeSummary struct {
	Root model.SessionKey `json:"root"`
	// Open is the member to resume: the newest leaf.
	Open           model.SessionKey `json:"open"`
	LastActivityAt time.Time        `json:"lastActivityAt,omitzero"`
	// BestUSD is the sum of the members' best costs.
	BestUSD float64 `json:"bestUSD"`
	// Sessions are all members in tree order, matching the filters or not.
	Sessions []SessionSummary `json:"sessions"`
}

// TreeList is the body of GET /api/sessions?by=tree.
type TreeList struct {
	Trees []TreeSummary `json:"trees"`
	// Total is the number of trees with a member matching the filters, over all pages;
	// Sessions the number of sessions in those trees.
	Total    int `json:"total"`
	Sessions int `json:"sessions"`
	// NextCursor is set when more trees follow; pass it as ?cursor= together with by=tree.
	NextCursor string                 `json:"nextCursor,omitempty"`
	Scripted   []catalog.ScriptedLine `json:"scripted"`
}

// ProjectSummary is one project of GET /api/projects. Cost is the sum of the best costs of
// its sessions plus its scripted runs.
type ProjectSummary struct {
	// Harness and ProjectKey are those of the project's first harness in name order; a
	// directory used by several harnesses is one project, and Harnesses lists them all.
	Harness        string        `json:"harness"`
	ProjectKey     string        `json:"projectKey"`
	Harnesses      []string      `json:"harnesses"`
	Project        string        `json:"project"`
	Sessions       int           `json:"sessions"`              // interactive and background
	ScriptedRuns   int           `json:"scriptedRuns"`          // counted, never listed
	RefusedRuns    int           `json:"refusedRuns,omitempty"` // of ScriptedRuns, those refused at a usage limit
	LastActivityAt time.Time     `json:"lastActivityAt,omitzero"`
	Cost           catalog.Money `json:"cost"`
	// UnknownSessions counts the sessions whose cost is unknown (flag unknown); a project in
	// which every session is unknown shows a dash, not $0.
	UnknownSessions int `json:"unknownSessions,omitempty"`
	// UnpricedMessages (over the sessions whose cost is a lower bound) and UnrecordedAgents (agent
	// runs that left no record of their spend) make Cost.TotalUSD "at least". Omitted when 0.
	UnpricedMessages int `json:"unpricedMessages,omitempty"`
	UnrecordedAgents int `json:"unrecordedAgents,omitempty"`
}

// RepoList is the body of GET /api/repos: the repositories sessions count under, most
// recently active first, then the group of sessions in none (empty repo).
type RepoList struct {
	Repos []catalog.RepoGroup `json:"repos"`
}

// GroupList is the body of GET /api/groups.
type GroupList struct {
	Groups []catalog.Group `json:"groups"`
}

// Overview is the body of GET /api/overview (experimental): what each session carried and launched
// in each slot of a range. See catalog.Overview; its lanes carry the session's name and previews
// besides.
type Overview struct {
	catalog.Overview
	Lanes []OverviewLane `json:"lanes"`
}

// OverviewLane is a catalog lane with what the table shows beside the graph: the session's
// user-given name and its latest recap, first prompt and last prompt, built as on /api/sessions.
type OverviewLane struct {
	catalog.OverviewLane
	Name        string         `json:"name,omitempty"`
	Recap       *RecapPreview  `json:"recap,omitempty"`
	FirstPrompt *PromptPreview `json:"firstPrompt,omitempty"`
	LastPrompt  *PromptPreview `json:"lastPrompt,omitempty"`
}

// BeadList is the body of GET /api/beads: the bead prefixes sessions worked on, the one with
// the most recently active session first, and the bead families, most recently worked on
// first (both narrowed to one repository with ?repo=). Databases is how many bead databases
// Merlin knows.
type BeadList struct {
	Prefixes  []catalog.PrefixGroup `json:"prefixes"`
	Families  []catalog.FamilyGroup `json:"families"`
	Databases int                   `json:"databases"`
}

// ProjectList is the body of GET /api/projects, most recently active first.
type ProjectList struct {
	Projects []ProjectSummary `json:"projects"`
}

// SessionLineage is the lineage facts of one session in full.
type SessionLineage struct {
	Parent   *catalog.Link    `json:"parent,omitempty"`
	Children []catalog.Link   `json:"children"`
	Root     model.SessionKey `json:"root"`
	Leaf     bool             `json:"leaf"`
	// InheritedTurns are the indexes of the turns copied from the parent, ascending.
	InheritedTurns []int `json:"inheritedTurns"`
	FirstOwnTurn   int   `json:"firstOwnTurn"`
}

// FamilyMember is one session of a family, in tree order.
type FamilyMember struct {
	Key            model.SessionKey  `json:"key"`
	Title          string            `json:"title,omitempty"`
	Kind           model.SessionKind `json:"kind"`
	StartedAt      time.Time         `json:"startedAt,omitzero"`
	LastActivityAt time.Time         `json:"lastActivityAt,omitzero"`
	State          catalog.State     `json:"state"`
	Parent         *model.SessionKey `json:"parent,omitempty"`
	Leaf           bool              `json:"leaf"`
	Turns          int               `json:"turns"`
	BestUSD        float64           `json:"bestUSD"`
	// LowerBound, UnpricedMessages and UnrecordedAgents are catalog.SessionCost's: when set,
	// BestUSD is "at least".
	LowerBound       bool `json:"lowerBound,omitempty"`
	UnpricedMessages int  `json:"unpricedMessages,omitempty"`
	UnrecordedAgents int  `json:"unrecordedAgents,omitempty"`
}

// SessionFamily is the tree of linked sessions a session belongs to. Leaves are the
// members nobody continues from, newest first: the candidates to resume.
type SessionFamily struct {
	Root    model.SessionKey   `json:"root"`
	Members []FamilyMember     `json:"members"`
	Leaves  []model.SessionKey `json:"leaves"`
}

// SessionDetail is the body of GET /api/sessions/{harness}/{id}: the digest together with
// what the catalog derives from it. Digest.Messages is empty unless ?messages=1;
// MessageCount is always the real number.
type SessionDetail struct {
	Summary      SessionSummary      `json:"summary"`
	Cost         catalog.SessionCost `json:"cost"`
	Lineage      SessionLineage      `json:"lineage"`
	Family       SessionFamily       `json:"family"`
	MessageCount int                 `json:"messageCount"`
	// Places is where the session worked: its repositories, branches and beads, with the
	// share of its best cost spent on each branch and bead.
	Places catalog.SessionPlaces `json:"places"`
	Digest *model.SessionDigest  `json:"digest"`
}

// SearchResult is the body of GET /api/search.
type SearchResult struct {
	Query string        `json:"query"`
	Hits  []catalog.Hit `json:"hits"`
	// Truncated: more hits exist than limit allowed.
	Truncated bool `json:"truncated"`
}

// CostRow is one line of a cost table. Key is the project, day (local date), model, kind
// or session id; Label names it where the key is not enough (a session's title). Flag is
// set for by=session rows.
type CostRow struct {
	Key      string           `json:"key"`
	Label    string           `json:"label,omitempty"`
	Sessions int              `json:"sessions"`
	Flag     catalog.CostFlag `json:"flag,omitempty"`
	// LowerBound, TruncatedMessages and UnpricedMessages are the session's
	// (catalog.SessionCost), on by=session rows only.
	LowerBound        bool `json:"lowerBound,omitempty"`
	TruncatedMessages int  `json:"truncatedMessages,omitempty"`
	UnpricedMessages  int  `json:"unpricedMessages,omitempty"`
	// UnrecordedAgents counts the agent runs that left no record of their spend: the session's
	// on by=session rows, the sum over the sessions behind the row otherwise. Omitted when 0.
	UnrecordedAgents int `json:"unrecordedAgents,omitempty"`
	// Harness, Project and LastActivityAt are set for by=session rows (a scripted row has
	// only Project), so that a row can be shown and linked without a second request.
	Harness        string    `json:"harness,omitempty"`
	Project        string    `json:"project,omitempty"`
	LastActivityAt time.Time `json:"lastActivityAt,omitzero"`
	catalog.Money
	// Split is the row broken down by the split parameter, largest first; its parts add
	// up to the row. Absent without split.
	Split []CostPart `json:"split,omitempty"`
}

// CostPart is one part of a split cost row. Key is a project, model or kind.
type CostPart struct {
	Key string `json:"key"`
	catalog.Money
}

// CostBacking counts the sessions in a cost table by how their cost is backed.
type CostBacking struct {
	Exact     int `json:"exact"`
	Partial   int `json:"partial"`
	Estimated int `json:"estimated"`
	// Recorded counts sessions with no reported window whose priced messages all carry the
	// harness's own per-call figure (Pi).
	Recorded int `json:"recorded,omitempty"`
	// Billed counts the sessions whose priced messages are all the provider's own charge.
	Billed int `json:"billed,omitempty"`
	// Unknown counts sessions with work but no billed message: their cost is unknown, not 0.
	Unknown      int `json:"unknown,omitempty"`
	ScriptedRuns int `json:"scriptedRuns"`
	// RefusedRuns is how many of ScriptedRuns were refused at a usage limit and did nothing else.
	RefusedRuns int `json:"refusedRuns,omitempty"`
	// LowerBound counts the sessions, of any flag, whose best cost is a lower bound.
	LowerBound int `json:"lowerBound,omitempty"`
	// UnrecordedAgents counts the agent runs, across those sessions, that left no record of
	// their spend: the total is at least what it says.
	UnrecordedAgents int `json:"unrecordedAgents,omitempty"`
}

// CostTable is the body of GET /api/cost.
type CostTable struct {
	By      string        `json:"by"`
	Split   string        `json:"split,omitempty"`
	Project string        `json:"project,omitempty"`
	Since   *time.Time    `json:"since,omitempty"`
	Until   *time.Time    `json:"until,omitempty"`
	Rows    []CostRow     `json:"rows"`
	Total   catalog.Money `json:"total"`
	// Sessions is the number of sessions behind Total (scripted runs included).
	Sessions int         `json:"sessions"`
	Backing  CostBacking `json:"backing"`
	// Unpriced lists the models with no price among those sessions, by model name: Merlin does
	// not count what they cost, so the totals are lower bounds. UncountedUSD is what Claude
	// Code reported for the model. Omitted when every model has a price.
	Unpriced []catalog.UnpricedModel `json:"unpriced,omitempty"`
	// Truncated: Rows was cut to limit (Total still covers every row).
	Truncated bool `json:"truncated,omitempty"`
}

// SSE event names and payloads (GET /api/events).
const (
	EventSessionUpdated = "session-updated"
	EventSessionMissing = "session-missing"
	EventScanProgress   = "scan-progress"
	EventSessionState   = "session-state"
	EventHello          = "hello"
	EventUpdate         = "update"
)

// SessionStateEvent is the data of a session-state event: a listed session changed
// between busy, idle, recent and ended.
type SessionStateEvent struct {
	Key      model.SessionKey `json:"key"`
	State    catalog.State    `json:"state"`
	Previous catalog.State    `json:"previous"`
}

// SessionUpdatedEvent is the data of a session-updated event.
type SessionUpdatedEvent struct {
	Key     model.SessionKey `json:"key"`
	Session SessionSummary   `json:"session"`
}

// SessionMissingEvent is the data of a session-missing event: the session's files are gone.
type SessionMissingEvent struct {
	Key model.SessionKey `json:"key"`
}

// Hello is the data of a hello event: the first event of every stream, sent when the
// daemon was given a version.
type Hello struct {
	Version string `json:"version"`
}

// UpdateEvent is the data of an update event: a newer release than the daemon's own exists
// and is not installed. An empty Version means there is nothing to report (any more).
// State is one of "available", "downloading", "ready" (downloaded and checked, installing is
// instant), "installing", "blocked" and "manual" (this daemon cannot install by itself, as on
// Windows: Reason says what to run); it is empty when Version is. Reason says why it is
// blocked, and, for "available", why the last download failed.
type UpdateEvent struct {
	Version string `json:"version"`
	State   string `json:"state,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// EngageRequest is the body of POST /api/moments/engage.
type EngageRequest struct {
	Moment string `json:"moment"`
	Action string `json:"action"` // "open" or "copy"
}

// EngageResponse echoes what was recorded.
type EngageResponse struct {
	Moment string `json:"moment"`
	Action string `json:"action"`
}

// UpgradeRequest is the body of POST /api/upgrade.
type UpgradeRequest struct {
	Version string `json:"version"`
}

// UpgradeResponse is the body of a successful POST /api/upgrade: the new binary is in place
// and the daemon is restarting into it.
type UpgradeResponse struct {
	Version    string `json:"version"`
	Restarting bool   `json:"restarting"`
}

// ScanProgress is the data of a scan-progress event: how far indexing is. Pending is the
// number of sessions queued or being built; the other counters are those of the current
// accounting period, which lasts until the queue has drained (rescans while a backlog is built
// extend it, so no counter moves backwards). Queued is how many sessions the period has put in
// the queue and Done how many of them are finished: Done/Queued is the progress bar.
type ScanProgress struct {
	Pending   int `json:"pending"`
	Queued    int `json:"queued"`
	Done      int `json:"done"`
	Seen      int `json:"seen"`
	Processed int `json:"processed"`
	Unchanged int `json:"unchanged"`
	Failed    int `json:"failed"`
	Missing   int `json:"missing"`
}
