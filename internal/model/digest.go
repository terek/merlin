package model

import "time"

// SessionKey identifies a session across harnesses.
type SessionKey struct {
	Harness string `json:"harness"`
	ID      string `json:"id"`
}

// String returns "harness/id".
func (k SessionKey) String() string { return k.Harness + "/" + k.ID }

// SourceFile is one file a digest was built from. The set of SourceFiles is the
// fingerprint: if any file's size or mtime differs, the digest is stale.
type SourceFile struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	MtimeNs int64  `json:"mtimeNs"`
}

// SessionDigest is the stored summary of one session: one JSON file per session.
type SessionDigest struct {
	SchemaVersion int `json:"schemaVersion"`
	ParserVersion int `json:"parserVersion"`
	// PricesVersion is the fingerprint of the price table the dollars were computed with
	// (pricing.Table.Version). Absent on digests written before it existed and on error stubs.
	PricesVersion string `json:"pricesVersion,omitempty"`

	Source        []SourceFile `json:"source"`
	SourceMissing bool         `json:"sourceMissing,omitempty"`
	// Error is set on a stub written when building the digest failed. A stub carries
	// Source so the session is retried only when its files change.
	Error string `json:"error,omitempty"`

	Harness    string `json:"harness"`           // "claude", "codex"
	ID         string `json:"id"`                // session id, unique within the harness
	ProjectKey string `json:"projectKey"`        // the harness's storage key for the project
	Project    string `json:"project"`           // directory the session started in
	Account    string `json:"account,omitempty"` // opaque harness account key

	Cwd             string   `json:"cwd,omitempty"`
	Cwds            []string `json:"cwds,omitempty"`
	GitBranches     []string `json:"gitBranches,omitempty"`
	HarnessVersions []string `json:"harnessVersions,omitempty"`

	Kind           SessionKind `json:"kind"`
	Title          string      `json:"title,omitempty"`
	Name           string      `json:"name,omitempty"`
	Slug           string      `json:"slug,omitempty"`
	StartedAt      time.Time   `json:"startedAt,omitzero"`
	LastActivityAt time.Time   `json:"lastActivityAt,omitzero"`
	EndState       EndState    `json:"endState,omitempty"`

	Recaps   []Recap   `json:"recaps,omitempty"`
	PRs      []PRLink  `json:"prs,omitempty"`
	Lineage  Lineage   `json:"lineage"`
	Stats    Stats     `json:"stats"`
	Cost     Cost      `json:"cost"`
	Reported *Reported `json:"reported,omitempty"`

	Compactions []Compaction  `json:"compactions,omitempty"`
	Turns       []Turn        `json:"turns,omitempty"`
	Agents      []Agent       `json:"agents,omitempty"`
	Workflows   []WorkflowRun `json:"workflows,omitempty"`
	// Jobs are the background commands and monitors agents started, ordered by start time,
	// then id.
	Jobs     []Job     `json:"jobs,omitempty"`
	Messages []Message `json:"messages,omitempty"`
	// Beads are the bd (beads issue tracker) calls of the session and its agents that name a
	// bead, ordered by time, then tool call, then position in the command.
	Beads []BeadEvent `json:"beads,omitempty"`
	// SpawnedSessions are the commands of the session's tools that start another session of a
	// harness by themselves (a bash call running a child Pi that keeps its own session file),
	// ordered by time, then tool call. The catalog matches them to the sessions they started.
	SpawnedSessions []SessionSpawn `json:"spawnedSessions,omitempty"`
	// Limits are what the harness wrote about the subscription's usage limits (windows used,
	// calls refused), ordered by time, then limit, then window length.
	Limits []LimitReading `json:"limits,omitempty"`

	Diagnostics Diagnostics `json:"diagnostics"`
}

