package digest

import (
	"reflect"
	"testing"
)

func epochList(res *FileResult) []int {
	var out []int
	for _, t := range res.Turns {
		out = append(out, t.Epoch)
	}
	return out
}

func noContext(l L) L { // a record with no uuid
	delete(l, "uuid")
	return l
}

// leftBranchLines is a session that compacted (b0), went on, then tried two things from the
// same point: the first one compacted again (b1) and was left; the second is the kept one.
//
//	p1 a1 [b0 s0] p2 a2 +- p3 a3 [b1 s1] p4 a4   (left)
//	                    +- p5 a5                  (kept)
func leftBranchLines() []L {
	return []L{
		prompt("p1", "", 0, "one"),
		assistant("a1", "p1", 1, "m1", usage(10, 1), text("A")),
		boundary("b0", "a1", 2),
		summary("s0", "b0", 3, "SUMMARY ZERO"),
		prompt("p2", "s0", 4, "two"),
		assistant("a2", "p2", 5, "m2", usage(10, 1), text("B")),
		prompt("p3", "a2", 6, "three"),
		assistant("a3", "p3", 7, "m3", usage(10, 1), text("C")),
		boundary("b1", "a3", 8),
		summary("s1", "b1", 9, "SUMMARY ONE"),
		prompt("p4", "s1", 10, "four"),
		assistant("a4", "p4", 11, "m4", usage(10, 1), text("D")),
		prompt("p5", "a2", 12, "five"),
		assistant("a5", "p5", 13, "m5", usage(10, 1), text("E")),
	}
}

// A compaction on a branch that was left is no compaction of the session: it is not listed
// and no turn counts it, not even the turns left behind after it. Its spend stays.
func TestCompactionOnALeftBranchIsNoCompaction(t *testing.T) {
	res := reduce(t, leftBranchLines()...)
	if got := abandonedFlags(res); got != "..AA." {
		t.Errorf("flags = %s, want ..AA.", got)
	}
	if len(res.Compactions) != 1 || res.Compactions[0].Summary != "SUMMARY ZERO" || res.Compactions[0].Turn != 0 {
		t.Fatalf("compactions = %+v", res.Compactions)
	}
	if got, want := epochList(res), []int{0, 1, 1, 1, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("epochs = %v, want %v", got, want)
	}
	if len(res.Messages) != 5 {
		t.Errorf("messages = %d, want 5", len(res.Messages))
	}
	near(t, "cost", res.Cost.USD, 5*(10*2.0+1*10.0)/1e6)

	// The same records with the compaction kept (nothing was left): both are listed, and
	// the cost and the messages are the same.
	kept := leftBranchLines()
	kept[12] = prompt("p5", "a4", 12, "five")
	kept[13] = assistant("a5", "p5", 13, "m5", usage(10, 1), text("E"))
	all := reduce(t, kept...)
	if len(all.Compactions) != 2 || !reflect.DeepEqual(epochList(all), []int{0, 1, 1, 2, 2}) {
		t.Errorf("kept: compactions %d epochs %v", len(all.Compactions), epochList(all))
	}
	if len(all.Messages) != len(res.Messages) || all.Cost.USD != res.Cost.USD {
		t.Errorf("cost %v / %d messages, kept %v / %d", res.Cost.USD, len(res.Messages), all.Cost.USD, len(all.Messages))
	}
}

// A compaction before the point gone back to stays, with its summary and its call.
func TestCompactionBeforeTheRewindPointStays(t *testing.T) {
	res := reduce(t,
		prompt("p1", "", 0, "one"),
		assistant("a1", "p1", 1, "m1", usage(10, 1), text("A")),
		boundaryAt("b0", "a1", 2, 5000, "2.1.287"),
		summary("s0", "b0", 3, "SUMMARY ZERO"),
		prompt("p2", "s0", 4, "two"),
		assistant("a2", "p2", 5, "m2", usage(10, 1), text("B")),
		prompt("p3", "a2", 6, "replaced"),
		prompt("p4", "a2", 7, "retry"),
		assistant("a4", "p4", 8, "m4", usage(10, 1), text("D")),
	)
	if len(res.Compactions) != 1 || res.Compactions[0].Call == nil || res.Compactions[0].Summary != "SUMMARY ZERO" {
		t.Fatalf("compactions = %+v", res.Compactions)
	}
	if got, want := epochList(res), []int{0, 1, 1, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("epochs = %v, want %v", got, want)
	}
	if got := abandonedFlags(res); got != "..A." {
		t.Errorf("flags = %s", got)
	}
}

