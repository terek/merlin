package digest

import (
	"reflect"
	"testing"
)

func turnDone(uuid, par string, sec int) L {
	return L{"type": "system", "subtype": "turn_duration", "uuid": uuid, "parentUuid": parent(par),
		"timestamp": ts(sec), "durationMs": 1000}
}

// summarizeBoundary is the boundary the /rewind menu writes for "Summarize from here" and
// "Summarize up to here": it names how many messages it summarized.
func summarizeBoundary(uuid, logical string, sec int) L {
	b := boundary(uuid, logical, sec)
	b["compactMetadata"] = L{"trigger": "manual", "preTokens": 1000, "messagesSummarized": 8,
		"preservedSegment": L{"headUuid": "x", "anchorUuid": uuid, "tailUuid": logical}}
	return b
}

func flagsOf(res *FileResult) string { return abandonedFlags(res) }

// A rewind to before the first prompt starts a second root. The turns of the first root are
// left behind, and so are the compactions in them.
func TestRewindToBeforeTheFirstPrompt(t *testing.T) {
	res := reduce(t,
		prompt("u1", "", 0, "A1"),
		assistant("a1", "u1", 1, "m1", usage(1, 1), text("one")),
		turnDone("d1", "a1", 2),
		prompt("u2", "d1", 3, "A2"),
		assistant("a2", "u2", 4, "m2", usage(1, 1), text("two")),
		turnDone("d2", "a2", 5),
		prompt("u3", "", 6, "A1b"),
		assistant("a3", "u3", 7, "m3", usage(1, 1), text("three")),
	)
	if got := flagsOf(res); got != "AA." {
		t.Errorf("flags = %s, want AA.", got)
	}
	if len(res.Messages) != 3 {
		t.Errorf("messages = %d", len(res.Messages))
	}

	// A compaction before the new root is left with it.
	res = reduce(t,
		prompt("u1", "", 0, "A1"),
		assistant("a1", "u1", 1, "m1", usage(1, 1), text("one")),
		turnDone("d1", "a1", 2),
		boundary("b1", "d1", 3),
		summary("s1", "b1", 4, "S"),
		prompt("u2", "s1", 5, "A2"),
		assistant("a2", "u2", 6, "m2", usage(1, 1), text("two")),
		prompt("u3", "", 7, "A1b"),
		assistant("a3", "u3", 8, "m3", usage(1, 1), text("three")),
	)
	if got := flagsOf(res); got != "AA." {
		t.Errorf("flags = %s, want AA.", got)
	}
	if len(res.Compactions) != 0 || !reflect.DeepEqual(epochList(res), []int{0, 0, 0}) {
		t.Errorf("compactions %+v epochs %v", res.Compactions, epochList(res))
	}
}

// The tolerance stays where the chain is broken: a missing parent, or a chain that ends at
// a boundary with no logical parent.
func TestRewindToTheFirstPromptKeepsTheToleranceOfBrokenChains(t *testing.T) {
	res := reduce(t,
		prompt("x1", "", 0, "old"),
		assistant("xa", "x1", 1, "m0", usage(1, 1), text("old")),
		boundary("b1", "", 2),
		summary("s1", "b1", 3, "S"),
		prompt("y1", "s1", 4, "new"),
		assistant("ya", "y1", 5, "m1", usage(1, 1), text("a")),
	)
	if got := flagsOf(res); got != ".." {
		t.Errorf("flags = %s, want ..", got)
	}
	if len(res.Compactions) != 1 {
		t.Errorf("compactions = %+v", res.Compactions)
	}
	// A root that is not a typed prompt (a tool result, a meta record) is no genuine root.
	res = reduce(t,
		prompt("x1", "", 0, "old"),
		assistant("xa", "x1", 1, "m0", usage(1, 1), text("old")),
		toolResult("r1", "", 2, "t1"),
		assistant("ya", "r1", 3, "m1", usage(1, 1), text("a")),
	)
	if got := flagsOf(res); got != "." {
		t.Errorf("flags = %s, want .", got)
	}
}

