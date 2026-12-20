package digest

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/terek/merlin/internal/beads"
	"github.com/terek/merlin/internal/model"
)

// shortFinalText is the length in characters under which a turn's final text is
// considered too short to stand alone and the previous text message is prepended.
const shortFinalText = 80

const syntheticModel = "<synthetic>"

// Result finalises a copy of the Builder's state: it prices the messages, aggregates the
// turns and flags abandoned branches. It does not change the Builder, so it may be called
// repeatedly while records keep arriving. Feeding a file in several parts gives the same
// Result as feeding it whole.
func (b *Builder) Result() *FileResult {
	res := &FileResult{
		Owners:          make(map[string][]string, len(b.owners)),
		Compactions:     slices.Clone(b.compactions),
		AgentSpawns:     slices.Clone(b.spawns),
		SpawnResults:    slices.Clone(b.spawnRes),
		Notifications:   slices.Clone(b.notes),
		Workflows:       slices.Clone(b.workflows),
		JobStarts:       slices.Clone(b.jobStarts),
		JobCalls:        slices.Clone(b.jobCalls),
		AgentsKilled:    slices.Clone(b.killed),
		CostStates:      slices.Clone(b.costStates),
		Recaps:          slices.Clone(b.recaps),
		PRs:             slices.Clone(b.prs),
		ForkContextRefs: slices.Clone(b.forkRefs),
		AITitle:         b.aiTitle,
		CustomTitle:     b.customTitle,
		AgentName:       b.agentName,
		LastPrompt:      b.lastPrompt,
		LastPromptLeaf:  b.lastLeaf,
		Slugs:           b.slugs.copy(),
		Cwds:            b.cwds.copy(),
		LastCwd:         b.lastCwd,
		GitBranches:     b.branches.copy(),
		Versions:        b.versions.copy(),
		Entrypoints:     b.entrypoints.copy(),
		SessionKinds:    b.kinds.copy(),
		SessionIDs:      b.sessionIDs.copy(),
		AgentIDs:        b.agentIDs.copy(),
		InheritedFrom:   b.inherited.copy(),
		FirstTimestamp:  b.first,
		LastTimestamp:   b.last,
		Counters:        b.counters,
	}
	for id, owners := range b.owners {
		res.Owners[id] = slices.Clone(owners)
	}
	if f := pickFork(b.forkedFrom, b.derivedFork); f != nil {
		c := *f
		res.ForkedFrom = &c
	}
	res.Diagnostics.BadLines = b.badLines
	if len(b.unknown) > 0 {
		res.Diagnostics.UnknownTypes = make(map[string]int64, len(b.unknown))
		for k, v := range b.unknown {
			res.Diagnostics.UnknownTypes[k] = v
		}
	}

	res.EndState = b.endState()
	res.Beads = b.beadEvents()
	res.Limits = slices.Clone(b.limits)
	billed := b.priceMessages(res)
	b.buildTurns(res, billed)
	b.compactionCalls(res)
	path := b.activePath()
	dropLeftCompactions(res, b.leftCompactions(path), b.turns)
	if ab := b.abandoned(path); ab != nil {
		for i := range res.Turns {
			res.Turns[i].Abandoned = ab[i]
		}
	}
	return res
}

// billedMsg is a priced message, kept for turn aggregation.
type billedMsg struct {
	st   *msgState
	cost model.ModelCost
	ok   bool // priced
}

// priceMessages prices every non-synthetic message and fills res.Messages, res.Cost and
// the unpriced-model list. It returns the billed messages by index into b.msgs
// (nil entries for synthetic ones).
func (b *Builder) priceMessages(res *FileResult) []*billedMsg {
	billed := make([]*billedMsg, len(b.msgs))
	var unpriced uniq
	for i, m := range b.msgs {
		if m.synthetic {
			res.Counters.SyntheticMessages++
			continue
		}
		name := m.model
		if name == "" {
			name = "(unknown)"
		}
		tok := m.usage.Tokens()
		mc, ok := b.pricer.Cost(name, tok, m.usage.IsFast())
		if !ok {
			unpriced.add(name)
			mc = model.ModelCost{Tokens: tok}
			res.Cost.AddUnpriced()
		} else {
			res.Cost.AddMessage(name, mc.Tokens, mc.USD)
			if m.truncated() {
				res.Cost.AddTruncated()
			}
		}
		var est float64
		if ok && m.truncated() {
			full := tok
			full.Output += truncatedOutputTokens
			if fc, ok := b.pricer.Cost(name, full, m.usage.IsFast()); ok {
				est = fc.USD - mc.USD
			}
		}
		turn := m.turn
		res.Messages = append(res.Messages, model.Message{
			ID: m.id, At: m.firstTS, Model: name, Turn: &turn, USD: mc.USD, Tokens: tok,
			Truncated: m.truncated(), EstimatedUSD: est, Unpriced: !ok, Fast: m.usage.IsFast(),
		})
		billed[i] = &billedMsg{st: m, cost: mc, ok: ok}
	}
	res.Diagnostics.UnpricedModels = unpriced.copy()
	return billed
}

