package codex

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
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

func TestForkInheritsSplitParentPrefix(t *testing.T) {
	home := t.TempDir()
	first := newRollout(t).meta("P", "P", "cli", nil).
		start(1, "p1", "", "").ctx(2, "p1", "m", nil).user(3, "First", 0).
		usage(4, "p1-call", "p1", 100, 0, 10).done(5, "p1")
	first.write(home, "rollout-01-P.jsonl")
	second := newRollout(t).meta("P", "P", "cli", nil).
		start(6, "p2", "", "").ctx(7, "p2", "m", nil).user(8, "Second", 0).
		usage(9, "p2-call", "p2", 100, 0, 10).done(10, "p2").
		start(11, "p3", "", "").ctx(12, "p3", "m", nil).usage(13, "post-fork", "p3", 100, 0, 10)
	for i := range second.recs {
		second.recs[i]["ordinal"] = i + len(first.recs)
	}
	cut := len(first.recs) + 6
	path := second.write(home, "rollout-02-P.jsonl")
	newRollout(t).meta("F", "F", "cli", map[string]any{"forked_from_id": "P", "history_base": map[string]any{
		"thread_id": "P", "end_byte_offset": 1, "end_ordinal_exclusive": cut,
	}}).start(14, "f1", "", "").ctx(15, "f1", "m", nil).usage(16, "fork-call", "f1", 100, 0, 10).
		write(home, "rollout-03-F.jsonl")
	h := New(home, fakePricer{})
	disc, err := h.Discover()
	if err != nil {
		t.Fatal(err)
	}
	var forkSessionIndex int
	for i, s := range disc.Sessions {
		if s.Key.ID == "F" {
			forkSessionIndex = i
		}
	}
	s := disc.Sessions[forkSessionIndex]
	if len(s.Fingerprint) != 3 {
		t.Fatalf("fingerprint: %+v", s.Fingerprint)
	}
	d, err := h.Build(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Turns) != 3 || d.Turns[0].UUID != "p1" || d.Turns[1].UUID != "p2" || d.Turns[2].UUID != "f1" {
		t.Fatalf("inherited turns: %+v", d.Turns)
	}
	if len(d.Messages) != 3 || d.Messages[0].ID != "p1-call" || d.Messages[1].ID != "p2-call" || d.Messages[2].ID != "fork-call" {
		t.Fatalf("inherited calls: %+v", d.Messages)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	again, err := h.Discover()
	if err != nil || reflect.DeepEqual(s.Fingerprint, again.Sessions[forkSessionIndex].Fingerprint) {
		t.Fatalf("parent segment change did not invalidate fork: %v", err)
	}
}

func TestForkSplitParentPreservesUnnumberedBytePrefix(t *testing.T) {
	home := t.TempDir()
	parent := newRollout(t).meta("P", "P", "cli", nil).
		start(1, "old", "", "").ctx(2, "old", "m", nil).usage(3, "old-call", "old", 100, 0, 10).done(4, "old").
		start(5, "numbered", "", "").ctx(6, "numbered", "m", nil).usage(7, "numbered-call", "numbered", 100, 0, 10).
		start(8, "unknown", "", "").ctx(9, "unknown", "m", nil).usage(10, "unknown-call", "unknown", 100, 0, 10)
	path := parent.write(home, "rollout-01-P.jsonl")
	var data strings.Builder
	var cutoff int64
	for i, rec := range parent.recs {
		delete(rec, "ordinal")
		if i >= 5 && i <= 7 {
			rec["ordinal"] = i
		}
		if i == 5 {
			cutoff = int64(data.Len())
		}
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		data.Write(line)
		data.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(data.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	newRollout(t).meta("P", "P", "cli", nil).write(home, "rollout-02-P.jsonl")
	newRollout(t).meta("F", "F", "cli", map[string]any{"forked_from_id": "P", "history_base": map[string]any{
		"thread_id": "P", "end_byte_offset": cutoff, "end_ordinal_exclusive": 20,
	}}).write(home, "rollout-03-F.jsonl")
	d := build(t, home, "F")
	if len(d.Messages) != 2 || d.Messages[0].ID != "old-call" || d.Messages[1].ID != "numbered-call" {
		t.Fatalf("inherited calls: %+v", d.Messages)
	}
	newRollout(t).meta("B", "B", "cli", map[string]any{"forked_from_id": "P", "history_base": map[string]any{
		"thread_id": "P", "end_byte_offset": cutoff,
	}}).write(home, "rollout-04-B.jsonl")
	byteOnly := build(t, home, "B")
	if len(byteOnly.Messages) != 1 || byteOnly.Messages[0].ID != "old-call" || byteOnly.Diagnostics.UnknownTypes["fork/ambiguous_byte_offset"] != 1 {
		t.Fatalf("byte-only fork: messages=%+v diagnostics=%+v", byteOnly.Messages, byteOnly.Diagnostics)
	}
}
