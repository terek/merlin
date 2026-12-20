package codex

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/terek/merlin/internal/beads"
	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/xpath"
)

// maxLine bounds one rollout line. Lines carry whole command outputs and instructions;
// anything longer is counted as a bad line and skipped.
const maxLine = 256 << 20

// envelope is one line of a rollout file.
type envelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Ordinal   *int64          `json:"ordinal"`
	Payload   json.RawMessage `json:"payload"`
}

// sessionMeta is the payload of a session_meta record: the first line of every rollout.
type sessionMeta struct {
	ID               string          `json:"id"`
	CreatorAccountID string          `json:"creator_account_id"`
	SessionID        string          `json:"session_id"`
	ParentThreadID   string          `json:"parent_thread_id"`
	Timestamp        string          `json:"timestamp"`
	Cwd              string          `json:"cwd"`
	Originator       string          `json:"originator"`
	CLIVersion       string          `json:"cli_version"`
	Source           json.RawMessage `json:"source"`
	AgentNickname    string          `json:"agent_nickname"`
	AgentPath        string          `json:"agent_path"`
	Git              *struct {
		Branch string `json:"branch"`
	} `json:"git"`
	ForkedFromID string `json:"forked_from_id"`
	HistoryBase  *struct {
		ThreadID            string `json:"thread_id"`
		EndByteOffset       int64  `json:"end_byte_offset"`
		EndOrdinalExclusive int64  `json:"end_ordinal_exclusive"`
	} `json:"history_base"`
	SubagentHistoryStartOrdinal *int64 `json:"subagent_history_start_ordinal"`
}

// Thread kinds, from session_meta.source.
const (
	sourceRoot     = "root"     // a conversation the user started (source is a string: vscode, cli, exec)
	sourceSpawn    = "spawn"    // a subagent started by spawn_agent
	sourceReview   = "review"   // a /review run
	sourceGuardian = "guardian" // an automatic approval reviewer
	sourceOther    = "other"    // a subagent of a kind this parser does not know
)

// threadSource is session_meta.source decoded.
type threadSource struct {
	Kind      string
	Name      string // the string source of a root thread (vscode, cli, exec)
	Parent    string
	Depth     int
	Nickname  string
	AgentPath string
	Role      string
}

func parseSource(raw json.RawMessage) threadSource {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return threadSource{Kind: sourceRoot, Name: name}
	}
	var obj struct {
		Subagent json.RawMessage `json:"subagent"`
	}
	if json.Unmarshal(raw, &obj) != nil || len(obj.Subagent) == 0 {
		return threadSource{Kind: sourceRoot}
	}
	if json.Unmarshal(obj.Subagent, &name) == nil {
		if name == "review" {
			return threadSource{Kind: sourceReview}
		}
		return threadSource{Kind: sourceOther, Name: name}
	}
	var sub struct {
		ThreadSpawn *struct {
			ParentThreadID string  `json:"parent_thread_id"`
			Depth          int     `json:"depth"`
			AgentNickname  string  `json:"agent_nickname"`
			AgentPath      string  `json:"agent_path"`
			AgentRole      *string `json:"agent_role"`
		} `json:"thread_spawn"`
		Other string `json:"other"`
	}
	if json.Unmarshal(obj.Subagent, &sub) != nil {
		return threadSource{Kind: sourceOther}
	}
	switch {
	case sub.ThreadSpawn != nil:
		s := sub.ThreadSpawn
		ts := threadSource{Kind: sourceSpawn, Parent: s.ParentThreadID, Depth: s.Depth, Nickname: s.AgentNickname, AgentPath: s.AgentPath}
		if s.AgentRole != nil {
			ts.Role = *s.AgentRole
		}
		return ts
	case sub.Other == "guardian":
		return threadSource{Kind: sourceGuardian}
	}
	return threadSource{Kind: sourceOther, Name: sub.Other}
}

// usage is a token count as Codex writes it: input includes cached input, output includes
// reasoning.
type usage struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Reasoning  int64 `json:"reasoning_output_tokens"`
}

// usageRec is one token_usage_record: one billed API call.
type usageRec struct {
	Account    string // the source thread, preserved through inherited history
	ResponseID string
	At         time.Time
	Turn       int // index into thread.turns; -1 when before every turn
	Model      string
	Effort     string
	Tier       string // service tier in force (default, priority)
	Usage      usage
}

// userMsg is a prompt the user typed (an item_completed UserMessage).
type userMsg struct {
	At     time.Time
	Text   string
	Images int
}

