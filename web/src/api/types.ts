// TypeScript mirror of the JSON the daemon serves: internal/server/types.go, the catalog
// types it embeds and the digest (docs/digest-schema.md). Keys are camelCase, times are RFC 3339
// strings, money is USD as a number. A field the Go side tags `omitempty` / `omitzero` is
// optional here. Lists the API always sends (`[]`, never null) are required.

// ---- keys and enums -------------------------------------------------------------------

export interface SessionKey {
  harness: string
  id: string
}

export type SessionKind = 'interactive' | 'sdk' | 'background'
export type EndState = 'clean' | 'interrupted' | 'mid-turn' | 'refused' | 'unknown'
/** Liveness: busy and idle are running; recent = not running, active in the last 10 minutes. */
export type State = 'busy' | 'idle' | 'recent' | 'ended'
/** `unknown`: work but no billed message and no reported figure; the cost is unknown, not $0. */
/** `recorded`: every figure is the harness's own per-call figure (Pi's catalog estimate); `billed`: and each one is the provider's charge. */
export type CostFlag = 'exact' | 'partial' | 'recorded' | 'billed' | 'estimated' | 'unknown'
/** `spawned`: the parent started the child through a tool (a heuristic match, nothing shared). */
export type LinkKind = 'fork' | 'continuation' | 'spawned'
export type TurnOrigin =
  | 'human'
  | 'command'
  | 'task-notification'
  | 'peer'
  | 'scheduled'
  | 'sdk'
  | 'continuation'
  /** The task an agent was started with (`AgentTurn` only). */
  | 'spawn'
/** What started an agent. 'teammate' and 'fork' come only from digests of schema 1: see lib/agent.ts agentRole. */
export type AgentKind = 'subagent' | 'teammate' | 'fork' | 'compact' | 'workflow' | 'review' | 'approval-review'
export type AgentStatus = 'completed' | 'killed' | 'open'
export type Linkage = 'meta' | 'tool-result' | 'name' | 'prompt' | 'run' | 'unresolved'
export type CompactionTrigger = 'auto' | 'manual'
export type SearchField = 'title' | 'prompt' | 'final' | 'compaction' | 'project' | 'cwd' | 'branch'

// ---- money ----------------------------------------------------------------------------

/**
 * A dollar amount split by source. totalUSD = reportedUSD + attributedUSD + recordedUSD. Recorded is
 * the harness's own per-call figure (Pi), not recomputed; billedUSD is the part of it the provider charged.
 */
export interface Money {
  totalUSD: number
  reportedUSD: number
  attributedUSD: number
  recordedUSD?: number
  billedUSD?: number
  /**
   * What Claude Code reported for a model Merlin cannot price (or beyond Merlin's own price of it): in no total,
   * so it is not part of totalUSD. Shown apart; absent when none.
   */
  uncountedUSD?: number
  /** Compaction calls in the same scope, estimated; see CompactionTally. */
  compactions?: CompactionTally
}

// ---- list shapes (internal/server) ----------------------------------------------------

export interface CostBrief {
  bestUSD: number
  flag: CostFlag
  reportedUSD: number
  uncoveredUSD: number
  overheadUSD: number
  inheritedUSD: number
  /** bestUSD is a lower bound: an unpriced message lies outside every reported window. */
  lowerBound?: boolean
  truncatedMessages?: number
  unpricedMessages?: number
  unrecordedAgents?: number
}

export interface LineageBrief {
  parent?: SessionKey
  parentKind?: LinkKind
  children: number
  root: SessionKey
  /** No session continues from this one. */
  leaf: boolean
  /** Turns copied from the parent. */
  inheritedTurns: number
  /** Index of the first turn that is not inherited; -1 when every turn is. */
  firstOwnTurn: number
}

/** A preview (at most 300 characters) of the session's last human prompt. */
export interface LastPrompt {
  turn: number
  at: string
  text: string
  truncated: boolean
}

/** A preview of a human prompt (the Overview's first and last prompt of a session). */
export type PromptPreview = LastPrompt

/** A pull request the session created or linked; `at` is its first link. */
export interface PRLink {
  at?: string
  number?: number
  url: string
  /** `owner/name`, as the harness wrote it. */
  repository?: string
}

/** The harness's own "where things stand" note, as a preview. */
export interface RecapPreview {
  at: string
  text: string
  truncated: boolean
}

export interface SessionSummary {
  key: SessionKey
  project: string
  projectKey: string
  cwd?: string
  branch?: string
  title?: string
  name?: string
  kind: SessionKind
  startedAt?: string
  lastActivityAt?: string
  endState?: EndState
  sourceMissing?: boolean
  state: State
  turns: number
  /** Sub-agents and teammates; compaction calls are not counted. */
  agents: number
  cost: CostBrief
  lineage: LineageBrief
  // Added by the API bead merlin-t8s.18.2. Read them as optional: an older daemon omits them.
  /** Turns a human typed (`turns` also counts commands, notifications, ...). Use `promptCount()`. */
  humanTurns?: number
  lastPrompt?: LastPrompt
  recap?: RecapPreview
  /** Pull requests the session created or linked, each once, oldest first. */
  prs?: PRLink[]
  /** The repository the session counts under (its start directory's, else where most work happened). */
  repo?: RepoRef
  /** The checkout it counts under (top of a working tree); none in a bare repository or outside git. */
  checkout?: string
  /** The normalised origin URL of its repository. */
  remote?: string
  /** Beads the session worked on (any bd call but show), most spent on first. */
  beads?: BeadBrief[]
}

// ---- groupings: repositories, branches, beads (docs/beads-and-repos.md §5) -------------

export interface RepoRef {
  /** The git common dir (`/home/dev/acme/.git`): the key of `repo=`. Show `name`, never the key's base. */
  repo: string
  name: string
  remote?: string
  gone?: boolean
}

