package links

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/terek/merlin/internal/fixtures"
	"github.com/terek/merlin/internal/model"
)

// px spells a POSIX-style fixture path for the host (C:\w\x on Windows).
var px = fixtures.Native

func TestDirs(t *testing.T) {
	d := &model.SessionDigest{
		Project: px("/w/acme"), Cwd: px("/w/acme/sub"), Cwds: []string{px("/w/acme"), px("/w/acme/sub"), "relative"},
		Beads: []model.BeadEvent{{Cwd: px("/w/other")}, {}},
		Turns: []model.Turn{{
			FilesTouched: []string{px("/w/acme/src/a.go"), px("/w/acme/src/b.go"), "c.go"},
			WorkDirs:     []model.WorkDir{{Dir: px("/w/acme-wt"), Edits: 1}, {Dir: "rel", Commands: 1}},
		}},
		Agents: []model.Agent{{Turns: []model.AgentTurn{{WorkDirs: []model.WorkDir{{Dir: px("/w/agent/"), Commands: 2}}}}}},
	}
	want := []string{px("/w/acme"), px("/w/acme-wt"), px("/w/acme/src"), px("/w/acme/sub"), px("/w/agent"), px("/w/other")}
	if got := Dirs(d); !slices.Equal(got, want) {
		t.Errorf("Dirs = %q, want %q", got, want)
	}
}

func TestRefresh(t *testing.T) {
	home := t.TempDir()
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	for path, content := range map[string]string{
		filepath.Join(repo, ".git", "HEAD"):            "ref: refs/heads/main\n",
		filepath.Join(repo, ".beads", "metadata.json"): `{"project_id":"p-x"}`,
		filepath.Join(repo, ".beads", "issues.jsonl"):  `{"id":"x-a1","title":"A"}` + "\n",
	} {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(content), 0o644)
	}
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	x := Open(home)
	res, err := x.Refresh([]string{repo, filepath.Join(repo, "gone")}, now)
	if err != nil || res != (Result{Resolved: 2, Databases: 1}) { // the repository, and the deleted directory inferred from it
		t.Fatalf("first refresh = %+v, %v", res, err)
	}
	// A new process looks at the recorded repository again and sees its database gone (one
	// entry changes); the snapshot stays, and no database is read.
	os.RemoveAll(filepath.Join(repo, ".beads"))
	res, err = Open(home).Refresh(nil, now.Add(time.Minute))
	if err != nil || res != (Result{Resolved: 1}) {
		t.Errorf("second refresh = %+v, %v", res, err)
	}
	if all := Open(home).Beads.All(); len(all) != 1 || all[0].Issues[0].ID != "x-a1" {
		t.Errorf("snapshots = %+v", all)
	}
}
