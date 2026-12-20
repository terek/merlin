package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/terek/merlin/internal/model"
)

func TestThreadSegments(t *testing.T) {
	home := t.TempDir()
	first := newRollout(t).meta("root", "root", "cli", nil).
		start(1, "one", "", "").ctx(2, "one", "m", nil).
		user(3, "First", 0).usage(4, "response-1", "one", 100, 0, 10).done(5, "one")
	first.write(home, "rollout-01-root.jsonl")
	second := newRollout(t).meta("root", "root", "cli", nil)
	// Repeated records retain their original bytes, including ordinal.
	second.recs = append(second.recs, first.recs[1:]...)
	second.start(6, "two", "", "").ctx(7, "two", "m", nil).
		user(8, "Second", 0).usage(9, "response-2", "two", 200, 0, 20).
		usage(10, "response-2", "two", 200, 0, 20).done(11, "two")
	path := second.write(home, "rollout-02-root_other.jsonl")
	newRollout(t).meta("root", "root", "cli", nil).write(home, "rollout-03-root_empty.jsonl")
	newRollout(t).meta("child", "root", spawnSource("root", "/root/child", "child", 1), nil).
		start(12, "child-turn", "one", "spawn").ctx(13, "child-turn", "m", nil).
		usage(14, "response-3", "child-turn", 300, 0, 30).done(15, "child-turn").
		write(home, "rollout-04-child.jsonl")
	h := New(home, fakePricer{})
	disc, err := h.Discover()
	if err != nil || len(disc.Sessions) != 1 || len(disc.Warnings) != 0 {
		t.Fatalf("discovery: %+v, %v", disc, err)
	}
	s := disc.Sessions[0]
	if len(s.Fingerprint) != 4 {
		t.Fatalf("fingerprint: %+v", s.Fingerprint)
	}
	d, err := h.Build(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Turns) != 2 || len(d.Agents) != 1 || len(d.Messages) != 3 {
		t.Fatalf("turns=%+v agents=%+v messages=%+v", d.Turns, d.Agents, d.Messages)
	}
	if d.Turns[0].UserText != "First" || d.Turns[1].UserText != "Second" {
		t.Fatalf("turn order: %+v", d.Turns)
	}
	// Without the third, empty file the second is the current branch: turn one was copied into it.
	if got := shape(build(t, copyOnly(t, first, second), "root")); got != "one two" {
		t.Fatalf("a copied turn is on the branch of the file it was copied into: %s", got)
	}
	if !near(d.Cost.USD, 0.0012) {
		t.Fatalf("cost: %+v", d.Cost)
	}
	again, err := h.Build(s)
	if err != nil || !reflect.DeepEqual(d, again) {
		t.Fatalf("build is not deterministic: %v", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	changed, err := h.Discover()
	if err != nil || reflect.DeepEqual(s.Fingerprint, changed.Sessions[0].Fingerprint) {
		t.Fatalf("segment change did not invalidate fingerprint: %v", err)
	}
}

func TestThreadSegmentConflictingSession(t *testing.T) {
	home := t.TempDir()
	newRollout(t).meta("root", "root", "cli", nil).start(1, "one", "", "").
		ctx(2, "one", "m", nil).usage(3, "good", "one", 100, 0, 10).
		write(home, "rollout-01-root.jsonl")
	newRollout(t).meta("root", "other", "cli", nil).start(4, "two", "", "").
		ctx(5, "two", "m", nil).usage(6, "wrong", "two", 200, 0, 20).
		write(home, "rollout-02-root.jsonl")
	h := New(home, fakePricer{})
	disc, err := h.Discover()
	if err != nil || len(disc.Sessions) != 1 || len(disc.Warnings) != 1 || len(disc.Sessions[0].Fingerprint) != 1 {
		t.Fatalf("discovery: %+v, %v", disc, err)
	}
	d, err := h.Build(disc.Sessions[0])
	if err != nil || len(d.Messages) != 1 || d.Messages[0].ID != "good" {
		t.Fatalf("conflicting usage was included: %+v, %v", d, err)
	}
}

func TestSegmentReplayRestoresTurnAndTier(t *testing.T) {
	home := t.TempDir()
	first := newRollout(t).meta("root", "root", "cli", nil).
		event(1, map[string]any{"type": "thread_settings_applied", "thread_settings": map[string]any{"model": "m", "service_tier": "priority"}}).
		start(2, "one", "", "").ctx(3, "one", "m", nil).usage(4, "first", "one", 100, 0, 10).done(5, "one").
		event(6, map[string]any{"type": "thread_settings_applied", "thread_settings": map[string]any{"model": "m2", "service_tier": "default"}}).
		start(7, "two", "", "").ctx(8, "two", "m2", nil).done(9, "two")
	first.write(home, "rollout-01-root.jsonl")
	second := newRollout(t).meta("root", "root", "cli", nil)
	second.recs = append(second.recs, first.recs[1:4]...)
	second.usage(10, "later", "", 100, 0, 10).write(home, "rollout-02-root.jsonl")
	d := build(t, home, "root")
	if len(d.Turns) != 2 || len(d.Messages) != 2 {
		t.Fatalf("turns=%+v messages=%+v", d.Turns, d.Messages)
	}
	if d.Messages[1].Model != "m" || !d.Messages[1].Fast || (d.Messages[1].Turn == nil || *d.Messages[1].Turn != 0) {
		t.Fatalf("replayed state was not restored: %+v", d.Messages[1])
	}
}

// ---- rollbacks and forks, as Codex writes them ----------------------------------------------
//
// A rollback writes a new file, rollout-<ts>-<thread>_<rollout id>.jsonl, with the thread's
// session_meta and a history_base naming the file and the ordinal where the thread was cut; its
// ordinals resume at the cut. A fork has a thread of its own and a history_base into a file of
// its source.

// turn adds the five records of one turn: start, context, prompt, one call, end. The prompt is
// "<id> text", the call "<id>-call".
func (r *rollout) turn(sec int, id string) *rollout {
	return r.start(sec, id, "", "user").ctx(sec, id, "m", nil).user(sec, id+" text", 0).
		usage(sec, id+"-call", id, 100, 0, 10).done(sec, id)
}

// number gives the records ordinals from first on, as a file resumed at a cut numbers them.
func (r *rollout) number(first int) *rollout {
	for i, rec := range r.recs {
		rec["ordinal"] = first + i
	}
	return r
}

// base is the extra session_meta fields of a thread whose history starts in another file: the
// byte offset is the true one, of the first record in that file with an ordinal of cut or more.
func base(t *testing.T, path, rolloutID string, cut int) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var off int64
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		var env envelope
		if json.Unmarshal(line, &env) == nil && env.Ordinal != nil && *env.Ordinal >= int64(cut) {
			break
		}
		off += int64(len(line))
	}
	return map[string]any{"history_base": map[string]any{"thread_id": rolloutID, "end_ordinal_exclusive": cut, "end_byte_offset": off}}
}