// "Summarize from here" and "Summarize up to here" write a boundary whose logical parent is
// before the end of the conversation. Nothing was left: the turns after it are on the path.
func TestSummarizeFromTheRewindMenuLeavesNothing(t *testing.T) {
	conv := func(name, logical string) []L {
		return []L{
			prompt("u1", "", 0, "A1"),
			assistant("a1", "u1", 1, "m1", usage(1, 1), text("one")),
			turnDone("s1", "a1", 2),
			prompt("u2", "s1", 3, "A2"),
			assistant("a2", "u2", 4, "m2", usage(1, 1), text("two")),
			turnDone("s2", "a2", 5),
			prompt("u3", "s2", 6, "A3"),
			assistant("a3", "u3", 7, "m3", usage(1, 1), text("three")),
			turnDone("s3", "a3", 8),
			summarizeBoundary("b", logical, 9),
			summary("sm", "b", 10, "SUMMARY"),
			prompt("u4", "sm", 11, "A4"),
			assistant("a4", "u4", 12, "m4", usage(1, 1), text("four")),
		}
	}
	for name, logical := range map[string]string{"from here": "s1", "up to here": "s2"} {
		t.Run(name, func(t *testing.T) {
			res := reduce(t, conv(name, logical)...)
			if got := flagsOf(res); got != "...." {
				t.Errorf("flags = %s, want ....", got)
			}
			if len(res.Compactions) != 1 || !reflect.DeepEqual(epochList(res), []int{0, 0, 0, 1}) {
				t.Errorf("compactions %d epochs %v", len(res.Compactions), epochList(res))
			}
		})
	}

	// A turn rewound away from earlier stays abandoned.
	res := reduce(t,
		prompt("u1", "", 0, "A1"),
		assistant("a1", "u1", 1, "m1", usage(1, 1), text("one")),
		turnDone("s1", "a1", 2),
		prompt("u2", "s1", 3, "A2 (left)"),
		assistant("a2", "u2", 4, "m2", usage(1, 1), text("two")),
		turnDone("s2", "a2", 5),
		prompt("u2b", "s1", 6, "A2b"),
		assistant("a2b", "u2b", 7, "m2b", usage(1, 1), text("two b")),
		turnDone("s2b", "a2b", 8),
		prompt("u3", "s2b", 9, "A3"),
		assistant("a3", "u3", 10, "m3", usage(1, 1), text("three")),
		turnDone("s3", "a3", 11),
		summarizeBoundary("b", "s2b", 12),
		summary("sm", "b", 13, "SUMMARY"),
		prompt("u4", "sm", 14, "A4"),
		assistant("a4", "u4", 15, "m4", usage(1, 1), text("four")),
	)
	if got := flagsOf(res); got != ".A..." {
		t.Errorf("flags = %s, want .A...", got)
	}
	if len(res.Compactions) != 1 {
		t.Errorf("compactions = %+v", res.Compactions)
	}
}

// /compact, then a rewind to before it: the /compact and what followed it are left, and the
// compaction with them.
func TestCompactThenRewindToBeforeIt(t *testing.T) {
	meta := func(uuid, par string, sec int) L {
		l := prompt(uuid, par, sec, "<local-command-caveat>Caveat.</local-command-caveat>")
		l["isMeta"] = true
		delete(l, "origin")
		return l
	}
	res := reduce(t,
		prompt("u1", "", 0, "A1"),
		assistant("a1", "u1", 1, "m1", usage(1, 1), text("one")),
		prompt("u2", "a1", 2, "A2"),
		assistant("a2", "u2", 3, "m2", usage(1, 1), text("two")),
		turnDone("s2", "a2", 4),
		boundary("b", "s2", 5),
		summary("sm", "b", 6, "SUMMARY"),
		meta("cv", "sm", 7),
		prompt("cmd", "cv", 8, "<command-name>/compact</command-name>\n<command-message>compact</command-message>\n<command-args></command-args>"),
		prompt("out", "cmd", 9, "<local-command-stdout>Compacted</local-command-stdout>"),
		prompt("u3", "out", 10, "A3"),
		assistant("a3", "u3", 11, "m3", usage(1, 1), text("three")),
		prompt("u2b", "s2", 12, "A2b"),
		assistant("a2b", "u2b", 13, "m2b", usage(1, 1), text("two b")),
	)
	if got := flagsOf(res); got != "..AA." {
		for _, tn := range res.Turns {
			t.Logf("turn %d %q %v", tn.Index, tn.UserText, tn.Abandoned)
		}
		t.Errorf("flags = %s, want ..AA.", got)
	}
	if len(res.Compactions) != 0 {
		t.Errorf("compactions = %+v", res.Compactions)
	}
	if last := res.Turns[len(res.Turns)-1]; last.Epoch != 0 {
		t.Errorf("epoch of the new branch = %d", last.Epoch)
	}
}
