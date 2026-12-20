package codex

import (
	"testing"

	"github.com/terek/merlin/internal/model"
)

// compactTurn is a /compact turn: no user message, a call that writes the summary.
func (r *rollout) compactTurn(sec int, id string) *rollout {
	return r.start(sec, id, "", "").ctx(sec, id, "m", nil).
		usage(sec+1, id+"-call", id, 3000, 2900, 300).
		add(sec+1, "compacted", map[string]any{"compaction_response_id": id + "-call", "window_number": 1}).
		done(sec+2, id)
}

func epochs(d *model.SessionDigest) []int {
	var out []int
	for _, tr := range d.Turns {
		out = append(out, tr.Epoch)
	}
	return out
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A compaction on a branch the user went back from is no compaction of the session: it is
// not listed and no turn counts it. Its call stays a message, in every cost.
func TestCompactionOnALeftBranchIsNoCompaction(t *testing.T) {
	file := func(rollback bool) *rollout {
		r := newRollout(t).meta("P", "P", "cli", nil).turn(1, "p1").compactTurn(10, "c0").turn(20, "p2").
			compactTurn(30, "c1").turn(40, "p3")
		if rollback {
			r.event(50, map[string]any{"type": "thread_rolled_back", "num_turns": 2})
		}
		return r.turn(60, "q")
	}
	kept := t.TempDir()
	file(false).write(kept, "rollout-01-P.jsonl")
	dk := build(t, kept, "P")
	left := t.TempDir()
	file(true).write(left, "rollout-01-P.jsonl")
	dl := build(t, left, "P")

	expect(t, dl, "p1 c0 (p2) (c1) (p3) q", "p1-call c0-call p2-call c1-call p3-call q-call")
	if len(dk.Compactions) != 2 || len(dl.Compactions) != 1 || dl.Compactions[0].MessageID != "c0-call" {
		t.Fatalf("compactions: kept %+v, left %+v", dk.Compactions, dl.Compactions)
	}
	if got, want := epochs(dl), []int{0, 0, 1, 1, 1, 1}; !sameInts(got, want) {
		t.Errorf("epochs = %v, want %v", got, want)
	}
	if got, want := epochs(dk), []int{0, 0, 1, 1, 2, 2}; !sameInts(got, want) {
		t.Errorf("epochs without the rollback = %v, want %v", got, want)
	}
	if !near(dl.Cost.USD, dk.Cost.USD) || len(dl.Messages) != len(dk.Messages) {
		t.Errorf("cost %+v / %d messages, kept %+v / %d", dl.Cost, len(dl.Messages), dk.Cost, len(dk.Messages))
	}
}

// A compaction in a turn that was not rolled back, before the point gone back to, stays.
func TestCompactionBeforeTheRollbackPointStays(t *testing.T) {
	home := t.TempDir()
	newRollout(t).meta("P", "P", "cli", nil).turn(1, "p1").compactTurn(10, "c0").turn(20, "p2").turn(30, "p3").
		event(40, map[string]any{"type": "thread_rolled_back", "num_turns": 2}).turn(50, "q").
		write(home, "rollout-01-P.jsonl")
	d := build(t, home, "P")
	expect(t, d, "p1 c0 (p2) (p3) q", "p1-call c0-call p2-call p3-call q-call")
	if len(d.Compactions) != 1 || d.Compactions[0].Turn != 1 {
		t.Errorf("compactions = %+v", d.Compactions)
	}
	if got, want := epochs(d), []int{0, 0, 1, 1, 1}; !sameInts(got, want) {
		t.Errorf("epochs = %v, want %v", got, want)
	}
}

// A compaction that belongs to no turn is kept.
func TestCompactionWithoutATurnStays(t *testing.T) {
	home := t.TempDir()
	newRollout(t).meta("P", "P", "cli", nil).
		add(1, "compacted", map[string]any{"compaction_response_id": "resp-early", "window_number": 1}).
		turn(10, "p1").turn(20, "p2").
		event(30, map[string]any{"type": "thread_rolled_back", "num_turns": 1}).turn(40, "q").
		write(home, "rollout-01-P.jsonl")
	d := build(t, home, "P")
	expect(t, d, "p1 (p2) q", "p1-call p2-call q-call")
	if len(d.Compactions) != 1 || d.Compactions[0].Turn != -1 {
		t.Errorf("compactions = %+v", d.Compactions)
	}
	if got, want := epochs(d), []int{1, 1, 1}; !sameInts(got, want) {
		t.Errorf("epochs = %v, want %v", got, want)
	}
}