// shape lists the turns' ids, those left behind in parentheses.
func shape(d *model.SessionDigest) string {
	var out []string
	for _, tr := range d.Turns {
		if tr.Abandoned {
			out = append(out, "("+tr.UUID+")")
		} else {
			out = append(out, tr.UUID)
		}
	}
	return strings.Join(out, " ")
}

func callIDs(d *model.SessionDigest) string {
	var out []string
	for _, m := range d.Messages {
		out = append(out, m.ID)
	}
	return strings.Join(out, " ")
}

func expect(t *testing.T, d *model.SessionDigest, turns, calls string) {
	t.Helper()
	if got := shape(d); got != turns {
		t.Errorf("turns = %s, want %s", got, turns)
	}
	if got := callIDs(d); got != calls {
		t.Errorf("calls = %s, want %s", got, calls)
	}
}

// writeP writes thread P's first file: turns p1 (ordinals 1-5) and p2 (6-10).
func writeP(t *testing.T, home string) string {
	return newRollout(t).meta("P", "P", "cli", nil).turn(1, "p1").turn(10, "p2").
		write(home, "rollout-01-P.jsonl")
}

func TestRollbackMarksTurnsLeftBehind(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).turn(20, "q2").number(6).
		write(home, "rollout-02-P_P2.jsonl")
	d := build(t, home, "P")
	expect(t, d, "p1 (p2) q2", "p1-call p2-call q2-call")
	if d.Stats.HumanTurns != 2 || d.Title != "p1 text" || d.EndState != model.EndClean || !near(d.Cost.USD, 3*0.00020) {
		t.Errorf("stats=%+v title=%q end=%s cost=%+v", d.Stats, d.Title, d.EndState, d.Cost)
	}
}

func TestForkBeforeRollbackKeepsItsHistory(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	newRollout(t).meta("F", "F", "cli", mergeMeta(map[string]any{"forked_from_id": "P"}, base(t, first, "P", 11))).
		turn(20, "f1").number(11).write(home, "rollout-02-F.jsonl")
	newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).turn(30, "q2").number(6).
		write(home, "rollout-03-P_P2.jsonl")
	d := build(t, home, "F")
	expect(t, d, "p1 p2 f1", "p1-call p2-call f1-call")
	if f := d.Lineage.ForkedFrom; f == nil || f.SessionID != "P" || f.MessageUUID != "p2" {
		t.Errorf("forkedFrom = %+v", f)
	}
	expect(t, build(t, home, "P"), "p1 (p2) q2", "p1-call p2-call q2-call")
}