// SessionSpawn is a tool call that started a session of another harness (or the same one) that
// records itself. Nothing in either file names the other session: the catalog finds the child by
// where and when it started and by its first prompt.
type SessionSpawn struct {
	ToolUseID string `json:"toolUseId,omitempty"`
	// Turn is the main agent's turn the call was made in; AgentID the agent, when the call was
	// made inside a subagent's messages.
	Turn    *int   `json:"turn,omitempty"`
	AgentID string `json:"agentId,omitempty"`
	// At is when the call was made; EndedAt when its result came back (zero when it never did).
	At      time.Time `json:"at,omitzero"`
	EndedAt time.Time `json:"endedAt,omitzero"`
	// Dir is the working directory the command ran in.
	Dir string `json:"dir,omitempty"`
	// Prompts are the prompt arguments of the command, unquoted: the child's first user message
	// is one of them.
	Prompts []string `json:"prompts,omitempty"`
	// Harness is the harness the child is expected in.
	Harness string `json:"harness"`
}

// BeadEvent is one bd call that names a bead. Turn, AgentID and AgentTurn are as on Message.
// MessageID is the API message that made the call: a copy of the call in copied history keeps
// it, so the catalog dedupes events by message ownership the way it dedupes cost.
type BeadEvent struct {
	At        time.Time `json:"at"`
	Turn      *int      `json:"turn,omitempty"`
	AgentID   string    `json:"agentId,omitempty"` // empty = main agent
	AgentTurn *int      `json:"agentTurn,omitempty"`
	MessageID string    `json:"messageId,omitempty"`
	ToolUseID string    `json:"toolUseId,omitempty"`

	Op BeadOp `json:"op"`
	// IDs are the beads the call names: for dep, [issue, dependsOn]; for create, the new bead
	// when the output names it.
	IDs     []string `json:"ids,omitempty"`
	Status  string   `json:"status,omitempty"`  // the status it sets
	Parent  string   `json:"parent,omitempty"`  // create --parent
	DepType string   `json:"depType,omitempty"` // dep: blocks, parent-child, …
	Title   string   `json:"title,omitempty"`
	Reason  string   `json:"reason,omitempty"` // close reason, whole, when the call or output gives it
	// Type is the issue type of a create (-t/--type): task, bug, epic, …
	Type string `json:"type,omitempty"`
	// Priority is create -p/--priority, 0–4 (P0–P4 accepted); nil when absent or not that.
	Priority *int `json:"priority,omitempty"`
	// Deps are create --deps as written, "type:id,…". A bare id, depends-on:id and blocked-by:id
	// are type blocks (the new bead depends on id); blocks:id reverses the direction and is
	// recorded as type blocked-by; any other type is kept as written.
	Deps []BeadDepRef `json:"deps,omitempty"`
	// OutputOnly marks an event no bd call in the script names: only a ✓ line of the output does.
	OutputOnly bool `json:"outputOnly,omitempty"`
	// Seen are the beads as the call's JSON output printed them (show, list, ready, create,
	// update with --json, unpiped).
	Seen []BeadSeen `json:"seen,omitempty"`
	// Cwd is the directory the call ran in: a cd earlier in the command, else the harness's
	// working directory for the call.
	Cwd     string      `json:"cwd,omitempty"`
	Outcome BeadOutcome `json:"outcome"`
}

// BeadDepRef is one dependency named by create --deps: the bead ID and how the new bead relates.
type BeadDepRef struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// BeadSeen is a bead as bd's JSON output printed it.
type BeadSeen struct {
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	Type     string `json:"type,omitempty"`
	Status   string `json:"status,omitempty"`
	Priority *int   `json:"priority,omitempty"`
	Parent   string `json:"parent,omitempty"`
}

// Key returns the session's (harness, id) key.
func (d *SessionDigest) Key() SessionKey { return SessionKey{Harness: d.Harness, ID: d.ID} }

// Recap is a harness-written "where things stand" note.
type Recap struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// PRLink is a pull request the session created or linked. At is when it was first linked.
type PRLink struct {
	At         time.Time `json:"at,omitzero"`
	Number     int64     `json:"number,omitempty"`
	URL        string    `json:"url"`
	Repository string    `json:"repository,omitempty"`
}

// ForkRef names the point in another session that this session was forked from.
type ForkRef struct {
	SessionID   string `json:"sessionId"`
	MessageUUID string `json:"messageUuid"`
}