export interface BeadBrief {
  id: string
  title?: string
  status?: string
  /** The root of its family (itself when it has no parent). */
  root: string
}

export interface BeadRef extends BeadBrief {
  type?: string
  parent?: string
  /** The bead database (registry key): a project id, or `prefix:<name>`. */
  database: string
  /** How the bead is known: a registry export, a session's bd call, or only as a parent. */
  source?: 'export' | 'sessions' | 'implied'
}

/** A bead one session worked on: the share of its best cost and the bd operations it ran. */
export interface BeadShare extends BeadRef {
  usd: number
  ops: string[]
}

export interface SessionPlaces {
  /** The primary values: where it counts. */
  repo?: RepoRef
  checkout?: string
  remote?: string
  /** Every checkout, repository and remote it touched, the primary ones included. */
  checkouts?: string[]
  repos?: RepoRef[]
  remotes?: string[]
  /** Branches its turns ran on, with the share of its best cost. */
  branches?: { name: string; usd: number }[]
  beads?: BeadShare[]
  /** The part of its best cost no bead accounts for. */
  noBeadUSD: number
}

export interface CheckoutGroup {
  /** The checkout's directory: the key of `checkout=`. */
  checkout: string
  name: string
  /** A linked worktree (not the main checkout). */
  worktree?: boolean
  gone?: boolean
  sessions: number
  /** Best costs of the sessions that worked in it (also what they spent elsewhere). */
  bestUSD: number
  lastActivityAt?: string
}

export interface BranchGroup {
  name: string
  sessions: number
  /** The share of those sessions' cost spent on the branch. */
  usd: number
  lastActivityAt?: string
}

/** GET /api/repos; the group of sessions in no repository has `repo: ""`. */
export interface RepoGroup extends RepoRef {
  sessions: number
  lastActivityAt?: string
  cost: Money
  checkouts?: CheckoutGroup[]
  branches?: BranchGroup[]
}

export interface RepoList {
  repos: RepoGroup[]
}

/** The location keys GET /api/groups groups by. */
export type GroupDim = 'dir' | 'checkout' | 'repo' | 'remote'

/** The bead keys GET /api/groups also groups by. */
export type BeadGroupDim = 'beadDatabase' | 'prefix' | 'family' | 'bead'

/** One value of a location key; the group with `key: ""` (none) is last. */
export interface Group {
  key: string
  /** The display name: a repository's name, a directory's base name, the remote itself. */
  name: string
  remote?: string
  gone?: boolean
  sessions: number
  lastActivityAt?: string
  cost: Money
}

export interface GroupList {
  groups: Group[]
}

export interface BeadGroup extends BeadRef {
  sessions: number
  usd: number
  /** The last bd call on it. */
  lastActivityAt?: string
}

export interface FamilyGroup {
  root: BeadRef
  /** Names a family whose root has no title: the title of its earliest member that has one. */
  hint?: string
  sessions: number
  usd: number
  lastActivityAt?: string
  /** Issues in the family, and how many are closed (the registry). */
  issues: number
  closed: number
  /** The root and the members some session worked on, in id order. */
  beads: BeadGroup[]
}

/**
 * A bead prefix (merlin for merlin-t8s.48; in practice one project's bead database) and the
 * sessions that worked on a bead of it.
 */
export interface PrefixGroup {
  prefix: string
  /** The bead database (registry key). */
  database: string
  sessions: number
  /** The share of those sessions' cost spent on its beads. */
  usd: number
  /** Their whole best cost. */
  bestUSD: number
  /** The last activity of any of them. */
  lastActivityAt?: string
  /** Its beads in the database, and how many are closed. */
  issues: number
  closed: number
  /** The families some session worked on. */
  families: number
}

/** A session that worked on a bead, with its share of the session's best cost. */
export interface BeadSession {
  harness: string
  id: string
  title?: string
  project?: string
  usd: number
  /** The bd operations it ran on the bead, in order of first use. */
  ops: string[]
}

/** One bd call on a bead. */
export interface BeadStep {
  at: string
  harness: string
  sessionId: string
  agentId?: string
  turn?: number
  agentTurn?: number
  op: string
  status?: string
  outcome: string
  title?: string
  reason?: string
}

/** GET /api/beads/{id} */
export interface BeadDetail extends BeadRef {
  priority?: number
  createdAt?: string
  closedAt?: string
  closeReason?: string
  /** The first and last bd call that named it. */
  firstSeen?: string
  lastSeen?: string
  /** The parent first, the family root last. */
  ancestors?: BeadRef[]
  children?: BeadRef[]
  /** Most expensive share first. */
  sessions?: BeadSession[]
  /** Time order across sessions and agents. */
  timeline?: BeadStep[]
}

/** GET /api/beads */
export interface BeadList {
  /** The one with the most recently active session first. Missing from a daemon before 0.5.2. */
  prefixes?: PrefixGroup[]
  families: FamilyGroup[]
  databases: number
}

export interface ScriptedLine {
  project: string
  /** Local date, 2006-01-02. */
  day: string
  count: number
  totalUSD: number
  reportedUSD: number
  attributedUSD: number
  recordedUSD?: number
  billedUSD?: number
}

export interface SessionList {
  sessions: SessionSummary[]
  /** All sessions matching the filters, over all pages. */
  total: number
  nextCursor?: string
  /** Aggregate lines of scripted runs; filled on the first page only. */
  scripted: ScriptedLine[]
}

/** One tree of linked sessions (GET /api/sessions?by=tree). */
export interface TreeSummary {
  root: SessionKey
  /** The member to resume: the newest leaf. */
  open: SessionKey
  lastActivityAt?: string
  /** Sum of the members' best costs. */
  bestUSD: number
  /** Every member in tree order (a parent before its children), matching the filters or not. */
  sessions: SessionSummary[]
}