func TestForkAfterRollbackInheritsTheNewBranch(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	second := newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).turn(20, "q2").number(6).
		write(home, "rollout-02-P_P2.jsonl")
	// The fork's base is the thread's second file, whose rollout id is no thread id.
	newRollout(t).meta("G", "G", "cli", mergeMeta(map[string]any{"forked_from_id": "P"}, base(t, second, "P2", 12))).
		turn(30, "g1").number(12).write(home, "rollout-03-G.jsonl")
	d := build(t, home, "G")
	expect(t, d, "p1 q2 g1", "p1-call q2-call g1-call")
	if f := d.Lineage.ForkedFrom; f == nil || f.MessageUUID != "q2" {
		t.Errorf("forkedFrom = %+v", f)
	}
	if len(d.Diagnostics.UnknownTypes) != 0 {
		t.Errorf("unknown = %v", d.Diagnostics.UnknownTypes)
	}
}

func TestForkRolledBackIntoWhatItInherited(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	// F inherits p1 and p2 and runs f1; then it is rolled back to before p2, a cut in P's file.
	newRollout(t).meta("F", "F", "cli", mergeMeta(map[string]any{"forked_from_id": "P"}, base(t, first, "P", 11))).
		turn(20, "f1").number(11).write(home, "rollout-02-F.jsonl")
	newRollout(t).meta("F", "F", "cli", mergeMeta(map[string]any{"forked_from_id": "P"}, base(t, first, "P", 6))).
		turn(30, "f2").number(6).write(home, "rollout-03-F_F2.jsonl")
	d := build(t, home, "F")
	expect(t, d, "p1 (p2) (f1) f2", "p1-call p2-call f1-call f2-call")
	if f := d.Lineage.ForkedFrom; f == nil || f.MessageUUID != "p2" {
		t.Errorf("forkedFrom = %+v", f)
	}
}

func TestTwoRollbacks(t *testing.T) {
	home := t.TempDir()
	first := newRollout(t).meta("P", "P", "cli", nil).turn(1, "p1").turn(10, "p2").turn(20, "p3").
		write(home, "rollout-01-P.jsonl")
	// Rolled back to before p3, then to before p2, which is before the first cut.
	newRollout(t).meta("P", "P", "cli", base(t, first, "P", 11)).turn(30, "q3").number(11).
		write(home, "rollout-02-P_P2.jsonl")
	newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).turn(40, "r2").number(6).
		write(home, "rollout-03-P_P3.jsonl")
	expect(t, build(t, home, "P"), "p1 (p2) (p3) (q3) r2", "p1-call p2-call p3-call q3-call r2-call")
}

// copyOnly is a home with just a thread's first file and one that repeats its records.
func copyOnly(t *testing.T, first, second *rollout) string {
	home := t.TempDir()
	first.write(home, "rollout-01-root.jsonl")
	second.write(home, "rollout-02-root_other.jsonl")
	return home
}

func TestForkOfAThreadRolledBackManyTimes(t *testing.T) {
	home := t.TempDir()
	// Each file keeps the first turn of the one before it and drops the second, so the fork's
	// history runs through twelve files.
	path, rid, want := "", "P", ""
	for i := range 12 {
		extra := map[string]any(nil)
		first := 0
		if i > 0 {
			first = 5*i + 1
			extra = base(t, path, rid, first)
			rid = fmt.Sprintf("P%d", i)
		}
		keep, drop := fmt.Sprintf("k%d", i), fmt.Sprintf("d%d", i)
		name := fmt.Sprintf("rollout-%02d-P_%s.jsonl", i+1, rid)
		if i == 0 {
			name = "rollout-01-P.jsonl"
		}
		path = newRollout(t).meta("P", "P", "cli", extra).turn(20*i+1, keep).turn(20*i+10, drop).
			number(first).write(home, name)
		want += keep + " "
	}
	newRollout(t).meta("F", "F", "cli", mergeMeta(map[string]any{"forked_from_id": "P"}, base(t, path, rid, 61))).
		turn(900, "f1").number(61).write(home, "rollout-99-F.jsonl")
	if got := shape(build(t, home, "F")); got != want+"f1" {
		t.Errorf("turns = %s, want %sf1", got, want)
	}
}

func TestRollbackIntoASecondFile(t *testing.T) {
	home := t.TempDir()
	first := newRollout(t).meta("P", "P", "cli", nil).turn(1, "p1").turn(10, "p2").
		write(home, "rollout-01-P.jsonl")
	second := newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).turn(20, "q2").turn(30, "q3").number(6).
		write(home, "rollout-02-P_P2.jsonl")
	// Rolled back again, to before q3: the base is the second file.
	newRollout(t).meta("P", "P", "cli", base(t, second, "P2", 12)).turn(40, "r3").number(12).
		write(home, "rollout-03-P_P3.jsonl")
	expect(t, build(t, home, "P"), "p1 (p2) q2 (q3) r3", "p1-call p2-call q2-call q3-call r3-call")
}

