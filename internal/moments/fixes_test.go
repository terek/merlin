package moments

import (
	"strings"
	"testing"
	"time"

	"github.com/terek/merlin/internal/model"
)

// hitsOf runs the catalog on the inputs and returns one moment's view.
func hitsOf(id string, in ...Input) MomentView {
	return view(BuildWith(Registry(), in, at(48*60), time.UTC), id)
}

func billed(m string) model.Cost {
	return model.Cost{USD: 1, ByModel: map[string]model.ModelCost{m: {USD: 1}}}
}

// A sub-agent started with the alias "sonnet" is billed on the model it really ran on.
func TestModelRoutingUsesBilledModel(t *testing.T) {
	d := session("a", model.KindInteractive, turn(0, 0, "go"))
	d.Messages = []model.Message{{ID: "m1", Model: "claude-opus-5-5", At: at(1)}}
	d.Agents = []model.Agent{{ID: "x", Kind: model.AgentSubagent, Model: "sonnet", StartedAt: at(2), SpawnTurn: ip(0),
		Cost: billed("claude-sonnet-5-5"), Turns: []model.AgentTurn{{Cost: billed("claude-sonnet-5-5")}}}}
	if got := hitsOf("model-routing", Input{Digest: d}).Hits; got != 1 {
		t.Errorf("model-routing: %d hits, want 1", got)
	}
}

func TestUnroutedAgentsUsesBilledModel(t *testing.T) {
	d := session("a", model.KindInteractive, turn(0, 0, "go"))
	d.Messages = []model.Message{{ID: "m1", Model: "claude-opus-5-5", At: at(1)}}
	for _, id := range []string{"a", "b"} { // alias "opus", billed on opus: on the main model
		d.Agents = append(d.Agents, model.Agent{ID: id, Kind: model.AgentSubagent, Model: "opus", StartedAt: at(2), SpawnTurn: ip(0), Cost: billed("claude-opus-5-5")})
	}
	// no model and no billed turns: unknown is not the main model
	d.Agents = append(d.Agents, model.Agent{ID: "u", Kind: model.AgentSubagent, StartedAt: at(2), SpawnTurn: ip(0)})
	c := newCorpus([]Input{{Digest: d}}, time.UTC)
	if ev := unroutedAgents(c); ev.Reason != "" {
		t.Errorf("two agents on the main model and one unknown: want no evidence (under 3), got %q", ev.Reason)
	}
	d.Agents = append(d.Agents, model.Agent{ID: "c", Kind: model.AgentSubagent, Model: "opus", StartedAt: at(2), SpawnTurn: ip(0), Cost: billed("claude-opus-5-5")})
	if ev := unroutedAgents(newCorpus([]Input{{Digest: d}}, time.UTC)); !strings.HasPrefix(ev.Reason, "3 subagents ran on the main") {
		t.Errorf("reason = %q, want 3 subagents", ev.Reason)
	}
}

// Claude Code records a typed /compact twice: the echo on a side branch, then the command.
func TestRewindIgnoresSlashCommandEcho(t *testing.T) {
	echo := turn(0, 0, "/compact")
	echo.Abandoned = true
	cmd := turn(1, 0, "/compact")
	cmd.Origin, cmd.Command = model.OriginCommand, "compact"
	real := turn(2, 10, "try another approach")
	real.Abandoned = true
	d := session("a", model.KindInteractive, echo, cmd, real)
	if got := hitsOf("rewind", Input{Digest: d}).Hits; got != 1 {
		t.Errorf("rewind: %d hits, want 1 (the real prompt only)", got)
	}
}

func TestGroundedPromptAtMention(t *testing.T) {
	for text, want := range map[string]int{
		"please read @ai/PROD.md and fix it": 1,
		"@../craft/x.ts is the file":         1,
		"mail me at a@b.com":                 0,
		"no files here":                      0,
	} {
		d := session("a", model.KindInteractive, turn(0, 0, text))
		if got := hitsOf("grounded-prompt", Input{Digest: d}).Hits; got != want {
			t.Errorf("%q: %d hits, want %d", text, got, want)
		}
	}
	d := session("a", model.KindInteractive, turn(0, 0, "see @specs/ARCH.md and @specs/ARCH.md and @ai/PROD.md"))
	v := hitsOf("grounded-prompt", Input{Digest: d})
	if v.Hits != 1 || v.Examples[0].Note != "attached 2 files with @" {
		t.Errorf("view = %+v", v)
	}
}

func TestWorktreesLinkedCheckout(t *testing.T) {
	d := session("a", model.KindInteractive, turn(0, 0, "go"))
	d.Cwd = "/home/dev/box/seat"
	if got := hitsOf("worktrees", Input{Digest: d}).Hits; got != 0 {
		t.Errorf("plain checkout: %d hits, want 0", got)
	}
	if got := hitsOf("worktrees", Input{Digest: d, Worktree: true}).Hits; got != 1 {
		t.Errorf("linked worktree: %d hits, want 1", got)
	}
}

// nightTurns: a prompt at minute 0, then three machine turns ending at the given minutes, then a prompt 10 h later.
func nightTurns(ends ...int) *model.SessionDigest {
	ts := []model.Turn{turn(0, 0, "go")}
	for i, e := range ends {
		m := turn(i+1, e-2, "")
		m.Origin = model.OriginScheduled
		m.EndedAt = at(e)
		ts = append(ts, m)
	}
	return session("a", model.KindInteractive, append(ts, turn(len(ends)+1, 600, "back"))...)
}

func TestNightShiftNeedsWorkAfterThePrompt(t *testing.T) {
	if got := hitsOf("night-shift", Input{Digest: nightTurns(5, 10, 20)}).Hits; got != 0 {
		t.Errorf("machine turns within 20 minutes: %d hits, want 0", got)
	}
	v := hitsOf("night-shift", Input{Digest: nightTurns(30, 100, 183)})
	if v.Hits != 1 || !strings.Contains(v.Examples[0].Note, "over 3 h") {
		t.Errorf("view = %+v", v)
	}
}