// Lineage holds explicit markers only. The full picture is worked out by the catalog.
type Lineage struct {
	ForkedFrom    *ForkRef `json:"forkedFrom,omitempty"`
	InheritedFrom []string `json:"inheritedFrom,omitempty"` // session ids that records were copied from
}

// Stats are whole-session counters.
type Stats struct {
	HumanTurns        int64            `json:"humanTurns"`
	Turns             int64            `json:"turns"`
	AssistantMessages int64            `json:"assistantMessages"`
	ToolCalls         int64            `json:"toolCalls"`
	ToolsByName       map[string]int64 `json:"toolsByName,omitempty"`
	LinesAdded        int64            `json:"linesAdded,omitempty"`
	LinesRemoved      int64            `json:"linesRemoved,omitempty"`
}

// ReportedModel is the harness's own per-model usage figure. CacheCreation is not split
// by lifetime because the harness does not split it.
type ReportedModel struct {
	InputTokens         int64   `json:"inputTokens,omitempty"`
	OutputTokens        int64   `json:"outputTokens,omitempty"`
	ThinkingTokens      int64   `json:"thinkingTokens,omitempty"`
	CacheReadTokens     int64   `json:"cacheReadTokens,omitempty"`
	CacheCreationTokens int64   `json:"cacheCreationTokens,omitempty"`
	WebSearchRequests   int64   `json:"webSearchRequests,omitempty"`
	USD                 float64 `json:"usd"`
	// UncountedUSD is the part of USD that Merlin does not count: all of it for a model
	// Merlin has no price for (Unpriced), and for a model priced only in config.json the
	// difference between USD and the reported tokens at the user's price. A model in the
	// built-in table has none: its rate difference stays in ReportedWindow.RateDiffUSD.
	UncountedUSD float64 `json:"uncountedUSD,omitempty"`
	// Unpriced: Merlin has no price for the model, in the built-in table or config.json.
	Unpriced bool `json:"unpriced,omitempty"`
}

// ReportedWindow is one stretch of the session that the harness reported a cost for. The
// harness keeps a running total per process run; a window is one such run, from the
// moment its counter started to the last time the counter was written down. Spending
// outside every window (before the first, between two, after the last) was not reported.
type ReportedWindow struct {
	From     time.Time                `json:"from"`
	To       time.Time                `json:"to"`
	TotalUSD float64                  `json:"totalUSD"`
	ByModel  map[string]ReportedModel `json:"byModel,omitempty"`
	// RateDiffUSD is TotalUSD minus the reported tokens priced with Merlin's table (the
	// models of its built-in table only; for others see UncountedUSD): spend the harness charged at other rates than Merlin's, not calls
	// missing from the transcript. Negative when the harness charged less.
	RateDiffUSD float64 `json:"rateDiffUSD,omitempty"`
	// UncountedUSD sums the UncountedUSD of ByModel: reported spend Merlin leaves out of the
	// session's cost. The counted part of the window is TotalUSD - UncountedUSD.
	UncountedUSD float64 `json:"uncountedUSD,omitempty"`
}

// Reported is the cost the harness itself reported. It is never blended with Cost: it
// covers only the Windows, and inside them it includes calls that leave no trace in the
// transcript. TotalUSD, UncountedUSD and ByModel are the sums over Windows.
type Reported struct {
	TotalUSD     float64                  `json:"totalUSD"`
	UncountedUSD float64                  `json:"uncountedUSD,omitempty"`
	ByModel      map[string]ReportedModel `json:"byModel,omitempty"`
	Windows      []ReportedWindow         `json:"windows,omitempty"`
}