func TestRollbackOfTheFirstTurn(t *testing.T) {
	home := t.TempDir()
	writeP(t, home)
	// Nothing is kept: the new file has no history_base and numbers from 0.
	newRollout(t).meta("P", "P", "cli", nil).turn(20, "q1").write(home, "rollout-02-P_P2.jsonl")
	d := build(t, home, "P")
	expect(t, d, "(p1) (p2) q1", "p1-call p2-call q1-call")
	if d.Title != "q1 text" || d.Stats.HumanTurns != 1 {
		t.Errorf("title=%q stats=%+v", d.Title, d.Stats)
	}
}

func TestRollbackAndNothingAfter(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).number(6).write(home, "rollout-02-P_P2.jsonl")
	d := build(t, home, "P")
	expect(t, d, "p1 (p2)", "p1-call p2-call")
	if d.Stats.HumanTurns != 1 || d.EndState != model.EndClean {
		t.Errorf("stats=%+v end=%s", d.Stats, d.EndState)
	}
}

func TestRollbackAllLeavesTheTitle(t *testing.T) {
	home := t.TempDir()
	writeP(t, home)
	newRollout(t).meta("P", "P", "cli", nil).write(home, "rollout-02-P_P2.jsonl")
	d := build(t, home, "P")
	if shape(d) != "(p1) (p2)" || d.Title != "p1 text" || d.Stats.HumanTurns != 0 || d.EndState != model.EndUnknown {
		t.Errorf("shape=%s title=%q stats=%+v end=%s", shape(d), d.Title, d.Stats, d.EndState)
	}
}

func TestMissingHistoryBaseMarksNothing(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	newRollout(t).meta("P", "P", "cli", base(t, first, "gone", 6)).turn(20, "q2").number(6).
		write(home, "rollout-02-P_P2.jsonl")
	newRollout(t).meta("P", "P", "cli", base(t, first, "gone", 6)).turn(30, "r2").number(6).
		write(home, "rollout-03-P_P3.jsonl")
	d := build(t, home, "P")
	expect(t, d, "p1 p2 q2 r2", "p1-call p2-call q2-call r2-call")
	if n := d.Diagnostics.UnknownTypes["fork/history_base_missing"]; n != 1 {
		t.Errorf("missing counted %d times: %v", n, d.Diagnostics.UnknownTypes)
	}
}

func TestThreadRolledBack(t *testing.T) {
	home := t.TempDir()
	r := newRollout(t).meta("P", "P", "cli", nil).turn(1, "p1").turn(10, "p2").turn(20, "p3").
		event(25, map[string]any{"type": "thread_rolled_back", "num_turns": 1}).
		event(26, map[string]any{"type": "thread_rolled_back", "num_turns": 1}).
		turn(30, "q")
	r.write(home, "rollout-01-P.jsonl")
	d := build(t, home, "P")
	// The second rollback counts the turns not dropped already: it drops p2.
	expect(t, d, "p1 (p2) (p3) q", "p1-call p2-call p3-call q-call")
	if len(d.Diagnostics.UnknownTypes) != 0 || d.Stats.HumanTurns != 2 {
		t.Errorf("unknown=%v stats=%+v", d.Diagnostics.UnknownTypes, d.Stats)
	}
}

func TestBaseFilesAreInTheFingerprint(t *testing.T) {
	home := t.TempDir()
	first := writeP(t, home)
	second := newRollout(t).meta("P", "P", "cli", base(t, first, "P", 6)).turn(20, "q2").number(6).
		write(home, "rollout-02-P_P2.jsonl")
	newRollout(t).meta("G", "G", "cli", mergeMeta(map[string]any{"forked_from_id": "P"}, base(t, second, "P2", 12))).
		turn(30, "g1").number(12).write(home, "rollout-03-G.jsonl")
	h := New(home, fakePricer{})
	fingerprint := func() string {
		disc, err := h.Discover()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range disc.Sessions {
			if s.Key.ID == "G" {
				return fmt.Sprint(s.Fingerprint)
			}
		}
		t.Fatal("no session G")
		return ""
	}
	before := fingerprint()
	if strings.Count(before, "rollout-") != 3 {
		t.Fatalf("fingerprint: %s", before)
	}
	for _, path := range []string{second, first} {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString("\n")
		f.Close()
		after := fingerprint()
		if after == before {
			t.Fatalf("appending to %s did not change the fingerprint", path)
		}
		before = after
	}
}

func mergeMeta(a, b map[string]any) map[string]any {
	for k, v := range b {
		a[k] = v
	}
	return a
}
