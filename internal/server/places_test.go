package server

import (
	"math"
	"runtime"
	"testing"

	"github.com/terek/merlin/internal/catalog"
	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/repos"
)

// nativeDirs moves a fixture session, recorded on a POSIX machine, to the host's directories.
func nativeDirs(d *model.SessionDigest) {
	each := func(ps []string) {
		for i := range ps {
			ps[i] = px(ps[i])
		}
	}
	work := func(ws []model.WorkDir) {
		for i := range ws {
			ws[i].Dir = px(ws[i].Dir)
		}
	}
	d.Cwd = px(d.Cwd)
	each(d.Cwds)
	for i := range d.Turns {
		each(d.Turns[i].FilesTouched)
		work(d.Turns[i].WorkDirs)
	}
	for i := range d.Agents {
		for j := range d.Agents[i].Turns {
			work(d.Agents[i].Turns[j].WorkDirs)
		}
	}
}

func TestGroupingEndpoints(t *testing.T) {
	r := newRig(t)
	if runtime.GOOS == "windows" { // only directories of the host are looked up in Places
		for _, d := range goldens(t) {
			nativeDirs(d)
			r.cat.Upsert(d)
		}
	}
	acme := repos.Repo{Checkout: px("/home/dev/acme"), GitCommonDir: px("/home/dev/acme/.git"), Remote: "git@example.com:acme.git"}
	r.cat.SetPlaces(catalog.Places{Repos: map[string]repos.Repo{
		px("/home/dev/acme/fork"): acme, px("/home/dev/acme/nest"): acme,
	}})

	var rl RepoList
	if code := r.get("/api/repos", &rl); code != 200 {
		t.Fatalf("repos: %d", code)
	}
	if len(rl.Repos) != 2 || rl.Repos[0].Repo != px("/home/dev/acme/.git") || rl.Repos[0].Name != "acme" || rl.Repos[1].Repo != "" {
		t.Fatalf("repos = %+v", rl.Repos)
	}
	var l SessionList
	r.get("/api/sessions?repo="+pq("/home/dev/acme/.git"), &l)
	if l.Total != rl.Repos[0].Sessions || l.Total == 0 {
		t.Errorf("sessions in acme = %d, the repository lists %d", l.Total, rl.Repos[0].Sessions)
	}
	for _, s := range l.Sessions {
		if s.Repo == nil || s.Repo.Repo != px("/home/dev/acme/.git") {
			t.Errorf("%s: repo = %+v", s.Key, s.Repo)
		}
	}
	var none SessionList
	r.get("/api/sessions?repo=-", &none)
	if none.Total != rl.Repos[1].Sessions {
		t.Errorf("sessions in no repository = %d, want %d", none.Total, rl.Repos[1].Sessions)
	}

	var d SessionDetail
	r.get("/api/sessions/"+l.Sessions[0].Key.Harness+"/"+l.Sessions[0].Key.ID, &d)
	if d.Places.Repo == nil || d.Places.Repo.Remote != acme.Remote {
		t.Errorf("detail places = %+v", d.Places)
	}

	var bl BeadList
	if code := r.get("/api/beads", &bl); code != 200 || len(bl.Families) != 0 || bl.Databases != 0 {
		t.Errorf("beads: %d %+v", code, bl)
	}

	var byProject CostTable
	r.get("/api/cost?by=project", &byProject)
	for _, by := range []string{"repo", "branch", "bead", "family"} {
		var ct CostTable
		if code := r.get("/api/cost?by="+by, &ct); code != 200 {
			t.Fatalf("cost by %s: %d", by, code)
		}
		var sum float64
		for _, row := range ct.Rows {
			sum += row.TotalUSD
		}
		if math.Abs(sum-byProject.Total.TotalUSD) > 1e-6 {
			t.Errorf("cost by %s adds up to %.6f, by project to %.6f", by, sum, byProject.Total.TotalUSD)
		}
	}
	var bead CostTable
	r.get("/api/cost?by=bead", &bead)
	if len(bead.Rows) != 1 || bead.Rows[0].Key != "" || bead.Rows[0].Label != "no bead" {
		t.Errorf("by bead with no databases = %+v", bead.Rows)
	}
	r.wantError("/api/cost?by=repo&split=day", 400, CodeInvalidParameter)
}
