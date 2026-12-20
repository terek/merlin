package moments

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/pricing"
	"github.com/terek/merlin/internal/xpath"
)

// Boris's detectors: harness features, automation, sensible parallelism.

func plansFirst(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			if countTools(t.ToolsByName, planTools) > 0 {
				emit(turnHit(s, t, "planned before editing"))
			}
		}
	})
}

func deliberateCompact(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, k := range s.D.Compactions {
			if k.Trigger != model.TriggerManual || !s.OwnSince(k.At) {
				continue
			}
			note := "compacted by hand"
			if k.PreTokens > 0 {
				note = fmt.Sprintf("compacted by hand at %dk tokens", k.PreTokens/1000)
			}
			turn := k.Turn
			emit(Hit{At: k.At, Session: s.Key(), Turn: &turn, Note: note})
		}
	})
}

func modelSwitch(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			if name := commandName(t.Command); t.Command != "" && contains(modelCommands, name) {
				emit(turnHit(s, t, "/"+name+" mid-session"))
			}
		}
	})
}

func customCommand(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			name := commandName(t.Command)
			switch {
			case t.Command != "" && name != "" && !builtinCommands[name]:
				emit(turnHit(s, t, "ran a command of your own"))
			case countTools(t.ToolsByName, skillTools) > 0:
				emit(turnHit(s, t, "the agent used a skill"))
			}
		}
	})
}

func buildsHarness(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			if countTools(t.ToolsByName, editTools) == 0 {
				continue
			}
			for _, f := range t.FilesTouched {
				if isHarnessFile(f) {
					emit(turnHit(s, t, "edited "+xpath.Base(f)))
					break
				}
			}
		}
	})
}

// isolationCalls is how many read-only calls make an agent's reading worth isolating.
const isolationCalls = 5

func contextIsolation(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, a := range s.Agents {
			if a.Kind != model.AgentSubagent || a.InheritsContext || a.Addressable {
				continue
			}
			reads := countTools(a.ToolsByName, readOnlyTools)
			explore := strings.EqualFold(a.AgentType, "Explore")
			if explore || (reads >= isolationCalls && countTools(a.ToolsByName, editTools) == 0) {
				emit(Hit{At: a.StartedAt, Session: s.Key(), Turn: a.SpawnTurn,
					Note: fmt.Sprintf("a subagent made %d call%s in its own context", a.ToolCalls, plural(int(a.ToolCalls)))})
			}
		}
	})
}

var prices = sync.OnceValue(pricing.Default)

// outputPrice is a model's output price, 0 when unknown.
func outputPrice(m string) float64 {
	if m == "" {
		return 0
	}
	_, p, ok := prices().Lookup(m)
	if !ok {
		return 0
	}
	return p.Output
}

func modelRouting(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		main := outputPrice(s.MainModel())
		if main == 0 {
			return
		}
		for _, a := range s.Agents {
			if a.Kind != model.AgentSubagent {
				continue
			}
			if p := outputPrice(workerModel(a)); p > 0 && p < main {
				emit(Hit{At: a.StartedAt, Session: s.Key(), Turn: a.SpawnTurn,
					Note: fmt.Sprintf("a subagent ran at %.0f%% of the main model's price", 100*p/main)})
			}
		}
	})
}

// The orchestrator: a session whose main thread ran on a premium model while sub-agents on a cheaper model made the
// edits, however many turns later they were briefed.
const orchAgentEdits = 3 // edit and shell calls the cheaper sub-agents made in the session, at least (and more than the main thread)

// topModel is the model that billed the most in the costs, "" when none.
func topModel(costs ...model.Cost) string {
	spend := map[string]float64{}
	for _, c := range costs {
		for m, v := range c.ByModel {
			spend[m] += v.USD
		}
	}
	best := ""
	for m, v := range spend {
		if best == "" || v > spend[best] || (v == spend[best] && m < best) {
			best = m
		}
	}
	return best
}

// workerModel is the model an agent really ran on: the one its turns were billed on, the alias it was
// started with ("sonnet") only when it has no billed turns.
func workerModel(a *model.Agent) string {
	costs := []model.Cost{a.Cost}
	for _, t := range a.Turns {
		costs = append(costs, t.Cost)
	}
	if m := topModel(costs...); m != "" {
		return m
	}
	return a.Model
}

// workCalls counts the edits and shell calls of a tool tally.
func workCalls(by map[string]int64) int64 {
	return countTools(by, editTools) + countTools(by, shellTools)
}