// Compaction is one context compaction. PostTokens and DurationMs are zero when the
// harness did not record them.
type Compaction struct {
	At         time.Time         `json:"at"`
	Turn       int               `json:"turn"` // index of the last turn started before it; -1 if none
	Trigger    CompactionTrigger `json:"trigger,omitempty"`
	PreTokens  int64             `json:"preTokens,omitempty"`
	PostTokens int64             `json:"postTokens,omitempty"`
	DurationMs int64             `json:"durationMs,omitempty"`
	Summary    string            `json:"summary,omitempty"` // whole
	// Boilerplate marks the parts of Summary that the harness writes into every summary
	// (fixed sentences around the real text). Search skips them; the summary stays whole.
	Boilerplate []TextSpan `json:"boilerplate,omitempty"`
	// Call is what the call that wrote the summary cost: an estimate, for a harness that does
	// not record that call (Claude Code), or the recorded call itself when MessageID is set
	// (Codex). Absent when the context size or the model's price is unknown.
	Call *CompactionCall `json:"call,omitempty"`
	// MessageID is the billed message of the call that wrote the summary, for a harness that
	// records it (Codex). That message is in Messages and in the totals like any other.
	MessageID string `json:"messageId,omitempty"`
}

// CompactionCall is the cost of a compaction's API call: the whole context as input, the
// summary as output. An estimate is never part of a recomputed total; a recorded call
// (Compaction.MessageID set) is, as its message. Cold means the context was read again at
// full price instead of from the cache: estimated from the idle time and the cache
// lifetime, or seen in the recorded call's cached tokens.
type CompactionCall struct {
	Model string `json:"model"`
	// IdleMs is the time since the main agent's previous API call.
	IdleMs int64      `json:"idleMs"`
	Cache  CacheState `json:"cache"`
	// Billing is how the context was charged, which follows from Cache and the harness
	// version.
	Billing      CallBilling `json:"billing"`
	InputTokens  int64       `json:"inputTokens"`  // the context size before the compaction
	OutputTokens int64       `json:"outputTokens"` // from the summary's length
	USD          float64     `json:"usd"`
	// WarmUSD is what the same call would have cost had the cache been warm.
	WarmUSD float64 `json:"warmUSD"`
}

// TextSpan is a stretch of a text: UTF-8 byte offsets, From inclusive and To exclusive.
type TextSpan struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// Turn is one prompt and everything the main agent did in answer to it.
type Turn struct {
	Index     int    `json:"index"`
	Epoch     int    `json:"epoch"` // compaction epoch: number of compactions before this turn
	UUID      string `json:"uuid,omitempty"`
	Abandoned bool   `json:"abandoned,omitempty"`

	StartedAt  time.Time  `json:"startedAt,omitzero"`
	EndedAt    time.Time  `json:"endedAt,omitzero"`
	DurationMs int64      `json:"durationMs,omitempty"`
	Origin     TurnOrigin `json:"origin"`
	// GitBranch is the git branch the session was on when the turn started.
	GitBranch string `json:"gitBranch,omitempty"`

	// UserText is the prompt as its author wrote it. A prompt a machine delivered is taken
	// apart into Inbox, and UserText keeps only what was not recognised (normally nothing).
	UserText string `json:"userText"`
	// Inbox holds the messages a machine delivered as this prompt, in order.
	Inbox []InboxMessage `json:"inbox,omitempty"`
	// Queued holds the prompts that arrived while the turn was running, in order. They
	// start no turn of their own.
	Queued      []QueuedPrompt `json:"queued,omitempty"`
	Images      int            `json:"images,omitempty"`
	Command     string         `json:"command,omitempty"`
	FinalText   string         `json:"finalText,omitempty"`
	Interrupted bool           `json:"interrupted,omitempty"`

	AssistantMessages int64            `json:"assistantMessages"`
	ToolCalls         int64            `json:"toolCalls"`
	ToolsByName       map[string]int64 `json:"toolsByName,omitempty"`
	FilesTouched      []string         `json:"filesTouched,omitempty"`
	ContextTokens     int64            `json:"contextTokens,omitempty"`
	// ShellOutputBytes is the size of the results of the turn's shell calls (Claude Code's
	// Bash), in bytes of text. Zero for harnesses that do not report it.
	ShellOutputBytes int64 `json:"shellOutputBytes,omitempty"`
	// ShellCompressed counts the shell calls of the turn that a PreToolUse hook rewrote to run
	// through a shell-output compressor (rtk), as the hook's own record in the transcript says.
	ShellCompressed int64 `json:"shellCompressed,omitempty"`

	Cost           Cost     `json:"cost"`
	CostWithAgents float64  `json:"costWithAgents"`
	Spawned        []string `json:"spawned,omitempty"` // agent ids
	// WorkDirs is where the turn edited files and ran commands, sorted by directory.
	WorkDirs []WorkDir `json:"workDirs,omitempty"`
}

