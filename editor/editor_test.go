package editor

// These tests need the data folder made by `gta6save prepare` (GTA6_SAVE_DATA) and a folder of story saves from
// build 1.0.2.1 (GTA6_TEST_SAVES). They skip themselves when either is unset; they never write to GTA6_TEST_SAVES.

import (
	"bytes"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexisbcz/gta6-save-editor-go/gamedata"
	"github.com/alexisbcz/gta6-save-editor-go/storyskip"
)

func setup(t *testing.T) *Folder {
	t.Helper()
	dd, sd := os.Getenv("GTA6_SAVE_DATA"), os.Getenv("GTA6_TEST_SAVES")
	if dd == "" || sd == "" {
		t.Skip("set GTA6_SAVE_DATA (a prepared data folder) and GTA6_TEST_SAVES (a saves folder) to run")
	}
	d, err := gamedata.Load(dd)
	if err != nil {
		t.Fatal(err)
	}
	// work on a copy
	dst := t.TempDir()
	err = filepath.Walk(sd, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(sd, p)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := Open(dst, d)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRebuildUnchanged(t *testing.T) {
	f := setup(t)
	for _, e := range f.Entries {
		b0, b1, err := f.Data.Codec.BuildChecked(e.C)
		if err != nil {
			t.Fatalf("%s: %v", e.Short(), err)
		}
		if e.C.Kind != "story" {
			o0, _ := os.ReadFile(filepath.Join(e.Dir, "0"))
			o1, _ := os.ReadFile(filepath.Join(e.Dir, "1"))
			if !bytes.Equal(b0, o0) || !bytes.Equal(b1, o1) {
				t.Errorf("%s: an unchanged %s container does not rebuild byte for byte", e.Short(), e.C.Kind)
			}
		}
	}
}

func TestExportImportIdentity(t *testing.T) {
	f := setup(t)
	for _, e := range f.Entries {
		b, err := e.Export()
		if err != nil {
			t.Fatal(err)
		}
		ch, err := e.Import(b)
		if err != nil {
			t.Fatalf("%s: %v", e.Short(), err)
		}
		if len(ch) != 0 || e.Dirty() {
			t.Errorf("%s: an unchanged export imports as %d change(s)", e.Short(), len(ch))
		}
	}
}

func TestStoryOps(t *testing.T) {
	f := setup(t)
	g, err := f.Data.Graph()
	if err != nil {
		t.Fatal(err)
	}
	e := f.Story()
	if e == nil {
		t.Skip("no story save")
	}
	texts := e.Texts()
	ms, err := storyskip.Missions(g, texts)
	if err != nil {
		t.Fatal(err)
	}
	var offer *storyskip.MissionState
	for i := range ms {
		if ms[i].State == "on offer" && ms[i].Kind == "storymission" {
			offer = &ms[i]
			break
		}
	}
	if offer == nil {
		t.Skip("no story mission on offer")
	}
	res, err := storyskip.Complete(g, texts, offer.Node, 0, storyskip.Options{Ending: "A", DropAhead: true, Place: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyStory(res, "auto"); err != nil {
		t.Fatal(err)
	}
	built, err := f.Build(e, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Backup(t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write(built); err != nil {
		t.Fatal(err)
	}
	f2, err := Open(f.Root, f.Data)
	if err != nil {
		t.Fatal(err)
	}
	if f2.Story().Name != e.Name {
		t.Error("the edited save is not the one the game opens")
	}
	ms2, err := storyskip.Missions(g, f2.Story().Texts())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms2 {
		if m.Node == offer.Node && m.State != "done" {
			t.Errorf("%s is %s after complete", m.ID, m.State)
		}
	}
	if !strings.HasSuffix(p, ".zip") {
		t.Error(p)
	}
}

func TestMoneyOps(t *testing.T) {
	f := setup(t)
	e := f.Story()
	all, err := e.CashEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Skip("no cash in this save")
	}
	if _, err := e.MaxMoney(); err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if CashWho[c.Label] != "" && c.Value().Int64() != c.Cap {
			t.Errorf("%s is %s, cap %d", c.Label, c.Value(), c.Cap)
		}
	}
	for _, a := range Accounts {
		st, _ := e.Account(a.Kind)
		if len(st.Stacks) == 0 {
			continue
		}
		total, left, err := e.SetAccount(a.Kind, "123456789")
		if err != nil {
			t.Fatal(err)
		}
		if new(big.Int).Add(total, left).String() != "123456789" {
			t.Error("total and left do not add up")
		}
	}
	if _, err := f.Build(e, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestAddCheckingStacks(t *testing.T) {
	f := setup(t)
	for _, e := range f.Entries {
		if e.C.Kind != "story" || e.BlockIndex("Inventory_2") < 0 {
			continue
		}
		before, err := e.Account("checking")
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.SetAccountWith("checking", "200000", true)
		if err != nil {
			t.Fatalf("%s: %v", e.Short(), err)
		}
		if res.Total.String() != "200000" || res.Left.Sign() != 0 {
			t.Errorf("%s: total %s, left %s", e.Short(), res.Total, res.Left)
		}
		after, _ := e.Account("checking")
		if len(after.Stacks) != len(before.Stacks)+len(res.Added) || len(after.Stacks) < 3 {
			t.Errorf("%s: %d stacks before, %d added, %d after", e.Short(), len(before.Stacks), len(res.Added), len(after.Stacks))
		}
		seen := map[string]bool{}
		all, _ := e.CashEntries()
		for _, c := range all {
			if seen[c.GUID] {
				t.Errorf("%s: guid %s twice", e.Short(), c.GUID)
			}
			seen[c.GUID] = true
		}
		// nothing more to add for the same amount
		if again, err := e.AddAccountStacks("checking", big.NewInt(200000)); err != nil || len(again) != 0 {
			t.Errorf("%s: added again %v %v", e.Short(), again, err)
		}
		// a stat copy out of step is brought to the total even when the stacks already hold it
		st := Accounts[0].Stat
		if n, _ := e.syncStat(st, 0, false, "200000", "0", false); n > 0 {
			r2, err := e.SetAccountWith("checking", "200000", false)
			if err != nil {
				t.Fatal(err)
			}
			if r2.StatRows < n || r2.Ledger {
				t.Errorf("%s: stat rows %d (want at least %d), ledger %v", e.Short(), r2.StatRows, n, r2.Ledger)
			}
		}
		if _, err := e.AddAccountStacks("savings", big.NewInt(1)); err == nil {
			t.Error("savings stacks were added")
		}
	}
	built, err := f.Build(f.Story(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write(built); err != nil {
		t.Fatal(err)
	}
	f2, err := Open(f.Root, f.Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f2.Entries {
		if e.C.Kind != "story" || e.BlockIndex("Inventory_2") < 0 {
			continue
		}
		acc, err := e.Account("checking")
		if err != nil || acc.Total.String() != "200000" {
			t.Errorf("%s reopened: checking %v %v", e.Short(), acc.Total, err)
		}
	}
}

func TestMemStoreMatchesDisk(t *testing.T) {
	f := setup(t)
	names, err := f.Store.List()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, n := range names {
		if files[n], err = f.Store.ReadFile(n); err != nil {
			t.Fatal(err)
		}
	}
	m := NewMemStore(names, files)
	g, err := OpenStore("saves", m, f.Data)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Entries) != len(f.Entries) || g.Story().Name != f.Story().Name {
		t.Fatal("the folder in memory opens differently")
	}
	if _, err := g.Story().MaxMoney(); err != nil {
		t.Skip(err)
	}
	built, err := g.Build(g.Story(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Write(built); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore("saves", m, f.Data); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(m.Files[built[0].E.Rel+"/0"], files[built[0].E.Rel+"/0"]) {
		t.Error("the store was not written")
	}
}