func orchestrator(c *Corpus, emit func(Hit)) {
	sonnet := sonnetModel()
	sp := outputPrice(sonnet)
	main := 0.0
	if sonnet == "" || sp == 0 {
		return
	}
	c.Interactive(func(s *Session) {
		mm := s.MainModel()
		if mm == "" {
			var costs []model.Cost
			for _, t := range s.Turns {
				costs = append(costs, t.Cost)
			}
			mm = topModel(costs...)
		}
		if main = outputPrice(mm); main <= sp {
			return
		}
		var own int64
		for _, t := range s.Turns {
			if !t.Abandoned {
				own += workCalls(t.ToolsByName)
			}
		}
		var edits int64
		var workers []*model.Agent
		for i := range s.Agents {
			a := s.Agents[i]
			if a.Kind != model.AgentSubagent || !s.OwnTurn(a.SpawnTurn) {
				continue
			}
			if p := outputPrice(workerModel(a)); p > 0 && p < main {
				edits += workCalls(a.ToolsByName)
				workers = append(workers, a)
			}
		}
		if edits < orchAgentEdits || edits <= own {
			return
		}
		// the days the workers were active: each of their turns, else their start
		seen := map[string]bool{}
		for _, a := range workers {
			if workCalls(a.ToolsByName) == 0 {
				continue
			}
			ats := []time.Time{a.StartedAt}
			for _, t := range a.Turns {
				ats = append(ats, t.StartedAt)
			}
			for _, at := range ats {
				d := at.In(c.Loc).Format(time.DateOnly)
				if at.IsZero() || seen[d] {
					continue
				}
				seen[d] = true
				emit(Hit{At: at, Session: s.Key(), Turn: a.SpawnTurn,
					Note: fmt.Sprintf("sub-agents on a cheaper model made %d edits and shell calls, the main thread %d", edits, own)})
			}
		}
	})
}

// attendedGap: turns of one session less than this apart count as one stretch of work.
const attendedGap = 5 * time.Minute

func parallelSessions(c *Corpus, emit func(Hit)) {
	// Each session's work as stretches of turns, then one sweep per local day.
	byDay := map[string][]interval{}
	var days []string
	c.Interactive(func(s *Session) {
		var cur *interval
		flush := func() {
			if cur != nil {
				day := cur.from.In(c.Loc).Format(time.DateOnly)
				if _, ok := byDay[day]; !ok {
					days = append(days, day)
				}
				byDay[day] = append(byDay[day], *cur)
			}
		}
		for _, t := range s.Turns {
			if t.StartedAt.IsZero() {
				continue
			}
			e := end(t)
			if cur != nil && t.StartedAt.Sub(cur.to) <= attendedGap {
				if e.After(cur.to) {
					cur.to = e
				}
				continue
			}
			flush()
			cur = &interval{from: t.StartedAt, to: e, owner: s.D.Harness + "/" + s.D.ID, ref: turnHit(s, t, "")}
		}
		flush()
	})
	for _, day := range days {
		n, at := peak(byDay[day])
		if n >= 2 {
			h := at.ref
			h.At = at.from
			h.Note = fmt.Sprintf("%d session%s working at once", n, plural(n))
			emit(h)
		}
	}
}

func worktrees(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			if countTools(t.ToolsByName, worktreeTools) > 0 {
				emit(turnHit(s, t, "the agent moved into a worktree"))
				return
			}
		}
		if s.Worktree {
			emit(Hit{At: s.D.StartedAt, Session: s.Key(), Note: "the session ran in a worktree"})
			return
		}
		for _, d := range append([]string{s.D.Cwd}, s.D.Cwds...) {
			for _, w := range worktreeDirs {
				if strings.Contains(xpath.Slash(d), w) {
					emit(Hit{At: s.D.StartedAt, Session: s.Key(), Note: "the session ran in a worktree"})
					return
				}
			}
		}
	})
}

func backgroundAgents(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, a := range s.Agents {
			if a.Background && a.Kind == model.AgentSubagent {
				emit(Hit{At: a.StartedAt, Session: s.Key(), Turn: a.SpawnTurn, Note: "an agent ran in the background"})
			}
		}
	})
}

func automation(c *Corpus, emit func(Hit)) {
	// Scripted sessions: one hit per local day, so a script that runs a thousand times is
	// still one moment a day.
	perDay := map[string]int{}
	first := map[string]*Session{}
	var days []string
	for _, s := range c.Sessions {
		if !s.Scripted() || s.D.StartedAt.IsZero() {
			continue
		}
		day := s.D.StartedAt.In(c.Loc).Format(time.DateOnly)
		if perDay[day] == 0 {
			days = append(days, day)
			first[day] = s
		}
		perDay[day]++
	}
	for _, day := range days {
		s := first[day]
		emit(Hit{At: s.D.StartedAt, Session: s.Key(), Note: fmt.Sprintf("%d scripted run%s that day", perDay[day], plural(perDay[day]))})
	}
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			switch {
			case t.Origin == model.OriginScheduled:
				emit(turnHit(s, t, "a scheduled run"))
			case countTools(t.ToolsByName, scheduleTools) > 0:
				emit(turnHit(s, t, "scheduled a later run"))
			}
		}
	})
}