// A call that left the summary behind keeps the estimate of the compaction that stays.
func TestCompactionCallsStayAlignedWhenOneIsLeft(t *testing.T) {
	lines := leftBranchLines()
	lines[2] = boundaryAt("b0", "a1", 2, 5000, "2.1.287")
	lines[8] = boundaryAt("b1", "a3", 8, 9000, "2.1.287")
	res := reduce(t, lines...)
	if len(res.Compactions) != 1 || res.Compactions[0].PreTokens != 5000 || res.Compactions[0].Call == nil ||
		res.Compactions[0].Call.InputTokens != 5000 {
		t.Errorf("compactions = %+v", res.Compactions)
	}
}

// A broken chain never drops a compaction.
func TestBrokenChainKeepsEveryCompaction(t *testing.T) {
	cases := map[string][]L{
		"boundary without a uuid": {
			prompt("p1", "", 0, "one"),
			assistant("a1", "p1", 1, "m1", usage(1, 1), text("A")),
			noContext(boundary("b1", "a1", 2)),
			summary("s1", "gone", 3, "S"),
			prompt("p2", "a1", 4, "two"),
			assistant("a2", "p2", 5, "m2", usage(1, 1), text("B")),
		},
		"summary not linked to the boundary": {
			prompt("p1", "", 0, "one"),
			assistant("a1", "p1", 1, "m1", usage(1, 1), text("A")),
			boundary("b1", "a1", 2),
			summary("s1", "gone", 3, "S"),
			prompt("p2", "s1", 4, "two"),
			assistant("a2", "p2", 5, "m2", usage(1, 1), text("B")),
		},
		"nothing after the boundary is linked to it": {
			prompt("p1", "", 0, "one"),
			assistant("a1", "p1", 1, "m1", usage(1, 1), text("A")),
			boundary("b1", "a1", 2),
			summary("s1", "b1", 3, "S"),
			prompt("p2", "gone", 4, "two"),
			assistant("a2", "p2", 5, "m2", usage(1, 1), text("B")),
		},
		"boundary with a missing logical parent": {
			prompt("p1", "", 0, "one"),
			assistant("a1", "p1", 1, "m1", usage(1, 1), text("A")),
			boundary("b1", "gone", 2),
			prompt("p2", "a1", 3, "two"),
			assistant("a2", "p2", 4, "m2", usage(1, 1), text("B")),
		},
		"boundary at the end of the file": {
			prompt("p1", "", 0, "one"),
			assistant("a1", "p1", 1, "m1", usage(1, 1), text("A")),
			boundary("b1", "a1", 2),
		},
		"every parent missing": {
			prompt("p1", "g1", 0, "one"),
			assistant("a1", "p1", 1, "m1", usage(1, 1), text("A")),
			boundary("b1", "g2", 2),
			summary("s1", "g3", 3, "S"),
			prompt("p2", "g4", 4, "two"),
			assistant("a2", "p2", 5, "m2", usage(1, 1), text("B")),
		},
	}
	for name, lines := range cases {
		t.Run(name, func(t *testing.T) {
			res := reduce(t, lines...)
			if len(res.Compactions) != 1 {
				t.Errorf("compactions = %+v", res.Compactions)
			}
			for _, tn := range res.Turns {
				if tn.Abandoned {
					t.Errorf("turn %d abandoned", tn.Index)
				}
			}
			if n := len(res.Turns); n > 1 && res.Turns[n-1].Epoch != 1 {
				t.Errorf("last epoch = %d, want 1", res.Turns[n-1].Epoch)
			}
		})
	}
}

// A session built record by record equals one built whole, at every step.
func TestLeftCompactionIncrementalEqualsFull(t *testing.T) {
	incrementalEqualsFull(t, leftBranchLines())
	// The shapes of a rewind to before the first prompt and of a summary from the /rewind menu.
	incrementalEqualsFull(t, []L{
		prompt("u1", "", 0, "A1"),
		assistant("a1", "u1", 1, "m1", usage(1, 1), text("one")),
		turnDone("d1", "a1", 2),
		boundary("b1", "d1", 3),
		summary("s1", "b1", 4, "S"),
		prompt("u2", "s1", 5, "A2"),
		assistant("a2", "u2", 6, "m2", usage(1, 1), text("two")),
		turnDone("d2", "a2", 7),
		summarizeBoundary("b2", "d1", 8),
		summary("s2", "b2", 9, "S2"),
		prompt("u3", "s2", 10, "A3"),
		assistant("a3", "u3", 11, "m3", usage(1, 1), text("three")),
		prompt("u4", "", 12, "A1b"),
		assistant("a4", "u4", 13, "m4", usage(1, 1), text("four")),
	})
}

