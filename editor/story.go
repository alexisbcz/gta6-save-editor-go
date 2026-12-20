package editor

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
	"github.com/alexisbcz/gta6-save-editor-go/storyskip"
)

// CheckBuild lists how the folder's story saves differ from the build the data is for (the page's checkBuild); an edit
// of a save from another build may not load in the game.
func (f *Folder) CheckBuild() []string {
	var out []string
	b := f.Data.Build
	for _, e := range f.Entries {
		if e.C.Kind != "story" {
			continue
		}
		who, c := e.Short(), e.C
		if a := savecore.U32(c.B0, 4); a != b.Asav {
			out = append(out, fmt.Sprintf("%s: save header version %d (the data knows %d)", who, a, b.Asav))
		}
		if c.Jsav.Ver != b.Jsav {
			out = append(out, fmt.Sprintf("%s: save document version %d (the data knows %d)", who, c.Jsav.Ver, b.Jsav))
		}
		sv := ""
		if k := indexOf(c.Jsav, "029bbf82"); k >= 0 {
			if m := regexp.MustCompile(`"\$0x2e4a1cda":(\d+)`).FindStringSubmatch(e.Docs[k].Orig); m != nil {
				sv = m[1]
			}
		}
		if sv != strconv.Itoa(b.SaveVersion) {
			if sv == "" {
				sv = "missing"
			}
			out = append(out, fmt.Sprintf("%s: saveVersion %s (the data knows %d)", who, sv, b.SaveVersion))
		}
		have := map[string]bool{}
		var unknown, gone []string
		for _, je := range c.Jsav.Entries {
			h := savecore.Hex(je.Hash)
			have[h] = true
			if _, ok := f.Data.Schema.B[h]; !ok {
				unknown = append(unknown, h)
			}
		}
		for h := range f.Data.Schema.B {
			if !have[h] {
				n := f.Data.NameOf(h)
				if n == "" {
					n = h
				}
				gone = append(gone, n)
			}
		}
		sort.Strings(gone)
		if len(unknown) > 0 {
			out = append(out, fmt.Sprintf("%s: %d block(s) the data does not know (%s; kept as they are)", who, len(unknown), strings.Join(unknown, ", ")))
		}
		if len(gone) > 0 {
			out = append(out, fmt.Sprintf("%s: %d block(s) missing (%s)", who, len(gone), strings.Join(gone, ", ")))
		}
	}
	return out
}

func indexOf(j *savecore.Jsav, h string) int {
	for k, e := range j.Entries {
		if savecore.Hex(e.Hash) == h {
			return k
		}
	}
	return -1
}

// Applied says what applying a story result did besides the blocks.
type Applied struct {
	Header     bool
	MenuKnown  bool
	CashTo     string
	CashAdded  float64
	CashNoRoom bool
}

// ApplyStory puts a skip/complete/rewind result into the story entry as the page's Apply does: the changed blocks,
// the award cash to `give` ("" nobody, "auto" the pocket with the most room), and the header the game's autosave
// would write (label, completion, load-menu word) when the completion records changed.
func (e *Entry) ApplyStory(r *storyskip.Result, give string) (*Applied, error) {
	g, err := e.d.Graph()
	if err != nil {
		return nil, err
	}
	if err := e.ReplaceTexts(r.Texts); err != nil {
		return nil, err
	}
	R := r.Report
	a := &Applied{}
	if R.Cash > 0 && !R.Rewind && give != "" {
		all, err := e.CashEntries()
		if err != nil {
			return nil, err
		}
		var pockets []*Cash
		for _, c := range all {
			if CashWho[c.Label] != "" {
				pockets = append(pockets, c)
			}
		}
		if give == "auto" {
			give = ""
			if len(pockets) > 0 {
				room := func(c *Cash) float64 { return float64(c.Cap) - jsNumber(c.doc.Literal(c.n)) }
				p := append([]*Cash(nil), pockets...)
				sort.SliceStable(p, func(i, j int) bool { return room(p[i]) > room(p[j]) })
				give = p[0].Label
			}
		}
		var to *Cash
		for _, c := range pockets {
			if c.Label == give {
				to = c
				break
			}
		}
		if to != nil {
			capF := math.Inf(1)
			if to.Cap >= 0 {
				capF = float64(to.Cap)
			}
			v := math.Min(capF, jsNumber(to.doc.Literal(to.n))+R.Cash)
			if err := e.SetCash(to, jsonx.NumberString(v)); err != nil {
				return nil, err
			}
			a.CashTo, a.CashAdded = to.Label, R.Cash
		} else {
			a.CashNoRoom = len(pockets) == 0
		}
	}
	if len(R.CompletionsAdded) > 0 || len(R.CompletionsRemoved) > 0 {
		pct := float32(R.HeaderPct)
		label := R.Label
		w := e.C.MenuWord()
		if e.C.NewMenuWord != nil {
			w = *e.C.NewMenuWord
		}
		word, known := storyskip.MenuWord(g, w, R)
		e.C.NewCompletion, e.C.NewLabel, e.C.NewMenuWord = &pct, &label, &word
		a.Header, a.MenuKnown = true, known
	}
	return a, nil
}