// buildTurns converts the turn states into model turns.
func (b *Builder) buildTurns(res *FileResult, billed []*billedMsg) {
	res.Turns = make([]model.Turn, len(b.turns))
	for i := range b.turns {
		ts := &b.turns[i]
		t := model.Turn{
			Index: i, Epoch: ts.epoch, UUID: ts.uuid,
			StartedAt: ts.startedAt, EndedAt: ts.endedAt,
			Origin: ts.origin, UserText: ts.userText, Inbox: slices.Clone(ts.inbox), Queued: slices.Clone(ts.queued), Images: ts.images,
			Command: ts.command, GitBranch: ts.gitBranch, Interrupted: ts.interrupted,
		}
		switch {
		case ts.durationMs > 0:
			t.DurationMs = ts.durationMs
		case !ts.startedAt.IsZero() && ts.endedAt.After(ts.startedAt):
			t.DurationMs = ts.endedAt.Sub(ts.startedAt).Milliseconds()
		}

		var texts []string // texts of the turn's messages that have any, in order
		var files uniq
		work := workSet{}
		for _, mi := range ts.msgs {
			bm := billed[mi]
			if bm == nil {
				continue // synthetic
			}
			t.AssistantMessages++
			t.ContextTokens = bm.st.usage.ContextTokens()
			if bm.ok {
				t.Cost.AddMessage(bm.st.modelOrUnknown(), bm.cost.Tokens, bm.cost.USD)
				if bm.st.truncated() {
					t.Cost.AddTruncated()
				}
			} else {
				t.Cost.AddUnpriced()
			}
			t.ShellOutputBytes += bm.st.shellOut
			t.ShellCompressed += bm.st.rewritten
			for _, tu := range bm.st.tools {
				t.ToolCalls++
				if t.ToolsByName == nil {
					t.ToolsByName = make(map[string]int64)
				}
				t.ToolsByName[tu.name]++
				files.add(tu.file)
			}
			for _, c := range bm.st.work {
				work.add(c)
			}
			if w := msgWork(bm.st); len(w) > 0 {
				res.MsgWork = append(res.MsgWork, MessageWork{MessageID: bm.st.id, Dirs: w})
			}
			if txt := strings.Join(bm.st.texts, "\n"); strings.TrimSpace(txt) != "" {
				texts = append(texts, txt)
			}
		}
		t.FilesTouched = files.copy()
		t.WorkDirs = work.list()
		t.FinalText = finalText(texts)
		t.CostWithAgents = t.Cost.USD
		res.Turns[i] = t
	}
}

// truncatedOutputTokens is the expected number of output tokens missing from a truncated
// agent message's count (Assemble drops the estimate on main-agent messages): across the validation history the output gap per session regressed on the
// number of truncated messages with a slope of 667 to 688 tokens per message, R² 0.97
// (docs/validation.md, cause A).
const truncatedOutputTokens = 680

// truncated reports a message whose last line has a null stop_reason: Claude Code wrote the
// line before the response finished, so output_tokens is the count at that moment (median
// 2 to 4 tokens; docs/validation.md, cause A). Cache and input counts are complete.
func (m *msgState) truncated() bool { return m.stop == "" && !m.synthetic }

func (m *msgState) modelOrUnknown() string {
	if m.model == "" {
		return "(unknown)"
	}
	return m.model
}

// finalText is the last text message of a turn; when it is short and an earlier one
// exists, that one is prepended, separated by a blank line.
func finalText(texts []string) string {
	n := len(texts)
	if n == 0 {
		return ""
	}
	last := texts[n-1]
	if n > 1 && utf8.RuneCountInString(strings.TrimSpace(last)) < shortFinalText {
		return texts[n-2] + "\n\n" + last
	}
	return last
}

// activePath is the branch of the record tree the session ended on.
type activePath struct {
	on       map[string]struct{} // uuids of the ancestors of the last user/assistant record
	earliest int                 // position of the earliest of them
	last     int                 // position of the last user/assistant record
}