export interface TreeList {
  trees: TreeSummary[]
  /** Trees with a member matching the filters, over all pages. */
  total: number
  /** Sessions in those trees. */
  sessions: number
  nextCursor?: string
  /** Aggregate lines of scripted runs; filled on the first page only. */
  scripted: ScriptedLine[]
}

export interface ProjectSummary {
  /** The first of `harnesses` in name order; a directory used by several harnesses is one project. */
  harness: string
  projectKey: string
  /** Absent from an older daemon: read as `[harness]`. */
  harnesses?: string[]
  project: string
  sessions: number
  scriptedRuns: number
  refusedRuns?: number
  lastActivityAt?: string
  cost: Money
  /** Sessions with cost flag unknown; absent for 0. All of them (and a zero cost) means a dash, not $0. */
  unknownSessions?: number
  /** Unpriced messages of its lower-bound sessions, and agent runs that left no record: `cost` is "at least". */
  unpricedMessages?: number
  unrecordedAgents?: number
}

export interface ProjectList {
  projects: ProjectSummary[]
}

// ---- session detail -------------------------------------------------------------------

export interface Link {
  parent: SessionKey
  child: SessionKey
  sharedMessages: number
  sharedTurns: number
  /** Index, in the parent, of the last turn the child copied; -1 if none. */
  atTurn: number
  explicit: boolean
  kind: LinkKind
}

export interface SessionLineage {
  parent?: Link
  children: Link[]
  root: SessionKey
  leaf: boolean
  /** Indexes of the turns copied from the parent, ascending. */
  inheritedTurns: number[]
  firstOwnTurn: number
}

export interface FamilyMember {
  key: SessionKey
  title?: string
  kind: SessionKind
  startedAt?: string
  lastActivityAt?: string
  state: State
  parent?: SessionKey
  leaf: boolean
  turns: number
  bestUSD: number
  /** bestUSD is "at least": see SessionCost.lowerBound, unpricedMessages, unrecordedAgents. */
  lowerBound?: boolean
  unpricedMessages?: number
  unrecordedAgents?: number
}

export interface SessionFamily {
  root: SessionKey
  /** In tree order: a parent before its children, siblings oldest first. */
  members: FamilyMember[]
  /** Members nobody continues from, newest first: the candidates to resume. */
  leaves: SessionKey[]
}

export interface ReportedModel {
  inputTokens?: number
  outputTokens?: number
  thinkingTokens?: number
  cacheReadTokens?: number
  cacheCreationTokens?: number
  webSearchRequests?: number
  usd: number
  /** The part of `usd` left out of every total (see Money.uncountedUSD). */
  uncountedUSD?: number
  /** The model has no price at all: all of `usd` is uncounted and the session's cost is a lower bound. */
  unpriced?: boolean
}

export interface ReportedWindow {
  from: string
  to: string
  totalUSD: number
  byModel?: Record<string, ReportedModel>
  /** A session's window (`SessionCost.windows`): what its own messages inside the window add up to. */
  coveredUSD?: number
  /** totalUSD - coveredUSD, not clamped: what the harness reported in the window that no message explains. */
  overheadUSD?: number
  /** Estimated output of the window's truncated messages, capped at overheadUSD: the part of it they explain. */
  estimatedUSD?: number
  /** Set when the cap applies: the share of each message's estimatedUSD that is counted. */
  estimateScale?: number
  /** The part of totalUSD that is in no total (models Merlin cannot price); overheadUSD leaves it out. */
  uncountedUSD?: number
  /** totalUSD minus the reported tokens at Merlin's prices: the harness charging other rates, not missing calls. */
  rateDiffUSD?: number
}

export interface Inherited {
  from: SessionKey
  usd: number
  messages: number
}

export interface SessionCost {
  /** reportedUSD + uncoveredUSD. The figure to show and to sum. */
  bestUSD: number
  flag: CostFlag
  reportedUSD: number
  /** Owned messages cut short in the transcript (their attributed cost is a lower bound). */
  truncatedMessages?: number
  /** Owned messages billed on a model without a price; they count $0. */
  unpricedMessages?: number
  /** Agent runs the harness kept no record of: their spend is unknown, so bestUSD is "at least". */
  unrecordedAgents?: number
  /** bestUSD is a lower bound: an unpriced message lies outside every reported window. */
  lowerBound?: boolean
  /** The session's compaction calls, estimated; see CompactionTally. */
  compactions?: CompactionTally
  /** What the harness reported for models Merlin cannot price: not in reportedUSD or bestUSD. */
  uncountedUSD?: number
  windows?: ReportedWindow[]
  /** Attributed cost of the messages this session owns, agents included. */
  ownUSD: number
  coveredUSD: number
  uncoveredUSD: number
  /** The part of uncoveredUSD that is the harness's own per-call figure (Pi), not recomputed. */
  recordedUSD?: number
  /** The part of recordedUSD the provider reported as its charge for the call. */
  billedUSD?: number
  /** reportedUSD - coveredUSD (>= 0): reported spend no transcript message explains. */
  overheadUSD: number
  /** Estimated output of truncated messages inside the windows (capped): it explains that much of overheadUSD. */
  estimatedCoveredUSD?: number
  /** Estimated output of truncated messages outside every window; in bestUSD. */
  estimatedUncoveredUSD?: number
  /** The windows' rateDiffUSD: the part of overheadUSD that is the harness charging other rates than Merlin's table. */
  rateDiffUSD?: number
  inheritedUSD: number
  inheritedFrom?: Inherited[]
  ownMessages: number
  inheritedMessages: number
}