// turnRec is one turn of a thread: task_started to task_complete or turn_aborted.
type turnRec struct {
	ID           string
	ParentTurnID string // the turn of the parent thread that set this one off
	Trigger      string
	StartedAt    time.Time
	EndedAt      time.Time // end record, else the turn's last record
	Ended        bool
	DurationMs   int64
	ErrorInfo    string // task_complete.error.codex_error_info
	AbortReason  string // turn_aborted.reason
	Model        string // turn_context
	Effort       string
	Cwd          string
	Users        []userMsg
	FinalText    string
	ToolCalls    int64
	ToolsByName  map[string]int64
	Files        []string
	Work         []workCall // edits and shell calls, with the directory each worked in
	LinesAdded   int64
	LinesRemoved int64
	Review       bool // entered review mode
	Compactions  int  // compacted records in it
	// Rollout is the rollout id of the file the turn's task_started is in, and Ordinal that
	// record's ordinal (HasOrdinal false when it has none): where the turn sits among the
	// branches of a thread that was rolled back.
	Rollout    string
	Ordinal    int64
	HasOrdinal bool
	// RolledBack: a thread_rolled_back record dropped the turn (Codex before it wrote a new
	// file for a rollback).
	RolledBack bool
}

// callRec is a collaboration tool call: spawn_agent, followup_task, send_message,
// interrupt_agent.
type callRec struct {
	Name     string
	CallID   string
	At       time.Time
	Turn     int
	TaskName string
	Model    string
	Effort   string
	Fork     string // fork_turns
	Message  string
	// Encrypted: the message is a Fernet token (Codex encrypts what agents send each other),
	// and Message is empty.
	Encrypted bool
	Target    string
}

// reportRec is a plain-text agent_message from another thread: a subagent's final answer.
type reportRec struct {
	At     time.Time
	Author string // agent path
	Text   string
	Turn   int
}

// beadRec is a bead event of a command the thread ran. MessageID on ev is the response
// that asked for the command: the thread's latest billed call of the same turn.
type beadRec struct {
	ev   model.BeadEvent
	turn int // index into thread.Turns
}

// compactRec is a compacted record.
type compactRec struct {
	At         time.Time
	Turn       int
	ResponseID string
}

// thread is one rollout file reduced.
type thread struct {
	Path      string
	Meta      sessionMeta
	Source    threadSource
	Turns     []turnRec
	Usage     []usageRec
	Calls     []callRec
	Reports   []reportRec
	Compacts  []compactRec
	Beads     []beadRec
	Jobs      []jobRec
	Limits    []model.LimitReading // token_count rate_limits and refusals, unfiltered
	Cwds      []string
	FirstAt   time.Time
	LastAt    time.Time
	BadLines  int64
	Unknown   map[string]int64
	Truncated bool // stopped at a byte or ordinal limit (an inherited prefix)
}

// limit bounds how much of a file is read: for a fork's inherited history, the part of
// the parent's file before the fork point.
type limit struct {
	bytes   int64 // 0 = no limit
	ordinal int64 // records with this ordinal or later are not read; 0 = no limit
}

// rolloutID is the rollout id of a file: what follows the last "_" in its name
// (rollout-<ts>-<thread id>_<rollout id>.jsonl), else the thread's id. The first file of a
// thread has no suffix; its rollout id is the thread id.
func rolloutID(path, threadID string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if i := strings.LastIndex(name, "_"); i >= 0 && i+1 < len(name) {
		return name[i+1:]
	}
	return threadID
}

// readMeta reads the session_meta of a rollout: its first line.
func readMeta(path string) (sessionMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return sessionMeta{}, err
	}
	defer f.Close()
	line, err := readLine(bufio.NewReaderSize(f, 64<<10))
	if err != nil && !errors.Is(err, io.EOF) {
		return sessionMeta{}, err
	}
	var env envelope
	if json.Unmarshal(line, &env) != nil || env.Type != "session_meta" {
		return sessionMeta{}, fmt.Errorf("%s: no session_meta on the first line", path)
	}
	var m sessionMeta
	if err := json.Unmarshal(env.Payload, &m); err != nil || m.ID == "" {
		return sessionMeta{}, fmt.Errorf("%s: session_meta without an id", path)
	}
	return m, nil
}

// readLine returns the next complete line without its newline. A last line without a
// newline (the file is being written) is returned with io.EOF and must be ignored.
func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if err == nil {
			return buf[:len(buf)-1], nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
		if len(buf) > maxLine {
			// Skip the rest of the line.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice('\n')
			}
			if err != nil {
				return nil, err
			}
			return nil, errLongLine
		}
	}
}

var errLongLine = errors.New("line too long")

// readThreads reduces the path-sorted segments of one logical thread. Identical
// lines copied from earlier segments are applied only once.
func readThreads(paths []string) (*thread, error) {
	return readRollouts(paths, limit{})
}