// WorkDir counts the tool calls of a turn (or agent turn) that worked in one absolute
// directory: calls that edit a file in it (Edits) and shell calls that run in it (Commands). A
// call counts once, whether or not it succeeded. Reads do not count.
type WorkDir struct {
	Dir      string `json:"dir"`
	Edits    int64  `json:"edits,omitempty"`
	Commands int64  `json:"commands,omitempty"`
}

// QueuedPrompt is a prompt that arrived while a turn was running: a message the user typed
// without waiting, or one a machine delivered. The agent reads it in the middle of the
// turn; it starts no turn.
type QueuedPrompt struct {
	At     time.Time  `json:"at"`
	Origin TurnOrigin `json:"origin"`
	// Text is the prompt as its author wrote it; for a delivered prompt, what was not
	// recognised as a message (normally nothing), as in Turn.UserText.
	Text  string         `json:"text,omitempty"`
	Inbox []InboxMessage `json:"inbox,omitempty"`
}

// InboxMessage is one message an agent received that nobody typed: a teammate's message, a
// teammate going idle, a background task reporting, a task being assigned. A turn started by
// such a delivery lists them in Turn.Inbox; an agent's later ones are in Agent.Inbox.
type InboxMessage struct {
	At   time.Time `json:"at"`
	Kind InboxKind `json:"kind"`
	// From is the sender's name as the harness gives it (a teammate's name, "team-lead").
	From string `json:"from,omitempty"`
	// AgentID is the agent of this session that sent the message or that it is about,
	// when one could be identified.
	AgentID string `json:"agentId,omitempty"`
	// TaskID is the harness's id of the task the message is about (kinds task, assignment).
	TaskID string `json:"taskId,omitempty"`
	// Status is the state reported: for idle why the teammate stopped (available, failed),
	// for task how it ended (completed, failed, killed). Empty when none was given.
	Status  string `json:"status,omitempty"`
	Summary string `json:"summary,omitempty"`
	Text    string `json:"text,omitempty"`
	// Encrypted: the harness keeps the text only encrypted (Codex, between agents), so Text
	// is empty.
	Encrypted bool `json:"encrypted,omitempty"`
	// Error is the failure the sender reported, when it stopped because of one.
	Error string `json:"error,omitempty"`
}

// Agent is a sub-agent of the session. The list is flat; the tree is ParentAgentID.
type Agent struct {
	ID          string    `json:"id"`
	Kind        AgentKind `json:"kind"`
	Name        string    `json:"name,omitempty"`
	Nickname    string    `json:"nickname,omitempty"` // the harness's cosmetic name for an agent that is named by its task (Codex)
	AgentType   string    `json:"agentType,omitempty"`
	Description string    `json:"description,omitempty"`
	Model       string    `json:"model,omitempty"`

	// InheritsContext: the agent started with a copy of its parent's conversation rather than
	// with only its prompt.
	InheritsContext bool `json:"inheritsContext,omitempty"`
	// Addressable: the agent could be sent more work after its launch (a teammate), or was
	// (another agent or the user sent it a message or a task).
	Addressable bool `json:"addressable,omitempty"`

	ParentAgentID  *string `json:"parentAgentId"` // null = spawned by the main agent
	SpawnToolUseID string  `json:"spawnToolUseId,omitempty"`
	SpawnTurn      *int    `json:"spawnTurn,omitempty"`
	Depth          int     `json:"depth"`
	Background     bool    `json:"background,omitempty"`
	Linkage        Linkage `json:"linkage"`
	// RunID is the workflow run the agent belongs to (kind workflow), and Phase the phase of
	// the run its script put it in.
	RunID string `json:"runId,omitempty"`
	Phase string `json:"phase,omitempty"`

	StartedAt time.Time   `json:"startedAt,omitzero"`
	EndedAt   time.Time   `json:"endedAt,omitzero"`
	Status    AgentStatus `json:"status"`

	Prompt string `json:"prompt,omitempty"`
	// PromptEncrypted: the harness keeps the prompt only encrypted (Codex), so Prompt is empty.
	PromptEncrypted bool           `json:"promptEncrypted,omitempty"`
	FinalText       string         `json:"finalText,omitempty"`
	Inbox           []InboxMessage `json:"inbox,omitempty"`

	AssistantMessages int64            `json:"assistantMessages"`
	ToolCalls         int64            `json:"toolCalls"`
	ToolsByName       map[string]int64 `json:"toolsByName,omitempty"`
	Compactions       []Compaction     `json:"compactions,omitempty"`
	// Turns are the agent's stretches of work in order: the task it was started with, then
	// each message or task that set it working again.
	Turns []AgentTurn `json:"turns,omitempty"`

	// Unrecorded: the agent ran, but its harness kept no record of its calls (a child process
	// started with no session file), so its spend is unknown, not zero. Cost stays empty and
	// carries UnrecordedAgents instead.
	Unrecorded bool `json:"unrecorded,omitempty"`

	Cost       Cost    `json:"cost"`
	SubtreeUSD float64 `json:"subtreeUSD"` // own + descendants
}