export interface SessionDetail {
  summary: SessionSummary
  cost: SessionCost
  lineage: SessionLineage
  family: SessionFamily
  messageCount: number
  /** Absent from an older daemon. */
  places?: SessionPlaces
  digest: SessionDigest
}

// ---- digest (internal/model) ----------------------------------------------------------

export interface SourceFile {
  path: string
  size: number
  mtimeNs: number
}

export interface Recap {
  at: string
  text: string
}

export interface ForkRef {
  sessionId: string
  messageUuid: string
}

export interface DigestLineage {
  forkedFrom?: ForkRef
  inheritedFrom?: string[]
}

export interface Stats {
  humanTurns: number
  turns: number
  assistantMessages: number
  toolCalls: number
  toolsByName?: Record<string, number>
  linesAdded?: number
  linesRemoved?: number
}

/** Token counts by price class; all optional because zeros are omitted. */
export interface Tokens {
  input?: number
  output?: number
  cacheRead?: number
  cacheWrite5m?: number
  cacheWrite1h?: number
}

export interface ModelCost extends Tokens {
  usd: number
}

/** An attributed cost: recomputed from token usage with the price table. */
export interface Cost {
  usd: number
  byModel?: Record<string, ModelCost>
  /** Messages cut short in the transcript: their output tokens are a partial count, so usd is a lower bound. */
  truncatedMessages?: number
  /** Messages on a model without a price: not in usd or byModel, so usd is a lower bound. */
  unpricedMessages?: number
  /** Agent runs whose harness kept no record of their calls (see Agent.unrecorded): their spend is unknown, so usd is a lower bound. */
  unrecordedAgents?: number
}

export interface Reported {
  totalUSD: number
  byModel?: Record<string, ReportedModel>
  windows?: ReportedWindow[]
}

export interface Compaction {
  at: string
  /** Index of the last turn started before it; -1 if none. */
  turn: number
  trigger?: CompactionTrigger
  preTokens?: number
  postTokens?: number
  durationMs?: number
  summary?: string
  /** Byte ranges of the summary that are the harness's fixed wording (search skips them). */
  boilerplate?: { from: number; to: number }[]
  /** What the call that wrote the summary cost: an estimate, for a harness that does not record it. */
  call?: CompactionCall
  /** The billed message of that call, for a harness that records it (Codex); it is in the totals. */
  messageId?: string
}

/**
 * The estimated cost of a compaction's API call: the whole context as input, the summary as output.
 * Never part of a recomputed total. Cold: the main agent's previous call was older than the cache
 * lifetime, so the context was read again at full price.
 */
/**
 * A compaction's call: an estimate (Claude Code), or the recorded call when the compaction has a
 * `messageId` (Codex), whose message is in the totals.
 */
export interface CompactionCall {
  model: string
  /** Since the agent's previous API call. */
  idleMs: number
  cache: 'warm' | 'cold'
  /** How the context was charged: cache-read, input, cache-write-1h, cache-write-5m. */
  billing: string
  inputTokens: number
  outputTokens: number
  usd: number
  /** What the same call would have cost had the cache been warm. */
  warmUSD: number
}

/**
 * The estimated cost of compaction calls in a scope. A call inside a reported window is part of the
 * reported figure already (as overhead); uncoveredUSD is the part that is in no figure at all.
 */
export interface CompactionTally {
  calls: number
  cold: number
  usd: number
  /** What the calls would have cost with a warm cache every time. */
  warmUSD: number
  uncoveredUSD: number
}

export interface Turn {
  index: number
  epoch: number
  uuid?: string
  abandoned?: boolean
  startedAt?: string
  endedAt?: string
  durationMs?: number
  origin: TurnOrigin
  /**
   * The prompt as its author wrote it. For a prompt a machine delivered, only what was not
   * recognised as a message (normally nothing): the messages are in `inbox`.
   */
  userText: string
  /** The messages a machine delivered as this prompt. */
  inbox?: InboxMessage[]
  /** The prompts that arrived while the turn was running; they start no turn of their own. */
  queued?: QueuedPrompt[]
  images?: number
  command?: string
  finalText?: string
  interrupted?: boolean
  assistantMessages: number
  toolCalls: number
  toolsByName?: Record<string, number>
  filesTouched?: string[]
  contextTokens?: number
  cost: Cost
  costWithAgents: number
  /** Ids of agents spawned in this turn. */
  spawned?: string[]
}

/** A prompt that arrived while a turn was running: typed without waiting, or delivered by a machine. */
export interface QueuedPrompt {
  at: string
  origin: TurnOrigin
  /** As `Turn.userText`: what was typed, or what of a delivered prompt was not recognised. */
  text?: string
  inbox?: InboxMessage[]
}

/** One run of a workflow script, launched by one tool call. Its agents carry `runId`. */
export interface WorkflowRun {
  id: string
  name?: string
  summary?: string
  /** The id the run's task notification carries (`InboxMessage.taskId`). */
  taskId?: string
  toolUseId?: string
  /** The main agent's turn it was launched in. */
  turn?: number
  /** The agent that launched it; absent for the main agent. */
  agentId?: string
  startedAt?: string
  endedAt?: string
  /** completed, failed, killed as the harness said, or open. */
  status: string
  agents: number
  /** Attributed cost of its agents and everything below them. */
  usd: number
}

export type JobKind = 'command' | 'monitor'
export type JobReturnHow = 'woke' | 'delivered' | 'fetched'

/** One moment a job's output came back to an agent. */
export interface JobReturn {
  at: string
  /** woke: its report started a turn of the receiver; delivered: it arrived while the receiver was
   * working; fetched: the agent read the output with a tool call. */
  how: JobReturnHow
  /** The main agent's turn it started or arrived in. */
  turn?: number
  /** The receiving agent; absent for the main agent. */
  agentId?: string
  /** The receiving agent's turn (`Agent.turns` index). */
  agentTurn?: number
  /** It reported the end. */
  final?: boolean
  /** As reported, on a final return. */
  status?: string
  summary?: string
}