func readRollouts(paths []string, lim limit) (*thread, error) {
	t := &thread{Path: paths[0], Unknown: map[string]int64{}}
	p := newParser(t)
	seen := map[[32]byte]bool{}
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		var src io.Reader = f
		if lim.bytes > 0 {
			src = io.LimitReader(f, lim.bytes)
		}
		if p.rollout = rolloutID(path, ""); p.rollout == "" {
			m, _ := readMeta(path)
			p.rollout = m.ID
		}
		r := bufio.NewReaderSize(src, 256<<10)
		current := map[[32]byte]bool{}
		for {
			line, err := readLine(r)
			if errors.Is(err, errLongLine) {
				t.BadLines++
				continue
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				f.Close()
				return nil, fmt.Errorf("codex: reading %s: %w", path, err)
			}
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			duplicate := false
			if len(paths) > 1 {
				key := sha256.Sum256(line)
				duplicate = seen[key]
				current[key] = true
			}
			var env envelope
			if json.Unmarshal(line, &env) != nil {
				if !duplicate {
					t.BadLines++
				}
				continue
			}
			if lim.ordinal > 0 && env.Ordinal != nil && *env.Ordinal >= lim.ordinal {
				t.Truncated = true
				break
			}
			if duplicate {
				p.replayState(env)
			} else {
				p.apply(env)
			}
		}
		f.Close()
		for key := range current {
			seen[key] = true
		}
	}
	if lim.bytes > 0 {
		t.Truncated = true
	}
	p.finish()
	account := threadAccount(t)
	for i := range t.Usage {
		t.Usage[i].Account = account
	}
	return t, nil
}