// activePath works out the path once for the turns and the compactions. It returns nil when
// there is nothing to decide.
//
// The active path is the set of ancestors of the last user/assistant record. Where the walk
// reaches a parent that is not in the file, or a boundary with no logical parent, it stops,
// and everything positioned before the last record reached counts as active: a broken chain
// must never mark history as abandoned. Where it reaches a genuine root (a typed prompt with
// no parent that is in the file) nothing before it is in doubt: every turn off the path is
// abandoned, those before the root too (a rewind to before the first prompt starts a second
// root).
//
// The boundary that "Summarize from here" or "Summarize up to here" in the /rewind menu
// writes (compactMetadata.messagesSummarized) has a logical parent that is not the end of
// the conversation. The conversation up to the record before the boundary is on the path
// too, when that record is the logical parent or comes after it.
func (b *Builder) activePath() *activePath {
	if b.lastConv == "" {
		return nil
	}
	p := &activePath{on: make(map[string]struct{}), earliest: -1}
	if n, ok := b.nodes[b.lastConv]; ok {
		p.last = n.pos
	}
	var summarized []string // boundaries on the path that name a record before them
	climb := func(u string) (root bool) {
		for {
			n, ok := b.nodes[u]
			if !ok {
				return false
			}
			if _, seen := p.on[u]; seen {
				return false
			}
			p.on[u] = struct{}{}
			if p.earliest < 0 || n.pos < p.earliest {
				p.earliest = n.pos
			}
			if n.summarized && n.before != "" {
				summarized = append(summarized, u)
			}
			if n.parent == "" {
				return n.root
			}
			u = n.parent
		}
	}
	rooted := climb(b.lastConv)
	for i := 0; i < len(summarized); i++ {
		n := b.nodes[summarized[i]]
		if b.descendsFrom(n.before, n.parent) {
			climb(n.before)
		}
	}
	if rooted {
		p.earliest = -1
	}
	return p
}

// descendsFrom reports whether the record uuid is anc or has it among its ancestors.
func (b *Builder) descendsFrom(uuid, anc string) bool {
	if anc == "" {
		return false
	}
	for steps := 0; steps <= len(b.nodes); steps++ {
		if uuid == anc {
			return true
		}
		n, ok := b.nodes[uuid]
		if !ok || n.parent == "" {
			return false
		}
		uuid = n.parent
	}
	return false
}

// abandoned flags the turns whose prompt lies on a branch the session rewound away from.
// A turn is abandoned when its prompt is not on the path and sits after the earliest active
// record.
func (b *Builder) abandoned(p *activePath) []bool {
	if p == nil {
		return nil
	}
	out := make([]bool, len(b.turns))
	for i := range b.turns {
		t := &b.turns[i]
		if t.promptPos < 0 || t.uuid == "" {
			continue
		}
		if _, on := p.on[t.uuid]; !on && t.promptPos > p.earliest {
			out[i] = true
		}
	}
	return out
}

// leftCompactions flags the compactions that happened on a branch the session rewound away
// from. It has the same tolerance as abandoned: a compaction is left behind only when its
// boundary and its summary (when it has one) are both off the path, the boundary sits after
// the earliest active record and before the last one, and the boundary's own ancestors lead
// back to the path (where the session branched). A boundary without a uuid, a chain that
// does not link the records, a parent that is missing, or a boundary at the end of the file
// keep the compaction. So does a boundary with no assistant record among its descendants
// (the summary hangs off the boundary): Claude Code writes the records of a /compact, and a
// prompt typed while it runs, with the record before the boundary as their parent, so the
// conversation continues around a compaction that did happen. A compaction nothing was done
// after cannot be told from one that was left, and it is kept. It returns nil when none is
// flagged.
func (b *Builder) leftCompactions(p *activePath) []bool {
	if p == nil {
		return nil
	}
	var out []bool
	var worked map[string]struct{} // uuids with an assistant record at or below them; built on first use
	for i, c := range b.compRefs {
		if c.uuid == "" || c.pos <= p.earliest || c.pos >= p.last {
			continue
		}
		if _, on := p.on[c.uuid]; on {
			continue
		}
		if _, on := p.on[c.summaryUUID]; on && c.summaryUUID != "" {
			continue
		}
		if !b.branchesFrom(p, c.uuid) {
			continue
		}
		if worked == nil {
			worked = b.assistantAncestors()
		}
		if _, ok := worked[c.uuid]; !ok {
			continue
		}
		if out == nil {
			out = make([]bool, len(b.compRefs))
		}
		out[i] = true
	}
	return out
}