/** Work an agent started that runs without the model: a background command or a monitor. */
export interface Job {
  /** The harness's id: Claude Code's task id, Codex's process/session id. */
  id: string
  kind: JobKind
  description?: string
  command?: string
  /** The launching call. */
  toolUseId?: string
  /** The main agent's turn it was started in (the one running at the time, when an agent started it). */
  turn?: number
  /** The agent that started it; absent for the main agent. */
  agentId?: string
  agentTurn?: number
  startedAt: string
  /** When it was seen to end; absent when open. */
  endedAt?: string
  /** completed, failed, killed, or open (no end in the files). */
  status: string
  exitCode?: number
  /** In time order. */
  returns?: JobReturn[]
}

export type InboxKind = 'message' | 'idle' | 'task' | 'assignment'

/**
 * One message an agent received that nobody typed: a teammate's message, a teammate going idle, a
 * background task reporting, a task being assigned. The harness's markup is already taken off.
 */
export interface InboxMessage {
  at: string
  /** Absent in digests written before messages were parsed: read as 'message'. */
  kind?: InboxKind
  /** Sender's name as the harness gives it. */
  from?: string
  /** The agent of this session that sent the message, or that a task message is about. */
  agentId?: string
  taskId?: string
  /** idle: why the teammate stopped (available, failed); task: how it ended (completed, failed, killed). */
  status?: string
  summary?: string
  /** The message, whole. idle: the teammate's last answer; task: the result, or the event a monitor saw. */
  text?: string
  /** The failure the sender reported, when it stopped because of one. */
  error?: string
  /** The harness keeps the text only encrypted (Codex, between agents): `text` is absent. */
  encrypted?: boolean
}

export interface Agent {
  id: string
  kind: AgentKind
  /** For kind workflow: the run it belongs to and the phase its script put it in. */
  runId?: string
  phase?: string
  name?: string
  /** The harness's cosmetic name for an agent that is named by its task (Codex). */
  nickname?: string
  agentType?: string
  description?: string
  model?: string
  /** It started with a copy of its parent's conversation (kinds fork and compact). */
  inheritsContext?: boolean
  /** It could be sent more work after its launch (a teammate), or was. */
  addressable?: boolean
  /** null = spawned by the main agent. */
  parentAgentId: string | null
  spawnToolUseId?: string
  spawnTurn?: number
  depth: number
  background?: boolean
  linkage: Linkage
  startedAt?: string
  endedAt?: string
  status: AgentStatus
  prompt?: string
  /** The harness keeps the prompt only encrypted (Codex): `prompt` is absent. */
  promptEncrypted?: boolean
  finalText?: string
  inbox?: InboxMessage[]
  assistantMessages: number
  toolCalls: number
  toolsByName?: Record<string, number>
  compactions?: Compaction[]
  /** Its stretches of work: the task it was started with, then each message or task that set it working again. */
  turns?: AgentTurn[]
  /** It ran but its harness kept no record of its calls (Pi child with no session file): its spend is unknown, not $0. */
  unrecorded?: boolean
  cost: Cost
  /** Own dollars plus all descendants. */
  subtreeUSD: number
}

/**
 * One stretch of work of an agent, from the task or message that set it working to the answer it stopped
 * with. The turns' messages, tool calls and costs add up to the agent's.
 */
export interface AgentTurn {
  index: number
  startedAt?: string
  endedAt?: string
  /** 'spawn' for the first turn; later, who authored the prompt. */
  origin: TurnOrigin
  /** First turn: the agent's prompt. Later: what was typed; delivered messages are in `inbox`. */
  prompt?: string
  /** First turn: the agent's prompt is encrypted, as `Agent.promptEncrypted`. */
  promptEncrypted?: boolean
  inbox?: InboxMessage[]
  queued?: QueuedPrompt[]
  finalText?: string
  interrupted?: boolean
  /** The main agent's turn this work belongs to: the one that set it off, else the one running when it started. */
  rootTurn?: number
  assistantMessages: number
  toolCalls: number
  toolsByName?: Record<string, number>
  cost: Cost
}

/** One billed API message; present only with `?messages=1`. */
export interface Message extends Tokens {
  id: string
  at: string
  model: string
  /** Omitted for the main agent. */
  agentId?: string
  turn?: number
  /** For an agent's message: the index of the agent's turn (`Agent.turns`) it belongs to. */
  agentTurn?: number
  usd: number
  /** Written down before it finished: output tokens are a partial count. */
  truncated?: boolean
  /** On a truncated sub-agent message: the expected cost of its missing output (already scaled to the window's cap); not in usd. */
  estimatedUSD?: number
  /** Its model has no price: usd is 0 although the tokens were billed. */
  unpriced?: boolean
  /** Made in fast mode; fast and standard calls do not share the prompt cache. */
  fast?: boolean
}

export interface Diagnostics {
  unknownTypes?: Record<string, number>
  badLines?: number
  unpricedModels?: string[]
  unresolvedAgents?: number
}

export interface SessionDigest {
  schemaVersion: number
  parserVersion: number
  source: SourceFile[]
  sourceMissing?: boolean
  error?: string
  harness: string
  id: string
  projectKey: string
  project: string
  cwd?: string
  cwds?: string[]
  gitBranches?: string[]
  harnessVersions?: string[]
  kind: SessionKind
  title?: string
  name?: string
  slug?: string
  startedAt?: string
  lastActivityAt?: string
  endState?: EndState
  recaps?: Recap[]
  prs?: PRLink[]
  lineage: DigestLineage
  stats: Stats
  cost: Cost
  reported?: Reported
  compactions?: Compaction[]
  turns?: Turn[]
  agents?: Agent[]
  /** The workflow runs launched in the session, by start time. */
  workflows?: WorkflowRun[]
  /** Background commands and monitors, by start time. Absent from an older daemon. */
  jobs?: Job[]
  messages?: Message[]
  diagnostics: Diagnostics
}