// AgentTurn is one stretch of work of an agent: from the task or message that set it working
// to the answer it stopped with. A harness's "keep going" nudges belong to the turn they
// continue; a fork's copy of its parent's conversation is no turn of its own.
type AgentTurn struct {
	Index     int       `json:"index"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	// Origin is "spawn" for the first turn, else who authored the prompt, as in Turn.Origin.
	Origin TurnOrigin `json:"origin"`
	// Prompt is what the agent was asked: for the first turn, Agent.Prompt; later, the prompt
	// as its author wrote it (a delivered message is in Inbox instead, as in Turn.UserText).
	Prompt string `json:"prompt,omitempty"`
	// PromptEncrypted: as Agent.PromptEncrypted, for the first turn.
	PromptEncrypted bool           `json:"promptEncrypted,omitempty"`
	Inbox           []InboxMessage `json:"inbox,omitempty"`
	Queued          []QueuedPrompt `json:"queued,omitempty"`
	FinalText       string         `json:"finalText,omitempty"`
	Interrupted     bool           `json:"interrupted,omitempty"`
	// RootTurn is the main agent's turn this work belongs to: the one that set it off, when
	// the harness records that, else the one running when it started.
	RootTurn *int `json:"rootTurn,omitempty"`

	AssistantMessages int64            `json:"assistantMessages"`
	ToolCalls         int64            `json:"toolCalls"`
	ToolsByName       map[string]int64 `json:"toolsByName,omitempty"`
	Cost              Cost             `json:"cost"`
	// WorkDirs is where the agent edited files and ran commands in this turn, sorted by
	// directory. Calls of messages the agent does not own (a fork's copied history) are left out.
	WorkDirs []WorkDir `json:"workDirs,omitempty"`
}

// WorkflowRun is one run of a workflow script, launched by one tool call. Its agents are
// in the agent list with RunID set; the run is what ties them to a turn.
type WorkflowRun struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
	// TaskID is the id the run's task notification carries.
	TaskID    string `json:"taskId,omitempty"`
	ToolUseID string `json:"toolUseId,omitempty"`
	// Turn is the turn of the main agent the run was launched in; AgentID is set instead
	// when an agent launched it (Turn is then that agent's spawn turn).
	Turn      *int      `json:"turn,omitempty"`
	AgentID   string    `json:"agentId,omitempty"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	// Status is how the harness said the run ended (completed, failed, killed), or open
	// when the files hold no such notice.
	Status string  `json:"status"`
	Agents int     `json:"agents"`
	USD    float64 `json:"usd"` // its agents and everything below them
}