// assistantAncestors returns the uuids of every record that has an assistant record at or
// below it in the node tree.
func (b *Builder) assistantAncestors() map[string]struct{} {
	out := make(map[string]struct{}, len(b.asst))
	for _, u := range b.asst {
		for steps := 0; steps <= len(b.nodes); steps++ {
			if _, done := out[u]; done {
				break
			}
			out[u] = struct{}{}
			n, ok := b.nodes[u]
			if !ok || n.parent == "" {
				break
			}
			u = n.parent
		}
	}
	return out
}

// branchesFrom reports whether the ancestors of a record reach the active path, or a genuine
// root of their own, before the chain ends or breaks.
func (b *Builder) branchesFrom(p *activePath, uuid string) bool {
	seen := map[string]struct{}{}
	for u := uuid; ; {
		n, ok := b.nodes[u]
		if !ok {
			return false
		}
		if n.parent == "" {
			return n.root // another genuine root: an older start the session rewound away from
		}
		if _, cycle := seen[u]; cycle {
			return false
		}
		seen[u] = struct{}{}
		if _, on := p.on[n.parent]; on {
			return true
		}
		u = n.parent
	}
}

// dropLeftCompactions removes the flagged compactions from the result and from the epoch of
// every turn: a compaction on a branch that was left is no compaction of the session. Its
// call is already priced, so the spend stays.
func dropLeftCompactions(res *FileResult, left []bool, turns []turnState) {
	if left == nil {
		return
	}
	kept := res.Compactions[:0:0]
	for i, c := range res.Compactions {
		if !left[i] {
			kept = append(kept, c)
		}
	}
	res.Compactions = kept
	for i := range res.Turns {
		dropped := 0
		for j := 0; j < turns[i].epoch && j < len(left); j++ {
			if left[j] {
				dropped++
			}
		}
		res.Turns[i].Epoch -= dropped
	}
}

// endState classifies how the file ends.
func (b *Builder) endState() model.EndState {
	if len(b.turns) == 0 {
		return model.EndUnknown
	}
	last := b.turns[len(b.turns)-1]
	if last.interrupted {
		return model.EndInterrupted
	}
	// A slash or shell command the model never answered (/model, /compact, !ls) was
	// handled by the harness itself: nothing is pending.
	if last.origin == model.OriginCommand && len(last.msgs) == 0 {
		return model.EndClean
	}
	switch b.tail {
	case tailAssistant:
		// The final line of an answer is often written before its stop_reason arrives
		// (it stays null in the file), so a last line that ends in text with no stop
		// reason is a finished answer too. A last line ending in a tool call or in
		// thinking is work in progress.
		if b.tailStop == "end_turn" || (b.tailStop == "" && b.tailText) {
			return model.EndClean
		}
		return model.EndMidTurn
	case tailRefused:
		return model.EndRefused
	case tailPrompt, tailToolResult:
		return model.EndMidTurn
	}
	return model.EndUnknown
}

// beadEvents returns the bead events of the Bash and PowerShell calls, including those of calls that have
// no result yet, with the calling message's id and turn.
func (b *Builder) beadEvents() []model.BeadEvent {
	calls := slices.Clone(b.beads)
	ids := make([]string, 0, len(b.bash))
	for id := range b.bash {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int {
		if c := b.bash[x].at.Compare(b.bash[y].at); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	})
	for _, id := range ids {
		call := b.bash[id]
		for _, ev := range beads.ParseIn(call.sh, call.script, call.cwd, nil) {
			ev.At, ev.ToolUseID = call.at, id
			calls = append(calls, beadCall{ev: ev, msg: call.msg})
		}
	}
	var out []model.BeadEvent
	for _, c := range calls {
		m := b.msgs[c.msg]
		turn := m.turn
		c.ev.MessageID, c.ev.Turn = m.id, &turn
		out = append(out, c.ev)
	}
	return out
}

// msgWork is the work dirs of one message's calls.
func msgWork(m *msgState) []model.WorkDir {
	w := workSet{}
	for _, c := range m.work {
		w.add(c)
	}
	return w.list()
}

// pickFork picks the fork marker: one a copied record carries wins over the derived-from
// record, whichever came first in the file.
func pickFork(explicit, derived *model.ForkRef) *model.ForkRef {
	if explicit != nil {
		return explicit
	}
	return derived
}