func shipsPR(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, p := range s.D.PRs {
			at := p.At
			if at.IsZero() {
				at = s.D.LastActivityAt
			}
			if !s.OwnSince(at) {
				continue
			}
			note := "linked a pull request"
			if p.Number > 0 {
				note = fmt.Sprintf("pull request #%d", p.Number)
			}
			emit(Hit{At: at, Session: s.Key(), Note: note})
		}
	})
}

func mcpTools(c *Corpus, emit func(Hit)) {
	c.Interactive(func(s *Session) {
		for _, t := range s.Turns {
			var n int64
			for k, v := range t.ToolsByName {
				if isMCP(k) {
					n += v
				}
			}
			if n > 0 {
				emit(turnHit(s, t, fmt.Sprintf("%d MCP tool call%s", n, plural(int(n)))))
			}
		}
	})
}

// Symptoms.

func autoCompactions(c *Corpus) Evidence {
	auto, cold := 0, 0
	var best pick
	c.Interactive(func(s *Session) {
		k := 0
		var first *model.Compaction
		for i := range s.D.Compactions {
			x := &s.D.Compactions[i]
			if x.Trigger == model.TriggerAuto && s.OwnSince(x.At) {
				k++
				if first == nil {
					first = x
				}
				if x.Call != nil && x.Call.Cache == model.CacheCold {
					cold++
				}
			}
		}
		auto += k
		if first != nil {
			h := Hit{At: first.At, Session: s.Key()}
			if first.Turn >= 0 {
				h.Turn = intPtr(first.Turn)
			}
			best.offer(k, h)
		}
	})
	switch {
	case auto == 0:
		return Evidence{}
	case cold > 0:
		return Evidence{Reason: fmt.Sprintf("Auto-compaction kicked in %d time%s, %d of them on a cold cache (the whole context paid at full price).", auto, plural(auto), cold), Example: best.example()}
	default:
		return Evidence{Reason: fmt.Sprintf("Auto-compaction kicked in %d time%s.", auto, plural(auto)), Example: best.example()}
	}
}

func unroutedAgents(c *Corpus) Evidence {
	n := 0
	var best pick
	c.Interactive(func(s *Session) {
		main := s.MainModel()
		if main == "" {
			return
		}
		k := 0
		var first *model.Agent
		for _, a := range s.Agents {
			if m := workerModel(a); a.Kind == model.AgentSubagent && m != "" && m == main {
				k++
				if first == nil {
					first = a
				}
			}
		}
		n += k
		if first != nil {
			h := Hit{At: first.StartedAt, Session: s.Key(), Turn: first.SpawnTurn}
			if h.At.IsZero() {
				h.At = s.D.StartedAt
			}
			best.offer(k, h)
		}
	})
	if n < 3 {
		return Evidence{}
	}
	return Evidence{Reason: fmt.Sprintf("%d subagent%s ran on the main session's model.", n, plural(n)), Example: best.example()}
}

// repeatedPrompt is how often the same prompt must be typed to suggest a command.
const repeatedPrompt = 3

func repeatedPrompts(c *Corpus) Evidence {
	seen := map[string]int{}
	c.Interactive(func(s *Session) {
		s.HumanTurns(func(t, _ *model.Turn) {
			if p := norm(t.UserText); len(p) >= 20 {
				seen[p]++
			}
		})
	})
	// the most typed prompt; ties go to the alphabetically first, so the output does not
	// depend on map order
	most, text := 0, ""
	for p, n := range seen {
		if n > most || (n == most && p < text) {
			most, text = n, p
		}
	}
	if most < repeatedPrompt {
		return Evidence{}
	}
	var best pick
	c.Interactive(func(s *Session) {
		k := 0
		var first *model.Turn
		s.HumanTurns(func(t, _ *model.Turn) {
			if norm(t.UserText) == text {
				k++
				if first == nil {
					first = t
				}
			}
		})
		if first != nil {
			best.offer(k, turnHit(s, first, ""))
		}
	})
	return Evidence{Reason: fmt.Sprintf("You typed the same prompt %d times.", most), Example: best.example()}
}