// Job is work an agent started that runs without the model: a background shell command or a
// monitor. A background sub-agent is an Agent and a workflow run a WorkflowRun, not a Job.
type Job struct {
	ID          string  `json:"id"`                    // the harness's id: Claude Code's task id, Codex's process/session id
	Kind        JobKind `json:"kind"`                  // command or monitor
	Description string  `json:"description,omitempty"` // the launching call's description, whole
	Command     string  `json:"command,omitempty"`     // the command, whole
	ToolUseID   string  `json:"toolUseId,omitempty"`   // the launching call
	// Turn is the main-agent turn it was started in; set also when an agent started it (the
	// main turn running at the time, as Message.Turn is).
	Turn *int `json:"turn,omitempty"`
	// AgentID is the agent that started it; empty = main agent. AgentTurn is that agent's turn
	// (Agent.Turns index), when an agent started it.
	AgentID   string    `json:"agentId,omitempty"`
	AgentTurn *int      `json:"agentTurn,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	// EndedAt is when it was seen to end; zero when open.
	EndedAt time.Time `json:"endedAt,omitzero"`
	// Status is completed, failed, killed, or open (no end in the files).
	Status   string `json:"status"`
	ExitCode *int   `json:"exitCode,omitempty"`
	// Returns are the moments its output came back to an agent, in time order.
	Returns []JobReturn `json:"returns,omitempty"`
}

// JobReturn is one moment a job's output came back to an agent.
type JobReturn struct {
	At  time.Time    `json:"at"`
	How JobReturnHow `json:"how"`
	// Turn is the main-agent turn it started or arrived in; AgentID the receiver when an agent
	// (empty = main agent); AgentTurn that agent's turn.
	Turn      *int   `json:"turn,omitempty"`
	AgentID   string `json:"agentId,omitempty"`
	AgentTurn *int   `json:"agentTurn,omitempty"`
	// Final: it reported the end. Status is as reported, on a final return.
	Final   bool   `json:"final,omitempty"`
	Status  string `json:"status,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// Message is one billed API message. It exists so cross-session rules (a message id is
// billed once) can be applied without re-reading transcripts.
type Message struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Model   string    `json:"model"`
	Account string    `json:"account,omitempty"`
	// AccountKnown marks an explicit account override, including an unknown account.
	AccountKnown bool   `json:"accountKnown,omitempty"`
	AgentID      string `json:"agentId,omitempty"` // empty = main agent
	Turn         *int   `json:"turn,omitempty"`
	// AgentTurn is the index of the owning agent's turn (Agent.Turns) the message belongs to.
	AgentTurn *int    `json:"agentTurn,omitempty"`
	USD       float64 `json:"usd"`
	// Truncated marks a message the harness wrote down before it finished: its output
	// token count is partial, so USD is a lower bound.
	Truncated bool `json:"truncated,omitempty"`
	// EstimatedUSD, on a truncated message, is the expected cost of the output tokens missing
	// from its count (a fixed per-message estimate at the model's prices). It is not in USD.
	EstimatedUSD float64 `json:"estimatedUSD,omitempty"`
	// Unpriced marks a message whose model the price table does not know: USD is 0 although
	// its tokens were billed.
	Unpriced bool `json:"unpriced,omitempty"`
	// Fast marks a call made in fast mode (Claude's fast speed, Codex's priority tier). The
	// prompt cache is not shared between fast and standard calls.
	Fast bool `json:"fast,omitempty"`
	// Recorded marks a message whose USD is the harness's own per-call figure (Pi writes a
	// cost on every call), not a recomputation from the token counts with Merlin's table.
	// It is the harness's catalog estimate, not an invoice, unless Billed. False when USD was
	// recomputed or the message is Unpriced.
	Recorded bool `json:"recorded,omitempty"`
	// Billed marks a Recorded message whose figure the provider reported as the amount it
	// charged for the call (Pi's usage.cost.totalFromProvider): a real charge, not an
	// estimate. Only ever set together with Recorded.
	Billed bool `json:"billed,omitempty"`
	Tokens
}

// Diagnostics counts what the parser could not interpret. Nothing here is fatal.
type Diagnostics struct {
	UnknownTypes     map[string]int64 `json:"unknownTypes,omitempty"`
	BadLines         int64            `json:"badLines,omitempty"`
	UnpricedModels   []string         `json:"unpricedModels,omitempty"`
	UnresolvedAgents int64            `json:"unresolvedAgents,omitempty"`
}
