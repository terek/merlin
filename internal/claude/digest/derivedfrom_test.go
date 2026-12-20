package digest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dfPrompt = `{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"2026-10-01T10:00:00.000Z","sessionId":"CHILD","cwd":"/home/dev/acme","version":"2.1.353","message":{"role":"user","content":"Go."}}`

const dfCopiedMarked = `{"type":"user","uuid":"u0","parentUuid":null,"timestamp":"2026-10-01T09:00:00.000Z","sessionId":"CHILD","forkedFrom":{"sessionId":"EXPLICIT","messageUuid":"m7"},"message":{"role":"user","content":"Copied."}}`

func dfRecord(sessions string) string {
	return `{"type":"derived-from","v":1,"sessionId":"CHILD","sessions":` + sessions + `}`
}

func dfEntry(id, via string) string {
	return `{"type":"claude_code_session","id":"` + id + `","via":"` + via + `"}`
}

func dfBuild(t *testing.T, lines ...string) *FileResult {
	t.Helper()
	p := filepath.Join(t.TempDir(), "CHILD.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return buildFile(t, p)
}

func TestDerivedFromFork(t *testing.T) {
	rec := dfRecord("[" + dfEntry("SRC", "fork") + "]")
	for name, lines := range map[string][]string{
		"once":     {rec, dfPrompt},
		"repeated": {rec, rec, dfPrompt, rec},
	} {
		res := dfBuild(t, lines...)
		if res.ForkedFrom == nil || res.ForkedFrom.SessionID != "SRC" || res.ForkedFrom.MessageUUID != "" {
			t.Errorf("%s: forkedFrom = %+v", name, res.ForkedFrom)
		}
		if n := res.Diagnostics.UnknownTypes["derived-from"]; n != 0 {
			t.Errorf("%s: derived-from counted as unknown (%d)", name, n)
		}
	}
}

func TestDerivedFromOtherViasSetNothing(t *testing.T) {
	cases := map[string]string{
		"compact":     dfRecord("[" + dfEntry("CHILD", "compact") + "]"),
		"resume":      dfRecord("[" + dfEntry("CHILD", "resume") + "]"),
		"launch":      dfRecord(`[{"type":"claude_code_session","id":"SRC","via":"launch","started":"2026-10-01T09:00:00.000Z"}]`),
		"background":  dfRecord("[" + dfEntry("SRC", "background") + "]"),
		"fork itself": dfRecord("[" + dfEntry("CHILD", "fork") + "]"),
		"fork no id":  dfRecord("[" + dfEntry("", "fork") + "]"),
		"other type":  dfRecord(`[{"type":"other","id":"SRC","via":"fork"}]`),
	}
	for name, rec := range cases {
		res := dfBuild(t, rec, dfPrompt)
		if res.ForkedFrom != nil {
			t.Errorf("%s: forkedFrom = %+v", name, res.ForkedFrom)
		}
		if n := res.Diagnostics.UnknownTypes["derived-from"]; n != 0 {
			t.Errorf("%s: derived-from counted as unknown (%d)", name, n)
		}
	}
}

func TestDerivedFromSeveralEntries(t *testing.T) {
	rec := dfRecord("[" + dfEntry("CHILD", "resume") + "," + dfEntry("BG", "background") + "," + dfEntry("SRC", "fork") + "," + dfEntry("LATER", "fork") + "]")
	res := dfBuild(t, rec, dfPrompt)
	if res.ForkedFrom == nil || res.ForkedFrom.SessionID != "SRC" {
		t.Errorf("forkedFrom = %+v", res.ForkedFrom)
	}
}

func TestDerivedFromExplicitMarkerWins(t *testing.T) {
	rec := dfRecord("[" + dfEntry("SRC", "fork") + "]")
	for name, lines := range map[string][]string{
		"derived first":  {rec, dfCopiedMarked, dfPrompt},
		"explicit first": {dfCopiedMarked, rec, dfPrompt},
	} {
		res := dfBuild(t, lines...)
		if res.ForkedFrom == nil || res.ForkedFrom.SessionID != "EXPLICIT" || res.ForkedFrom.MessageUUID != "m7" {
			t.Errorf("%s: forkedFrom = %+v", name, res.ForkedFrom)
		}
	}
}

func TestDerivedFromMalformed(t *testing.T) {
	for name, rec := range map[string]string{
		"sessions missing": `{"type":"derived-from","v":1,"sessionId":"CHILD"}`,
		"sessions string":  `{"type":"derived-from","v":1,"sessionId":"CHILD","sessions":"fork"}`,
		"sessions object":  `{"type":"derived-from","v":1,"sessionId":"CHILD","sessions":{"id":"SRC","via":"fork"}}`,
		"entries wrong":    dfRecord(`["SRC",7,null,[1],{"id":5,"via":"fork"},{"id":"SRC","via":["fork"]}]`),
		"empty":            dfRecord(`[]`),
	} {
		res := dfBuild(t, rec, dfPrompt)
		if res.ForkedFrom != nil {
			t.Errorf("%s: forkedFrom = %+v", name, res.ForkedFrom)
		}
		if n := res.Diagnostics.UnknownTypes["derived-from"]; n != 0 {
			t.Errorf("%s: derived-from counted as unknown (%d)", name, n)
		}
		if res.Diagnostics.BadLines != 0 {
			t.Errorf("%s: bad lines %d", name, res.Diagnostics.BadLines)
		}
	}
}