// ---- search ---------------------------------------------------------------------------

export interface Hit {
  session: SessionKey
  /** Root of the session's tree (the session itself when it has no parent). */
  root: SessionKey
  title?: string
  project: string
  at?: string
  field: SearchField
  /** Turn index (prompt, final) or compaction index (compaction); -1 for session-level fields. */
  turn: number
  abandoned?: boolean
  snippet: string
  /** Other sessions containing the same turn: the family's leaves first, then newest first. */
  continuedIn?: SessionKey[]
}

export interface SearchResult {
  query: string
  hits: Hit[]
  /** More hits exist than `limit` allowed. */
  truncated: boolean
}

// ---- cost -----------------------------------------------------------------------------

export type CostBy =
  | 'project'
  | 'day'
  | 'hour'
  | 'model'
  | 'kind'
  | 'class'
  | 'agent'
  | 'repo'
  | 'checkout'
  | 'remote'
  | 'dir'
  | 'branch'
  | 'bead'
  | 'family'
  | 'session'
  | 'depth'
export type CostSplit = 'project' | 'model' | 'kind' | 'class' | 'agent' | 'depth'

/** One slice of a row when the table is requested with `split=`. */
export interface CostSplitEntry extends Money {
  key: string
}

export interface CostRow extends Money {
  /** Project, local day, model, kind or session id. */
  key: string
  /** Names the key where it is not enough (a session's title). */
  label?: string
  sessions: number
  /** Set for by=session rows. */
  flag?: CostFlag
  /** by=session rows: the session's lowerBound, truncatedMessages and unpricedMessages (SessionCost). */
  lowerBound?: boolean
  truncatedMessages?: number
  unpricedMessages?: number
  /** Agent runs that left no record of their spend, in the session (by=session) or the sessions behind the row: "at least". */
  unrecordedAgents?: number
  /** by=session rows: the session's harness, project and last activity (a scripted row has only project). */
  harness?: string
  project?: string
  lastActivityAt?: string
  /** Present with `?split=`; the slices add up to the row. Read as optional. */
  split?: CostSplitEntry[]
}

/** A model with no price among a cost table's sessions (any harness): its cost is not in the total. */
export interface UnpricedModel {
  model: string
  sessions: number
  /** Unpriced messages of the model. */
  messages: number
  /** What Claude Code priced the model at in those sessions; 0 when it reported nothing. Not counted. */
  uncountedUSD: number
}

export interface CostBacking {
  exact: number
  partial: number
  estimated: number
  /** Sessions with no reported window whose priced messages all carry the harness's own per-call figure. */
  recorded?: number
  /** Sessions whose priced messages are all the provider's own charge, as the harness recorded it. */
  billed?: number
  /** Sessions whose cost is unknown (work, but no billed message). */
  unknown?: number
  scriptedRuns: number
  refusedRuns?: number
  /** Sessions, of any flag, whose best cost is a lower bound. */
  lowerBound?: number
  /** Agent runs, across the table's sessions, that left no record of their spend. */
  unrecordedAgents?: number
}

export interface CostTable {
  by: CostBy
  project?: string
  since?: string
  until?: string
  rows: CostRow[]
  total: Money
  /** Sessions behind the total, scripted runs included. */
  sessions: number
  backing: CostBacking
  /** Rows were cut to `limit`; total still covers every row. */
  truncated?: boolean
  /** Models with no price among the table's sessions, by name; absent when none: the total is a lower bound. */
  unpriced?: UnpricedModel[]
}

// ---- errors ---------------------------------------------------------------------------

export type ErrorCode =
  | 'invalid_parameter'
  | 'forbidden_host'
  | 'not_found'
  | 'method_not_allowed'
  | 'ambiguous_id'
  | 'internal'
  | 'unavailable'

export interface Candidate {
  key: SessionKey
  title?: string
  project: string
  lastActivityAt?: string
}

export interface ErrorBody {
  error: { code: ErrorCode | string; message: string; candidates?: Candidate[] }
}

// ---- events (GET /api/events) ---------------------------------------------------------

export interface SessionUpdatedEvent {
  key: SessionKey
  session: SessionSummary
}

export interface SessionMissingEvent {
  key: SessionKey
}

/** Added by merlin-t8s.18.2: a session started or stopped running, or went busy / idle. */
export interface SessionStateEvent {
  key: SessionKey
  state: State
  previous: State
}

export interface ScanProgress {
  pending: number
  /** Sessions the current period (until the queue drains) has queued; absent from older daemons. */
  queued?: number
  /** Of those, finished. */
  done?: number
  seen: number
  processed: number
  unchanged: number
  failed: number
  missing: number
}

/** The first event of every stream: the daemon's version (absent when it has none). */
export interface HelloEvent {
  version: string
}

/** A newer release exists and is not installed; an empty version means there is nothing to report (any more). */
export interface UpdateEvent {
  version: string
  /** Absent from older daemons: read as `available`. */
  state?: 'available' | 'downloading' | 'ready' | 'installing' | 'blocked' | 'manual'
  /** blocked and manual: what to do, with the command; available: the last failure. */
  reason?: string
}

export interface EventMap {
  'session-updated': SessionUpdatedEvent
  'session-missing': SessionMissingEvent
  'session-state': SessionStateEvent
  'scan-progress': ScanProgress
  hello: HelloEvent
  update: UpdateEvent
}

// ---- moments (experimental, docs/moments.md) -------------------------------------------