// Row is one row of the Missions tab: a chain step with its variants folded, or another mission.
type Row struct {
	M     storyskip.MissionState
	Step  *int
	Parts []storyskip.MissionState
	State string
	Offer *storyskip.MissionState
	Ahead bool
}

// FlowRows folds the mission list as the page's Missions tab does.
func FlowRows(g *storyskip.Graph, ms []storyskip.MissionState) []*Row {
	var rows []*Row
	by := map[int]*Row{}
	for _, m := range ms {
		step := g.ByNode[parseHex(m.Node)].Step
		if step != nil {
			if r := by[*step]; r != nil {
				r.Parts = append(r.Parts, m)
				continue
			}
		}
		r := &Row{M: m, Step: step, Parts: []storyskip.MissionState{m}}
		rows = append(rows, r)
		if step != nil {
			by[*step] = r
		}
	}
	for _, r := range rows {
		has := func(s string) bool {
			for _, p := range r.Parts {
				if p.State == s {
					return true
				}
			}
			return false
		}
		all := true
		for _, p := range r.Parts {
			if p.State != "cut off" {
				all = false
			}
		}
		switch {
		case has("done"):
			r.State = "done"
		case has("on offer"):
			r.State = "on offer"
		case all:
			r.State = "cut off"
		default:
			r.State = "not yet"
		}
		for i := range r.Parts {
			if r.Parts[i].State == "on offer" && r.Offer == nil {
				p := r.Parts[i]
				r.Offer = &p
			}
			if r.Parts[i].AheadRecord {
				r.Ahead = true
			}
		}
	}
	return rows
}

func parseHex(s string) uint32 {
	v, _ := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 32)
	return uint32(v)
}

// Untitled says whether a mission has no readable title.
func Untitled(m storyskip.MissionState) bool {
	return m.Title == "" || regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(m.Title)
}

// Where is the chapter the story is in, from the game's own markers (the page's storyWhere): 6 once it is complete.
func Where(g *storyskip.Graph, S *storyskip.State, rows []*Row) (int, string) {
	has := func(h string) bool { return S.Tokens.Has(parseHex(h)) }
	var on *storyskip.Chapter
	for i := range g.Chapters {
		if S.Active.Has(parseHex(g.Chapters[i].Holder)) {
			on = &g.Chapters[i]
		}
	}
	var next *Row
	for _, r := range rows {
		if r.Step != nil && r.State == "on offer" && (next == nil || *r.Step < *next.Step) {
			next = r
		}
	}
	then := ""
	if next != nil {
		t := next.M.Title
		if Untitled(next.M) {
			t = "an unnamed mission"
		}
		then = " Next in the story: " + t + ", on offer."
	}
	if has(g.Chapters[4].CompleteToken) {
		return 6, "The story is complete." + then
	}
	ch := 0
	if on != nil {
		ch = on.N
	} else {
		m := 0
		for _, c := range g.Chapters {
			if has(c.CompleteToken) && c.N > m {
				m = c.N
			}
		}
		ch = min(5, 1+m)
	}
	return ch, g.Chapters[ch-1].Title + "." + then
}