func incrementalEqualsFull(t *testing.T, lines []L) {
	t.Helper()
	recs := decode(t, lines...)
	inc := NewBuilder(fixturePrices())
	for i, r := range recs {
		inc.Apply(r)
		got := inc.Result()
		want := reduce(t, lines[:i+1]...)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("after record %d: incremental %+v\nfull %+v", i, got.Compactions, want.Compactions)
		}
	}
	// Calling Result again changes nothing.
	again := inc.Result()
	if !reflect.DeepEqual(again, reduce(t, lines...)) {
		t.Error("a second Result differs")
	}
}

// commandRecords are the records Claude Code writes for a /compact: a caveat the model never
// sees, the command and its output.
func commandRecords(first, par string, sec int) []L {
	caveat := prompt(first+"c", par, sec, "<local-command-caveat>Caveat: the messages below were generated by the user.</local-command-caveat>")
	caveat["isMeta"] = true
	cmd := prompt(first+"n", first+"c", sec+1, "<command-name>/compact</command-name>")
	out := prompt(first+"o", first+"n", sec+1, "<local-command-stdout>Compacted</local-command-stdout>")
	delete(caveat, "origin")
	delete(cmd, "origin")
	delete(out, "origin")
	return []L{caveat, cmd, out}
}

// Claude Code gives a prompt typed while /compact runs, or the records of the /compact
// itself, the record before the boundary as their parent: the conversation continues around
// the boundary. The compaction happened and stays; its own branch holds no assistant record.
func TestCompactionAroundWhichTheConversationContinuesStays(t *testing.T) {
	// Shape 1: a prompt typed during the compaction continues from the record before it.
	shape1 := []L{
		prompt("p1", "", 0, "one"),
		assistant("a1", "p1", 1, "m1", usage(10, 1), text("A")),
		turnDone("h", "a1", 2),
		boundaryAt("b", "h", 3, 5000, "2.1.287"),
		prompt("p2", "h", 4, "two"),
		summary("s", "b", 5, "SUMMARY"),
	}
	shape1 = append(shape1, commandRecords("k", "s", 6)...)
	shape1 = append(shape1,
		attach("t1", "ko", 8), attach("t2", "t1", 9),
		assistant("a2", "p2", 10, "m2", usage(10, 1), text("B")),
		prompt("p3", "a2", 11, "three"),
		assistant("a3", "p3", 12, "m3", usage(10, 1), text("C")),
	)
	// Shape 2: the command records of the /compact hang off the record before the boundary,
	// and the conversation goes on from their last record.
	shape2 := []L{
		prompt("p1", "", 0, "one"),
		assistant("a1", "p1", 1, "m1", usage(10, 1), text("A")),
		boundaryAt("b", "a1", 2, 5000, "2.1.287"),
		summary("s", "b", 3, "SUMMARY"),
	}
	shape2 = append(shape2, commandRecords("k", "a1", 4)...)
	shape2 = append(shape2,
		attach("t1", "ko", 6),
		prompt("p2", "t1", 7, "two"),
		assistant("a2", "p2", 8, "m2", usage(10, 1), text("B")),
	)
	for _, c := range []struct {
		name   string
		lines  []L
		flags  string // the /compact command's own turn hangs off the summary in shape 1: off the path
		epochs []int
	}{
		{"prompt typed during the compaction", shape1, "..A.", []int{0, 1, 1, 1}},
		{"command records", shape2, "...", []int{0, 1, 1}},
	} {
		name, lines := c.name, c.lines
		t.Run(name, func(t *testing.T) {
			res := reduce(t, lines...)
			if len(res.Compactions) != 1 || res.Compactions[0].Summary != "SUMMARY" {
				t.Fatalf("compactions = %+v", res.Compactions)
			}
			if got := abandonedFlags(res); got != c.flags {
				t.Errorf("flags = %s, want %s", got, c.flags)
			}
			if got := epochList(res); !reflect.DeepEqual(got, c.epochs) {
				t.Errorf("epochs = %v, want %v", got, c.epochs)
			}
			incrementalEqualsFull(t, lines)
		})
	}
}

// Nothing done after a compaction on a branch that was left: it cannot be told from one that
// happened, and it stays.
func TestCompactionWithNothingAfterItStays(t *testing.T) {
	lines := []L{
		prompt("p1", "", 0, "one"),
		assistant("a1", "p1", 1, "m1", usage(10, 1), text("A")),
		boundary("b", "a1", 2),
		summary("s", "b", 3, "SUMMARY"),
		prompt("p2", "a1", 4, "two"),
		assistant("a2", "p2", 5, "m2", usage(10, 1), text("B")),
	}
	if res := reduce(t, lines...); len(res.Compactions) != 1 {
		t.Errorf("compactions = %+v", res.Compactions)
	}
}