export type MomentPersona = 'karpathy' | 'boris' | 'yegge'
export type MomentStatus = 'habit' | 'explored' | 'unseen'
/** How a moment sits in the work now; absent when unseen. */
export type MomentDepth = 'routine' | 'paused' | 'new' | 'tried'

/** One occurrence of a moment. The note is Merlin's wording with numbers only. */
export interface MomentHit {
  at: string
  session: SessionKey
  turn?: number
  note?: string
}

export type MomentCategory = 'prompt' | 'context' | 'harness' | 'parallelism'

export interface MomentView {
  /** Durable name; clients ignore ids they do not know. */
  id: string
  persona: MomentPersona
  /** What part of the work it changes; an older API has none. */
  category?: MomentCategory
  title: string
  what: string
  try: string
  /** One plain sentence on what counts as an occurrence. */
  detects?: string
  status: MomentStatus
  depth?: MomentDepth
  hits: number
  sessions: number
  weeks: number
  recentHits: number
  new?: boolean
  first?: string
  last?: string
  /** The hit that `first` is the time of. */
  firstHit?: MomentHit
  /** Every hit counted per local day, by day. */
  days?: MomentDay[]
  examples?: MomentHit[]
  /** A saving the history shows for this practice; on a seen moment it is the tag and the open row's section. */
  technique?: MomentTechnique
  /** Where the person stands with this practice today (rtk: on, configured but silent, not set up). */
  note?: string
  /** What the person already saves with this practice: an estimate for 30 days at API prices. */
  saved?: MomentSaved
}

/** A realized saving: USD for 30 days, and how it was worked out. */
export interface MomentSaved {
  monthlyUSD: number
  how: string
}

/** What to copy: a paragraph for CLAUDE.md or AGENTS.md, or commands for a terminal. */
export interface MomentFix {
  kind: 'claudemd' | 'shell'
  text: string
  /** The tool's own page, when the fix installs one. */
  link?: string
  /** The same fix worded for one harness (it may name that harness's models); `text` is the universal wording. */
  variants?: MomentFixVariant[]
}

export interface MomentFixVariant {
  harness: string
  text: string
  /** The estimate's how-line for this wording. */
  how?: string
}

/** An estimate of the saving per 30 days, at API prices. */
export interface MomentEstimate {
  monthlyUSD: number
  /** One plain sentence on how the number is worked out. */
  how: string
}

/** What the person did with a suggestion or technique, and what came of it. */
export interface MomentEngaged {
  openedAt?: string
  copiedAt?: string
  /** The fix was copied in the last window: Merlin looks at the next sessions. */
  watching?: boolean
  /** The metric after the copy against the window before it, as an association; set after 3+ sessions. */
  followUp?: string
}

/** A gap in the history that costs money, with an estimate and a fix. */
export interface MomentTechnique {
  reason: string
  /** Absent when the gap is gone and the technique is only still here because it is watched. */
  estimate?: MomentEstimate
  fix: MomentFix
  days?: MomentDay[]
  example?: MomentHit
  engaged?: MomentEngaged
}

export interface MomentDay {
  day: string
  hits: number
  /** That day's session with the most hits, at the turn of its first hit that day. */
  example?: MomentHit
}

/** Human prompts typed on one local day (interactive sessions). */
export interface MomentActivityDay {
  day: string
  prompts: number
}

export interface PersonaView {
  id: MomentPersona
  name: string
  focus: string
  /** One emoji. */
  reaction: string
  reason: string
  habits: number
  explored: number
  unseen: number
  new: number
}

export interface MomentSuggestion {
  moment: string
  reason?: string
  /** Where the symptom shows most: a session, at a turn where that makes sense. */
  example?: MomentHit
  /** Set when the suggestion is a money-saving technique. */
  technique?: MomentTechnique
  engaged?: MomentEngaged
}

/** GET /api/moments */
export interface MomentsReport {
  now: string
  windowDays: number
  sessions: number
  scripted: number
  since?: string
  /** Projects the interactive sessions worked in: repositories (worktrees count once), else directories. */
  projects: number
  /** Human prompts per local day, by day; days with none are left out. */
  activity?: MomentActivityDay[]
  personas: PersonaView[]
  moments: MomentView[]
  suggestions: MomentSuggestion[]
  overYegge?: boolean
  /** The harness most of the window's interactive sessions ran in. */
  usualHarness?: string
}

// ---- request parameters ---------------------------------------------------------------

/** Parameters of GET /api/sessions (and the shared ones of /api/search). Comma-separated lists. */
export interface SessionFilters {
  project?: string
  /** `running`, `recent`, `ended`, comma separated. */
  state?: string
  /** `interactive`, `background`, comma separated. Absent = both. */
  kind?: string
  since?: string
  until?: string
  limit?: number
  /** Groupings: a repository (git common dir), a checkout or a remote (`-` for none of it), a branch, a bead or family root. */
  repo?: string
  checkout?: string
  remote?: string
  /** `1`: the most specific of checkout, repo and remote also selects the sessions that only touched it. */
  touched?: string
  branch?: string
  bead?: string
}

export interface CostParams {
  account?: string
  by?: CostBy
  split?: CostSplit
  /** A local day (`2026-11-14`) or an RFC 3339 instant, which cuts per message. */
  since?: string
  until?: string
  project?: string
  repo?: string
  checkout?: string
  remote?: string
  touched?: string
  bead?: string
  /** The Overview's scope: `in` is a path in the `place` key (default `dir`); `q` is its search. */
  place?: string
  in?: string
  q?: string
  limit?: number
  /** Only this harness's messages (`claude`, `codex`, ...). */
  harness?: string
}

// ---- GET /api/prices -------------------------------------------------------------------