// turnContext updates the parser context; only new records update the digest.
func (p *parser) turnContext(raw json.RawMessage, update bool) {
	var c struct {
		TurnID string `json:"turn_id"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
		Cwd    string `json:"cwd"`
		Mode   struct {
			Settings struct {
				Effort string `json:"reasoning_effort"`
			} `json:"settings"`
		} `json:"collaboration_mode"`
	}
	if json.Unmarshal(raw, &c) != nil {
		p.t.BadLines++
		return
	}
	effort := c.Effort
	if effort == "" {
		effort = c.Mode.Settings.Effort
	}
	if c.Model != "" {
		p.model = c.Model
	}
	p.effort = effort
	if !update {
		return
	}
	p.addCwd(c.Cwd)
	if i, ok := p.byID[c.TurnID]; ok {
		tr := &p.t.Turns[i]
		tr.Model, tr.Effort, tr.Cwd = c.Model, effort, c.Cwd
	}
}

// replayState restores the parser context of copied history without emitting it again.
func (p *parser) replayState(env envelope) {
	if env.Ordinal != nil && *env.Ordinal < p.skipTo {
		return
	}
	switch env.Type {
	case "turn_context":
		p.turnContext(env.Payload, false)
	case "event_msg":
		var e struct {
			Type   string `json:"type"`
			TurnID string `json:"turn_id"`
			Attr   struct {
				ParentTurnID string `json:"parent_turn_id"`
			} `json:"turn_attribution"`
		}
		if json.Unmarshal(env.Payload, &e) != nil {
			return
		}
		switch e.Type {
		case "task_started":
			id := e.TurnID
			if p.t.Source.Kind == sourceRoot && e.Attr.ParentTurnID != "" {
				id = e.Attr.ParentTurnID
			}
			if i, ok := p.byID[id]; ok {
				p.cur = i
				// The turn is in this file too, so it is on this file's branch.
				tr := &p.t.Turns[i]
				tr.Rollout, tr.Ordinal, tr.HasOrdinal = p.rollout, 0, env.Ordinal != nil
				if env.Ordinal != nil {
					tr.Ordinal = *env.Ordinal
				}
			}
		case "thread_settings_applied":
			p.event(env.Payload, time.Time{})
		}
	}
}

// parser holds the state of one pass over a rollout.
type parser struct {
	t        *thread
	byID     map[string]int // turn id -> index
	cur      int            // the turn records belong to; -1 before the first
	model    string         // latest model from settings or turn context
	effort   string
	tier     string
	skipTo   int64  // records with a smaller ordinal are a copy of the parent's history
	rollout  string // rollout id of the file being read
	ordinal  *int64 // ordinal of the record being applied
	haveMeta bool
	cwds     map[string]bool
	// counts are the token_count events that carry usage: Codex before token_usage_record
	// (0.116, 0.137) reports a call's tokens only there. finish uses them when the thread
	// has no token_usage_record, and, for a resumed thread, those before its first one.
	counts []countRec
	// countsBeforeRec is how many of counts precede the first token_usage_record line.
	countsBeforeRec int
	// review is set by EnteredReviewMode, which Codex writes between the turn that asked for
	// a review and the turn that runs it.
	review bool
	// changed holds the records whose file changes were counted, by form and id.
	changed   map[string]bool
	responses map[string]bool
	// execs and stdins are the exec_command and write_stdin calls waiting for their output;
	// jobAt maps the session id of a process still running to its place in thread.Jobs.
	execs  map[string]execCall
	stdins map[string]string
	jobAt  map[string]int
}

// countRec is a token_count event with usage: the last call's tokens and the running total.
type countRec struct {
	At     time.Time
	Turn   int
	Model  string
	Effort string
	Tier   string
	Last   usage
	Total  int64 // total_token_usage.total_tokens
}

func newParser(t *thread) *parser {
	return &parser{t: t, byID: map[string]int{}, cur: -1, cwds: map[string]bool{}}
}

func (p *parser) addCwd(c string) {
	if c != "" && !p.cwds[c] {
		p.cwds[c] = true
		p.t.Cwds = append(p.t.Cwds, c)
	}
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func (p *parser) apply(env envelope) {
	t := p.t
	at := parseTime(env.Timestamp)
	if env.Type == "session_meta" {
		if p.haveMeta {
			return // a copied parent's meta inside a subagent's history
		}
		p.haveMeta = true
		if json.Unmarshal(env.Payload, &t.Meta) != nil {
			t.BadLines++
			return
		}
		t.Source = parseSource(t.Meta.Source)
		if t.Source.Kind == sourceOther {
			t.Unknown["session_meta/source/other"]++
		}
		if t.Source.Parent == "" {
			t.Source.Parent = t.Meta.ParentThreadID
		}
		if t.Source.AgentPath == "" {
			t.Source.AgentPath = t.Meta.AgentPath
		}
		if t.Source.Nickname == "" {
			t.Source.Nickname = t.Meta.AgentNickname
		}
		if s := t.Meta.SubagentHistoryStartOrdinal; s != nil {
			p.skipTo = *s
		}
		p.addCwd(t.Meta.Cwd)
		if t.FirstAt.IsZero() {
			t.FirstAt = parseTime(t.Meta.Timestamp)
		}
		return
	}
	if env.Ordinal != nil && *env.Ordinal < p.skipTo {
		return
	}
	p.ordinal = env.Ordinal
	if !at.IsZero() {
		if t.FirstAt.IsZero() || at.Before(t.FirstAt) {
			t.FirstAt = at
		}
		if at.After(t.LastAt) {
			t.LastAt = at
		}
		if p.cur >= 0 && at.After(t.Turns[p.cur].EndedAt) && !t.Turns[p.cur].Ended {
			t.Turns[p.cur].EndedAt = at
		}
	}

	switch env.Type {
	case "event_msg":
		p.event(env.Payload, at)
	case "response_item":
		p.responseItem(env.Payload, at)
	case "turn_context":
		p.turnContext(env.Payload, true)
	case "token_usage_record":
		var u struct {
			ResponseID string `json:"response_id"`
			TurnID     string `json:"turn_id"`
			Usage      usage  `json:"usage"`
		}
		if json.Unmarshal(env.Payload, &u) != nil || u.ResponseID == "" {
			t.BadLines++
			return
		}
		if p.responses == nil {
			p.responses = map[string]bool{}
		}
		if p.responses[u.ResponseID] {
			return
		}
		p.responses[u.ResponseID] = true
		turn := p.cur
		if i, ok := p.byID[u.TurnID]; ok {
			turn = i
		}
		rec := usageRec{ResponseID: u.ResponseID, At: at, Turn: turn, Model: p.model, Effort: p.effort, Tier: p.tier, Usage: u.Usage}
		if turn >= 0 && t.Turns[turn].Model != "" {
			rec.Model, rec.Effort = t.Turns[turn].Model, t.Turns[turn].Effort
		}
		if len(t.Usage) == 0 {
			p.countsBeforeRec = len(p.counts)
		}
		t.Usage = append(t.Usage, rec)
	case "compacted":
		var c struct {
			ResponseID string `json:"compaction_response_id"`
		}
		_ = json.Unmarshal(env.Payload, &c)
		t.Compacts = append(t.Compacts, compactRec{At: at, Turn: p.cur, ResponseID: c.ResponseID})
		if p.cur >= 0 {
			t.Turns[p.cur].Compactions++
		}
	case "world_state", "inter_agent_communication_metadata":
	default:
		t.Unknown[env.Type]++
	}
}

func (p *parser) event(raw json.RawMessage, at time.Time) {
	t := p.t
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		t.BadLines++
		return
	}
	switch head.Type {
	case "task_started":
		var e struct {
			TurnID string `json:"turn_id"`
			Attr   struct {
				ParentTurnID string `json:"parent_turn_id"`
				Trigger      string `json:"turn_trigger"`
			} `json:"turn_attribution"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		id, parent := e.TurnID, e.Attr.ParentTurnID
		if t.Source.Kind == sourceRoot && parent != "" {
			// A root thread has no parent turn: this is a child's turn mirrored into the
			// root while the root's own turn (named here as the parent) runs, as for /review.
			id, parent = parent, ""
		}
		if i, ok := p.byID[id]; ok {
			p.cur = i
			return
		}
		p.byID[id] = len(t.Turns)
		p.cur = len(t.Turns)
		tr := turnRec{ID: id, ParentTurnID: parent, Trigger: e.Attr.Trigger, StartedAt: at, EndedAt: at, Review: p.review, Rollout: p.rollout}
		if p.ordinal != nil {
			tr.Ordinal, tr.HasOrdinal = *p.ordinal, true
		}
		t.Turns = append(t.Turns, tr)
		p.review = false
	case "thread_rolled_back":
		var e struct {
			NumTurns int `json:"num_turns"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		p.rollBack(e.NumTurns)
	case "task_complete", "turn_aborted":
		var e struct {
			TurnID     string `json:"turn_id"`
			DurationMs int64  `json:"duration_ms"`
			Reason     string `json:"reason"`
			LastAnswer string `json:"last_agent_message"`
			Error      *struct {
				Info string `json:"codex_error_info"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		i, ok := p.byID[e.TurnID]
		if !ok {
			i = p.cur
		}
		if i < 0 {
			return
		}
		tr := &t.Turns[i]
		tr.Ended, tr.DurationMs = true, e.DurationMs
		if !at.IsZero() {
			tr.EndedAt = at
		}
		if head.Type == "turn_aborted" {
			tr.AbortReason = e.Reason
			if tr.AbortReason == "" {
				tr.AbortReason = "aborted"
			}
		} else if e.Error != nil {
			tr.ErrorInfo = e.Error.Info
			if e.Error.Info == "usage_limit_exceeded" {
				t.Limits = append(t.Limits, model.LimitReading{At: at, Rejected: true})
			}
			if tr.ErrorInfo == "" {
				tr.ErrorInfo = "error"
			}
		}
		if e.LastAnswer != "" {
			tr.FinalText = e.LastAnswer
		}
	case "thread_settings_applied":
		var e struct {
			Settings struct {
				Model  string `json:"model"`
				Effort string `json:"reasoning_effort"`
				Tier   string `json:"service_tier"`
			} `json:"thread_settings"`
		}
		if json.Unmarshal(raw, &e) == nil {
			if e.Settings.Model != "" {
				p.model = e.Settings.Model
			}
			p.effort = e.Settings.Effort
			p.tier = e.Settings.Tier
		}
	case "item_completed":
		p.item(raw, at)
	case "patch_apply_end":
		// The older form of item_completed FileChange (Codex 0.137 to 0.142).
		var e struct {
			CallID  string                `json:"call_id"`
			TurnID  string                `json:"turn_id"`
			Status  string                `json:"status"`
			Success *bool                 `json:"success"`
			Changes map[string]fileChange `json:"changes"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		// The turn the record names, else the current one, as item_completed does.
		i, found := p.byID[e.TurnID]
		if !found {
			i = p.cur
		}
		if i < 0 || p.seenChange("patch_apply_end", e.CallID) {
			return
		}
		ok := (e.Status == "" || e.Status == "completed") && (e.Success == nil || *e.Success)
		p.fileChanges(&t.Turns[i], "patch_apply_end/", e.Changes, ok)
	case "user_message":
		// The older form of item_completed UserMessage (Codex 0.116, 0.137). A rollout that
		// has both gives the prompt once.
		var e struct {
			Message     string            `json:"message"`
			Images      []json.RawMessage `json:"images"`
			LocalImages []json.RawMessage `json:"local_images"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		if p.cur < 0 {
			return
		}
		tr := &t.Turns[p.cur]
		for _, u := range tr.Users {
			if u.Text == e.Message {
				return
			}
		}
		tr.Users = append(tr.Users, userMsg{At: at, Text: e.Message, Images: len(e.Images) + len(e.LocalImages)})
	case "agent_message":
		// The older form of item_completed AgentMessage; task_complete's last_agent_message
		// overrides it when it has the text.
		var e struct {
			Message string `json:"message"`
			Phase   string `json:"phase"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		if p.cur >= 0 && e.Phase == "final_answer" {
			t.Turns[p.cur].FinalText = e.Message
		}
	case "token_count":
		var e struct {
			RateLimits *rateLimits `json:"rate_limits"`
			Info       *struct {
				Last  *usage `json:"last_token_usage"`
				Total *struct {
					Total int64 `json:"total_tokens"`
				} `json:"total_token_usage"`
			} `json:"info"`
		}
		if json.Unmarshal(raw, &e) != nil {
			t.BadLines++
			return
		}
		if e.RateLimits != nil {
			t.Limits = append(t.Limits, e.RateLimits.readings(at)...)
		}
		if e.Info != nil && e.Info.Last != nil && e.Info.Total != nil {
			c := countRec{At: at, Turn: p.cur, Model: p.model, Effort: p.effort, Tier: p.tier, Last: *e.Info.Last, Total: e.Info.Total.Total}
			if p.cur >= 0 && t.Turns[p.cur].Model != "" {
				c.Model, c.Effort = t.Turns[p.cur].Model, t.Turns[p.cur].Effort
			}
			p.counts = append(p.counts, c)
		}
	default:
		t.Unknown["event_msg/"+head.Type]++
	}
}

// rollBack drops the last n turns that have a user message, and everything after the first
// of them, counting only turns not dropped already (the old way Codex rolled a thread back
// inside one file).
func (p *parser) rollBack(n int) {
	turns := p.t.Turns
	from := -1
	for i := len(turns) - 1; i >= 0 && n > 0; i-- {
		if turns[i].RolledBack || len(turns[i].Users) == 0 {
			continue
		}
		from = i
		n--
	}
	if from < 0 {
		return
	}
	for j := from; j < len(turns); j++ {
		turns[j].RolledBack = true
	}
}

func (p *parser) item(raw json.RawMessage, at time.Time) {
	t := p.t
	var e struct {
		Item struct {
			Type    string `json:"type"`
			Phase   string `json:"phase"`
			Status  string `json:"status"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Changes map[string]fileChange `json:"changes"`
			// CommandExecution
			ID       string          `json:"id"`
			Command  json.RawMessage `json:"command"`
			Cwd      string          `json:"cwd"`
			Output   string          `json:"aggregated_output"`
			ExitCode *int            `json:"exit_code"`
			Process  json.RawMessage `json:"process_id"`
		} `json:"item"`
	}
	if json.Unmarshal(raw, &e) != nil {
		t.BadLines++
		return
	}
	it := e.Item
	if it.Type == "EnteredReviewMode" && (p.cur < 0 || t.Turns[p.cur].Ended) {
		p.review = true
		return
	}
	if p.cur < 0 {
		return
	}
	tr := &t.Turns[p.cur]
	switch it.Type {
	case "UserMessage":
		u := userMsg{At: at}
		var parts []string
		for _, c := range it.Content {
			switch c.Type {
			case "text":
				parts = append(parts, c.Text)
			case "local_image", "image":
				u.Images++
			default:
				t.Unknown["item_completed/UserMessage/"+c.Type]++
			}
		}
		u.Text = strings.Join(parts, "\n")
		tr.Users = append(tr.Users, u)
	case "AgentMessage":
		if it.Phase == "final_answer" {
			var parts []string
			for _, c := range it.Content {
				if c.Text != "" {
					parts = append(parts, c.Text)
				}
			}
			tr.FinalText = strings.Join(parts, "\n")
		}
	case "FileChange":
		if p.seenChange("item_completed/FileChange", it.ID) {
			return
		}
		p.fileChanges(tr, "item_completed/FileChange/", it.Changes, it.Status == "" || it.Status == "completed")
	case "EnteredReviewMode":
		tr.Review = true
	case "CommandExecution":
		p.command(it.ID, it.Command, it.Cwd, it.Status, it.Output, it.ExitCode, at)
		if id := strings.Trim(string(it.Process), `"`); id != "" && id != "null" {
			p.jobEnded(id, it.Status, it.ExitCode, at)
		}
	case "McpToolCall", "SubAgentActivity", "CollabAgentToolCall", "ContextCompaction",
		"Reasoning", "FunctionCallOutput", "ExitedReviewMode":
		// Known, and carried by other records (the tool calls and their outputs, the reasoning
		// response_item, the compacted record), or by the turn itself (a review ends with it).
	default:
		kind := it.Type
		if kind == "" {
			kind = "(none)" // the payload has no item, or an item without a type
		}
		t.Unknown["item_completed/"+kind]++
	}
}

// fileChange is one entry of the changes map of a FileChange item or a patch_apply_end event.
type fileChange struct {
	Type     string  `json:"type"`
	Content  string  `json:"content"`
	Diff     string  `json:"unified_diff"`
	MovePath *string `json:"move_path"`
}

// seenChange reports whether the file changes of this record were already read, and
// remembers them. The two forms are kept apart: a FileChange item id is a UUID and a
// patch_apply_end call_id is the tool call's id, and no rollout shows them linked. An empty
// id is never a repeat.
func (p *parser) seenChange(form, id string) bool {
	if id == "" {
		return false
	}
	k := form + "\x00" + id
	if p.changed[k] {
		return true
	}
	if p.changed == nil {
		p.changed = map[string]bool{}
	}
	p.changed[k] = true
	return false
}

// fileChanges reads the changes of one applied patch into a turn, for both forms. Every path
// counts as an edit in Work, whatever the outcome: the design counts calls. Files and lines
// count only when the patch succeeded.
func (p *parser) fileChanges(tr *turnRec, unknownPrefix string, changes map[string]fileChange, ok bool) {
	paths := make([]string, 0, len(changes))
	for path := range changes {
		paths = append(paths, path)
	}
	sortStrings(paths)
	for _, path := range paths {
		c := changes[path]
		tr.Work = append(tr.Work, workCall{dir: xpath.Dir(fileURLPath(path)), edit: true})
		if c.MovePath != nil && *c.MovePath != "" {
			tr.Work = append(tr.Work, workCall{dir: xpath.Dir(fileURLPath(*c.MovePath)), edit: true})
		}
	}
	if !ok {
		return
	}
	for _, path := range paths {
		c := changes[path]
		tr.Files = appendUniq(tr.Files, path)
		if c.MovePath != nil && *c.MovePath != "" {
			tr.Files = appendUniq(tr.Files, *c.MovePath)
		}
		switch c.Type {
		case "add":
			tr.LinesAdded += countLines(c.Content)
		case "delete":
			tr.LinesRemoved += countLines(c.Content)
		default:
			if c.Type != "update" {
				p.t.Unknown[unknownPrefix+c.Type]++ // read as a diff all the same
			}
			a, r := diffLines(c.Diff)
			tr.LinesAdded += a
			tr.LinesRemoved += r
		}
	}
}

// command records the bead events of a finished shell command.
func (p *parser) command(id string, argv json.RawMessage, cwd, status, output string, exit *int, at time.Time) {
	t := p.t
	script, sh := shellScript(argv)
	if script == "" {
		return
	}
	if p.cur >= 0 {
		t.Turns[p.cur].Work = append(t.Turns[p.cur].Work, workCall{dir: beads.RunDirIn(sh, script, fileURLPath(cwd))})
	}
	res := &beads.Result{Output: output, Failed: (exit != nil && *exit != 0) || (status != "" && status != "completed")}
	var msg string
	if n := len(t.Usage); n > 0 && t.Usage[n-1].Turn == p.cur {
		msg = t.Usage[n-1].ResponseID
	}
	for _, ev := range beads.ParseIn(sh, script, fileURLPath(cwd), res) {
		ev.At, ev.ToolUseID, ev.MessageID = at, id, msg
		t.Beads = append(t.Beads, beadRec{ev: ev, turn: p.cur})
	}
}

// shellScript is the script a CommandExecution ran and the shell that reads it: the last
// argument of `<shell> -c` / `-lc`, the argument after `-Command` of a PowerShell
// (`<powershell|pwsh> [-NoProfile] -Command <script>`, docs/codex-format.md, Shell commands), else the arguments
// joined by spaces. A plain string is taken as it is.
func shellScript(raw json.RawMessage) (string, beads.Shell) {
	var argv []string
	if json.Unmarshal(raw, &argv) != nil {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s, beads.Posix
	}
	if script, ok := powershellScript(argv); ok {
		return script, beads.PowerShell
	}
	if n := len(argv); n >= 3 && (argv[n-2] == "-c" || argv[n-2] == "-lc") {
		return argv[n-1], beads.Posix
	}
	return strings.Join(argv, " "), beads.Posix
}

// utf8OutputPrefix is what Codex puts before a PowerShell script when it runs it
// (codex-rs/shell-command/src/powershell.rs); a rollout is not known to hold it, but it is
// not the user's command if one does.
const utf8OutputPrefix = "try { [Console]::OutputEncoding=[System.Text.Encoding]::UTF8 } catch {}\n"

// powershellScript is the script of a `powershell` / `pwsh` argv: the shell's own flags
// -NoLogo and -NoProfile, then -Command (or -c) and the script. Another flag, or none, is not
// a form Codex writes, and is left to the caller.
func powershellScript(argv []string) (string, bool) {
	if len(argv) < 3 {
		return "", false
	}
	exe := argv[0]
	if i := strings.LastIndexAny(exe, `\/`); i >= 0 {
		exe = exe[i+1:]
	}
	exe = strings.ToLower(exe)
	exe = strings.TrimSuffix(exe, ".exe")
	if exe != "powershell" && exe != "pwsh" {
		return "", false
	}
	for i := 1; i < len(argv)-1; i++ {
		switch strings.ToLower(argv[i]) {
		case "-nologo", "-noprofile":
		case "-command", "-c":
			script := strings.Join(argv[i+1:], " ")
			script = strings.TrimPrefix(strings.TrimLeft(script, " \t\r\n"), utf8OutputPrefix)
			return script, true
		default:
			return "", false
		}
	}
	return "", false
}

// fileURLPath is the path of a file:// URL; anything else is returned as it is. A Windows
// file URL carries its drive after a slash (file:///C:/Users/dev): that slash is not part of
// the path.
func fileURLPath(s string) string {
	if !strings.HasPrefix(s, "file://") {
		return s
	}
	p := strings.TrimPrefix(s, "file://")
	if u, err := url.Parse(s); err == nil {
		p = u.Path
	}
	if rest, ok := strings.CutPrefix(p, "/"); ok && xpath.IsWindows(rest) {
		return rest
	}
	return p
}

func (p *parser) responseItem(raw json.RawMessage, at time.Time) {
	t := p.t
	var r struct {
		Type      string          `json:"type"`
		Name      string          `json:"name"`
		CallID    string          `json:"call_id"`
		Arguments string          `json:"arguments"`
		Author    string          `json:"author"`
		Output    json.RawMessage `json:"output"`
		Content   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &r) != nil {
		t.BadLines++
		return
	}
	switch r.Type {
	case "custom_tool_call", "function_call":
		if p.cur >= 0 {
			tr := &t.Turns[p.cur]
			tr.ToolCalls++
			if tr.ToolsByName == nil {
				tr.ToolsByName = map[string]int64{}
			}
			tr.ToolsByName[r.Name]++
		}
		p.jobCall(r.Name, r.CallID, r.Arguments, at)
		switch r.Name {
		case "spawn_agent", "followup_task", "send_message", "interrupt_agent":
			var a struct {
				TaskName string `json:"task_name"`
				Model    string `json:"model"`
				Effort   string `json:"reasoning_effort"`
				Fork     string `json:"fork_turns"`
				Message  string `json:"message"`
				Target   string `json:"target"`
			}
			_ = json.Unmarshal([]byte(r.Arguments), &a)
			c := callRec{Name: r.Name, CallID: r.CallID, At: at, Turn: p.cur, TaskName: a.TaskName,
				Model: a.Model, Effort: a.Effort, Fork: a.Fork, Message: a.Message, Target: a.Target}
			if fernet(c.Message) {
				c.Message, c.Encrypted = "", true
			}
			t.Calls = append(t.Calls, c)
		}
	case "agent_message":
		own := t.Source.AgentPath
		if own == "" {
			own = "/root"
		}
		if r.Author == "" || r.Author == own {
			return
		}
		var parts []string
		for _, c := range r.Content {
			if c.Type == "encrypted_content" {
				return // a message whose text is only in the sender's call
			}
			if c.Text != "" {
				parts = append(parts, c.Text)
			}
		}
		t.Reports = append(t.Reports, reportRec{At: at, Author: r.Author, Text: strings.Join(parts, "\n"), Turn: p.cur})
	case "function_call_output":
		p.jobOutput(r.CallID, r.Output, at)
	case "message", "reasoning", "custom_tool_call_output", "additional_tools", "compaction",
		"web_search_call", "local_shell_call":
	default:
		t.Unknown["response_item/"+r.Type]++
	}
}

func (p *parser) finish() {
	// A call is taken from the token_count that reports it when the thread has no
	// token_usage_record, and, for the part of a resumed thread written before its first
	// record (Codex 0.137 and older reported calls only there), from the counts above that
	// record's line. Every count after the first record repeats a record and is ignored.
	// Codex repeats an event when nothing was billed in between, so one whose running total
	// did not change is skipped. The id is made from the thread's, so a copy of the file
	// bills once.
	counts := p.counts
	if len(p.t.Usage) > 0 {
		counts = counts[:p.countsBeforeRec]
	}
	var early []usageRec
	var prev int64 = -1
	for _, c := range counts {
		if c.Total == prev {
			continue
		}
		prev = c.Total
		early = append(early, usageRec{ResponseID: fmt.Sprintf("%s#token_count%d", p.t.Meta.ID, len(early)+1),
			At: c.At, Turn: c.Turn, Model: c.Model, Effort: c.Effort, Tier: c.Tier, Usage: c.Last})
	}
	if len(early) > 0 {
		p.t.Usage = append(early, p.t.Usage...)
		if len(early) < len(p.t.Usage) {
			sort.SliceStable(p.t.Usage, func(i, j int) bool {
				a, b := p.t.Usage[i], p.t.Usage[j]
				if !a.At.Equal(b.At) {
					return a.At.Before(b.At)
				}
				return a.ResponseID < b.ResponseID
			})
		}
	}
	if len(p.t.Unknown) == 0 {
		p.t.Unknown = nil
	}
}

func appendUniq(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func countLines(s string) int64 {
	if s == "" {
		return 0
	}
	n := int64(strings.Count(s, "\n"))
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// diffLines counts the added and removed lines of a unified diff. File headers (--- and
// +++ before the first hunk) are not lines.
func diffLines(d string) (added, removed int64) {
	inHunk := false
	for _, l := range strings.Split(d, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			inHunk = true
		case !inHunk && (strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---")):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	return added, removed
}

// fernet reports whether s is a Fernet token, as Codex stores the messages its agents send each
// other: URL-safe base64 of version byte 0x80, a timestamp, an IV, the ciphertext and an HMAC.
func fernet(s string) bool {
	if len(s) < 100 || !strings.HasPrefix(s, "gAAAAA") {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	return err == nil && len(b) >= 73 && b[0] == 0x80 && (len(b)-57)%16 == 0
}

// rateLimits is the rate_limits object of a token_count event.
type rateLimits struct {
	LimitID   string      `json:"limit_id"`
	Primary   *rateWindow `json:"primary"`
	Secondary *rateWindow `json:"secondary"`
	PlanType  string      `json:"plan_type"`
}

// rateWindow is one window of rate_limits.
type rateWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes int      `json:"window_minutes"`
	ResetsAt      *int64   `json:"resets_at"`
}

// readings turns the non-empty windows into readings. A window with neither a percentage
// nor a reset time says nothing and is skipped.
func (r *rateLimits) readings(at time.Time) []model.LimitReading {
	var out []model.LimitReading
	for _, w := range []*rateWindow{r.Primary, r.Secondary} {
		if w == nil || (w.UsedPercent == nil && w.ResetsAt == nil) {
			continue
		}
		lr := model.LimitReading{At: at, Limit: r.LimitID, WindowMinutes: w.WindowMinutes, UsedPercent: w.UsedPercent, Plan: r.PlanType}
		if w.ResetsAt != nil {
			lr.ResetsAt = time.Unix(*w.ResetsAt, 0).UTC()
		}
		out = append(out, lr)
	}
	return out
}
