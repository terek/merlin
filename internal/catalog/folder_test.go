package catalog

import (
	"testing"
	"time"

	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/repos"
)

// folderFixture: /box is a container (a bare repository with a worktree /box/seat, and an
// inferred /box/src that was once a subfolder of a plain checkout), /home/dev is in no
// repository, /home/dev/proj is a clone, /w is a clone with a sibling worktree /w-b.
func folderFixture() Places {
	bare := px("/box/.bare")
	return Places{Repos: map[string]repos.Repo{
		px("/box"):           {GitCommonDir: bare},
		px("/box/seat"):      {Checkout: px("/box/seat"), GitCommonDir: bare, Worktree: true},
		px("/box/src"):       {Checkout: px("/box/src"), GitCommonDir: bare, Inferred: true, Gone: true},
		px("/home/dev"):      {},
		px("/home/dev/proj"): {Checkout: px("/home/dev/proj"), GitCommonDir: px("/home/dev/proj/.git")},
		px("/w"):             {Checkout: px("/w"), GitCommonDir: px("/w/.git")},
		px("/w/web"):         {Checkout: px("/w"), GitCommonDir: px("/w/.git")},
		px("/w-b"):           {Checkout: px("/w-b"), GitCommonDir: px("/w/.git"), Worktree: true},
	}}
}

func TestFolderFollowsTheWork(t *testing.T) {
	cases := []struct {
		name, start         string
		work                []model.WorkDir
		repo, checkout, dir string
	}{
		{"container root", px("/box"), []model.WorkDir{wd(px("/box/src"), 2, 0)}, px("/box/.bare"), "", px("/box")},
		{"started in home", px("/home/dev"), []model.WorkDir{wd(px("/home/dev/proj"), 2, 0)},
			px("/home/dev/proj/.git"), px("/home/dev/proj"), px("/home/dev/proj")},
		{"started nowhere", px("/nowhere"), []model.WorkDir{wd(px("/home/dev/proj"), 2, 0)},
			px("/home/dev/proj/.git"), px("/home/dev/proj"), px("/home/dev/proj")},
		{"commands only", px("/home/dev"), []model.WorkDir{wd(px("/home/dev/proj"), 0, 5)},
			px("/home/dev/proj/.git"), px("/home/dev/proj"), px("/home/dev")},
		{"sibling worktree", px("/w"), []model.WorkDir{wd(px("/w-b"), 3, 0)}, px("/w/.git"), px("/w-b"), px("/w")},
		{"subfolder", px("/w/web"), []model.WorkDir{wd(px("/w"), 3, 0)}, px("/w/.git"), px("/w"), px("/w/web")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := locSession("s", tc.start, tc.work...)
			p, c := primary(t, folderFixture(), d)
			if repoOf(p) != tc.repo || p.Checkout != tc.checkout {
				t.Errorf("repo %q checkout %q, want %q %q", repoOf(p), p.Checkout, tc.repo, tc.checkout)
			}
			gs, err := c.Groups(GroupDir, Filter{})
			if err != nil || len(gs) != 1 || gs[0].Key != tc.dir {
				t.Errorf("by dir = %+v, %v; want %q", gs, err, tc.dir)
			}
			oc := ovCatalog(d)
			oc.SetPlaces(folderFixture())
			ov, err := oc.Overview(ovQuery(time.Hour, 3))
			if err != nil {
				t.Fatal(err)
			}
			if l := laneOf(t, ov, "s"); l.Dir != tc.dir || l.Project != tc.start {
				t.Errorf("lane dir %q project %q, want %q %q", l.Dir, l.Project, tc.dir, tc.start)
			}
		})
	}
}

func TestFolderRollupAgrees(t *testing.T) {
	c := New()
	c.Upsert(locSession("a", px("/home/dev"), wd(px("/home/dev/proj"), 2, 0)))
	c.Upsert(locSession("b", px("/home/dev"), wd(px("/home/dev/proj"), 0, 2)))
	c.Upsert(locSession("c", px("/w"), wd(px("/w-b"), 1, 0)))
	c.SetPlaces(folderFixture())
	total := c.Total(Filter{}).TotalUSD
	gs, _ := c.Groups(GroupDir, Filter{})
	byGroup := map[string]float64{}
	var sumG, sumR float64
	for _, g := range gs {
		byGroup[g.Key] += g.Money.TotalUSD
		sumG += g.Money.TotalUSD
	}
	for _, r := range c.Rollup(Filter{}, ByDir) {
		sumR += r.TotalUSD
		wantNear(t, "dir "+r.Dir, r.TotalUSD, byGroup[r.Dir])
	}
	wantNear(t, "groups", sumG, total)
	wantNear(t, "rollup", sumR, total)
	if len(byGroup) != 3 || byGroup[px("/home/dev/proj")] == 0 || byGroup[px("/home/dev")] == 0 || byGroup[px("/w")] == 0 {
		t.Errorf("by dir = %v", byGroup)
	}
}

// A session that started in no repository and stopped inside the checkout it edited: the start
// directory decides, not where it stopped (Cwd), so the folder still follows the work.
func TestFolderStartedOutsideStoppedInside(t *testing.T) {
	d := locSession("s", px("/home/dev"), wd(px("/home/dev/proj"), 2, 0))
	d.Cwd = px("/home/dev/proj")
	p, c := primary(t, folderFixture(), d)
	if p.Checkout != px("/home/dev/proj") {
		t.Errorf("checkout %q, want /home/dev/proj", p.Checkout)
	}
	gs, err := c.Groups(GroupDir, Filter{})
	if err != nil || len(gs) != 1 || gs[0].Key != px("/home/dev/proj") {
		t.Errorf("by dir = %+v, %v; want /home/dev/proj", gs, err)
	}
}