/** One model's price in USD per million tokens (internal/server/prices.go). */
export interface PriceEntry {
  input: number
  output: number
  cacheRead: number
  /** "verified" or "assumed". */
  status?: string
  /** Other spellings of the model's name. */
  aliases?: string[]
  /** The price of a request whose input is above `above` tokens. */
  long?: { above: number; input: number; output: number; cacheRead: number }
}

export interface PriceList {
  unit: string
  cacheWrite5mMultiplier: number
  cacheWrite1hMultiplier: number
  fastMultiplier: number
  /** By the table's exact names. */
  models: Record<string, PriceEntry>
}

// ---- GET /api/overview (experimental, docs/api.md) -------------------------------------

export type OverviewSlot = '1m' | '2m' | '5m' | '10m' | '15m' | '30m' | '1h' | '2h' | '3h' | '6h' | '12h' | '1d'

export interface OverviewParams {
  harness?: string
  account?: string
  from?: string
  to?: string
  slot?: OverviewSlot
}

/** One agent a session launched (or a branched session), with its life: a spine. */
export interface OverviewSpan {
  kind: 'subagent' | 'teammate' | 'fork' | 'workflow' | 'session-fork' | 'continuation'
  start: string
  end: string
  /** The session that launched it (for a branched session, itself). */
  session: { harness: string; id: string }
  title?: string
  /** The agent's id (not on a branched session). */
  agentId?: string
  /** Largest context of the agent's own calls in the range. */
  peak?: number
  /** Spend of its calls at 200k context or more. */
  deepUSD?: number
}

/** A lane's arrays are trimmed: index j is slot `slot0 + j`; outside them everything is zero. */
export interface OverviewLane {
  harness: string
  id: string
  title?: string
  /** The user's own name for the session (/rename). */
  name?: string
  /** The latest recap. */
  recap?: RecapPreview
  /** The first human turn's prompt (the session's opening ask). */
  firstPrompt?: PromptPreview
  lastPrompt?: PromptPreview
  /** The session's places, the primary value of each location key; absent when it has none. */
  dir?: string
  /** The directory it started in (always set): what resume needs; `dir` is its folder. */
  project?: string
  checkout?: string
  repo?: string
  remote?: string
  /** The bead holding the largest share of the session's bead-attributed cost; absent for none. */
  bead?: string
  startedAt?: string
  lastActivityAt?: string
  usd: number
  turns: number
  agents: number
  slot0: number
  context: number[]
  idle: number[]
  active: number[]
  spans: OverviewSpan[]
  /** Largest context of any call the lane counts, agents included; absent when 0. */
  peak?: number
  peakAt?: string
  /** The agent that holds the peak; absent for the main thread. Matches a span's `agentId`. */
  peakAgentId?: string
  /** Kind of that agent, set only when no span lists it (review agents). */
  peakAgentKind?: string
  /** Spend of calls at 200k context or more; absent when 0. */
  deepUSD?: number
}

export interface Overview {
  from: string
  to: string
  slot: OverviewSlot
  slotMs: number
  slots: number
  scripted: { sessions: number; usd: number }
  lanes: OverviewLane[]
  /** The beads on the lanes' chains (the bead, its parent, … up to the last one known), by id. */
  beads?: Record<string, OverviewBead>
}

/** A bead on a lane's chain. */
export interface OverviewBead {
  title?: string
  parent?: string
  status?: string
  type?: string
}

// ---- GET /api/limits -------------------------------------------------------------------

/** One reading of a Codex limit: how much of the window was used at a time. */
export interface LimitPoint {
  at: string
  /** 0-100. */
  usedPercent: number
}

/** A session that spent a lot inside a limit window (scripted runs are left out). */
export interface LimitSession {
  harness: string
  id: string
  name?: string
  title?: string
  usd: number
}

/** A usage window of the subscription: the 5-hour or the 7-day limit, per harness (internal/limits). */
export interface LimitWindow {
  account?: string
  accountLabel?: string
  kind?: string
  planPeriod?: string
  harness: string
  /** Codex `limit_id`, Claude Code `rateLimitType` (`five_hour`, `seven_day`). */
  limit: string
  windowMinutes?: number
  plan?: string
  resetsAt: string
  /** `resetsAt` minus `windowMinutes`; for Claude Code only to within about 10 minutes. */
  startsAt?: string
  firstSeenAt: string
  lastSeenAt: string
  /** Codex only. */
  firstPercent?: number
  maxPercent?: number
  points?: LimitPoint[]
  /** Calls the harness refused in this window (Claude Code windows exist only when it refused some). */
  refusals: number
  firstRefusalAt?: string
  /** Spend of the harness's messages in [startsAt, resetsAt): what this machine recorded. */
  seenUSD?: number
  seenSessions?: number
  /** Dollars per point of the limit, only when the window rose at least 10 points. */
  usdPerPercent?: number
  /** Up to three sessions by spend inside the window. */
  topSessions?: LimitSession[]
  /** Scripted runs' spend inside the window (omitted when 0). */
  scriptedUSD?: number
}

/** A call a harness refused because a limit was reached. */
export interface LimitRefusal {
  account?: string
  accountLabel?: string
  kind?: string
  at: string
  harness: string
  session?: { harness: string; id: string }
  scripted?: boolean
  limit?: string
  windowMinutes?: number
  resetsAt?: string
}

export interface LimitLockout {
  harness: string
  account?: string
  accountLabel?: string
  limit?: string
  kind?: string
  windowMinutes?: number
  startedAt: string
  resetsAt?: string
  endedAt?: string
  end: 'open' | 'reset' | 'resumed'
  workResumedAt?: string
}

export interface Limits {
  lockouts: LimitLockout[]
  sessionAccounts?: { session: { harness: string; id: string }; account: string }[]
  windows: LimitWindow[]
  refusals: LimitRefusal[]
}
