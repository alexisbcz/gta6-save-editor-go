package storyskip

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

var oceanAdds = []string{"f17f1279", "ae78970f", "3ad0562c", "c90e04b5"}

// hook is what the pass hook inserts for one passed content name.
func hook(g *Graph, comp *[]string, stat, c string) string {
	have := map[string]bool{}
	for _, x := range *comp {
		have[x] = true
	}
	add := func(h string) {
		if !have[h] {
			have[h] = true
			*comp = append(*comp, h)
		}
	}
	if !g.Filt[c] || have[c] {
		return stat
	}
	add(c)
	if stat != c && stat != g.StatFreeze {
		stat = c
	}
	for _, h := range g.Backfill[c] {
		add(h)
	}
	if g.OceanBeach[c] {
		add("f17f1279")
		if !have["de5b4ebf"] {
			add("ae78970f")
		}
		if !have["d3fdd3be"] {
			add("3ad0562c")
		}
		add("c90e04b5")
	}
	return stat
}

// Award is cash a passed award node pays.
type Award struct {
	Node string  `json:"node"`
	Cash float64 `json:"cash"`
}

// Place is the chapter start's character and spot.
type Place struct {
	Who     string    `json:"who"`
	Pos     []string  `json:"pos"`
	Heading string    `json:"heading"`
	Applied bool      `json:"applied"`
	Was     *PlaceWas `json:"was,omitempty"`
	Changed *bool     `json:"changed,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// PlaceWas is who and where the save had.
type PlaceWas struct {
	Who     string   `json:"who"`
	Pos     []string `json:"pos"`
	Heading string   `json:"heading"`
}

// Report says what a skip, complete or rewind did (the upstream report, field for field).
type Report struct {
	Target             string   `json:"target"`
	Awards             []Award  `json:"awards"`
	Cash               float64  `json:"cash"`
	Chapter            int      `json:"chapter"`
	Passes             []Pass   `json:"passes"`
	Pushes             []Push   `json:"pushes"`
	Holds              []Push   `json:"holds"`
	Markers            [][3]any `json:"markers"`
	Active             [2]int   `json:"active"`
	Finished           [2]int   `json:"finished"`
	CompletionsAdded   []string `json:"completionsAdded"`
	CompletionsRemoved []string `json:"completionsRemoved"`
	AheadRecords       []string `json:"aheadRecords"`
	Stat702            string   `json:"stat702"`
	StoryPct           float64  `json:"storyPct"`
	TotalPct           float64  `json:"totalPct"`
	HeaderPct          float64  `json:"headerPct"`
	Label              string   `json:"label"`
	TokensAdded        []string `json:"tokensAdded"`
	TokensRemoved      []string `json:"tokensRemoved"`
	Flags              []string `json:"flags"`
	GuidsAdded         []string `json:"guidsAdded"`
	DiscoveryNew       []string `json:"discoveryNew"`
	OffersNew          []string `json:"offersNew"`
	No88b7a27fRow      []string `json:"no88b7a27fRow"`
	OnOffer            []string `json:"onOffer"`
	StatefulInProgress []string `json:"statefulInProgress"`
	StatefulPushed     []string `json:"statefulPushed"`
	NotWritten         []string `json:"notWritten"`
	Place              *Place   `json:"place,omitempty"`
	Rewind             bool     `json:"rewind,omitempty"`
}

// Result is a skip's changed block texts (by hash) and its report.
type Result struct {
	Texts  map[string]string
	Report *Report
}

func nz[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func contains(s []string, x string) bool {
	for _, y := range s {
		if y == x {
			return true
		}
	}
	return false
}

func sortSigned(s []string) {
	sort.SliceStable(s, func(i, j int) bool { return s32(s[i]) < s32(s[j]) })
}

func strData(h string) *jsonx.Value { return jsonx.NewObj("$data", jsonx.NewStr(h)) }

type writeOpts struct {
	ahead *OSet[string]
	drop  bool
}

// write puts the runner's end state and the pass side effects into the blocks.
func write(g *Graph, texts map[string]string, B blocks, S0 *State, r *Runner, out *playOut, why string, o writeOpts) (*Result, error) {
	if o.ahead == nil {
		o.ahead = NewOSet[string]()
	}
	fl := get(B["flow"].body, "$0xb1c573d9")
	type ak struct {
		x uint32
		v [2]int
	}
	var act []ak
	r.Active.Each(func(x uint32, v *[2]int) { act = append(act, ak{x, *v}) })
	sort.SliceStable(act, func(i, j int) bool { return int32(act[i].x) < int32(act[j].x) })
	var al []*jsonx.Value
	for _, a := range act {
		al = append(al, jsonx.NewObj("$0xe30a73b2", jsonx.NewInt(int64(int32(a.x))), "$0xfd24cf9c", jsonx.NewInt(int64(a.v[0])), "$0x7c27f103", jsonx.NewInt(int64(a.v[1]))))
	}
	fl.Set("$0xaabfe8db", jsonx.NewArr(al...))
	fin := r.Finished.Values()
	sort.SliceStable(fin, func(i, j int) bool { return int32(fin[i]) < int32(fin[j]) })
	if len(fin) == 0 {
		fin = []uint32{0}
	}
	var fll []*jsonx.Value
	for _, x := range fin {
		fll = append(fll, jsonx.NewObj("$0xe30a73b2", jsonx.NewInt(int64(int32(x)))))
	}
	fl.Set("$0xe528edb8", jsonx.NewArr(fll...))
	guids, guidAdd := map[string]bool{}, []string{}
	for _, gd := range S0.Guids {
		guids[gd] = true
	}
	for _, x := range out.Ran {
		if gd, ok := g.Guid[x]; ok && gd != "" && !guids[gd] {
			guids[gd] = true
			guidAdd = append(guidAdd, gd)
			l := get(fl, "$0x93206268")
			l.A = append(l.A, jsonx.NewObj("$0x7ba4461c", strData(gd)))
		}
	}
	var passed []string
	passedSet := map[string]bool{}
	for _, p := range out.Passes {
		if c, ok := g.Content[parseHex(p.Node)]; ok && c[0] != "" {
			passed = append(passed, c[0])
			passedSet[c[0]] = true
		}
	}
	comp := append([]string(nil), S0.Completions...)
	stat := S0.Stat702
	if o.drop {
		var k []string
		for _, c := range comp {
			if !(o.ahead.Has(c) && passedSet[c] && g.Filt[c]) {
				k = append(k, c)
			}
		}
		comp = k
	}
	for _, c := range passed {
		stat = hook(g, &comp, stat, c)
	}
	sortSigned(comp)
	var dropped []string
	if o.drop && o.ahead.Len() > 0 {
		A := aheadOf(g, &State{Active: r.Active, Finished: r.Finished, Tokens: r.Tokens, Flags: r.Flags, CType: S0.CType, Completions: comp})
		for _, c := range comp {
			if A.Has(c) && !passedSet[c] && S0.hasCompletion(c) {
				dropped = append(dropped, c)
			}
		}
		var k []string
		for _, c := range comp {
			if !contains(dropped, c) {
				k = append(k, c)
			}
		}
		comp = k
	}
	cl := B["comp"].body
	old := map[string]*jsonx.Value{}
	for _, e := range arr(get(cl, "$0x7ed0c5af")) {
		old[dat(e.Get("$0xea0ddfb4"))] = e
	}
	var cll []*jsonx.Value
	for _, h := range comp {
		if e := old[h]; e != nil {
			cll = append(cll, e)
		} else {
			cll = append(cll, jsonx.NewObj("$0xea0ddfb4", strData("0x"+h), "$0x56a4ee91", jsonx.NewInt(1)))
		}
	}
	cl.Set("$0x7ed0c5af", jsonx.NewArr(cll...))
	// ContentTags
	tg := B["tags"].body
	tid := func(e *jsonx.Value) uint32 { return parseHex(dat(e.Get("$0x964561c1"))) }
	r.G.HolderTok.Each(func(x, t uint32) {
		if r.Active.Has(x) {
			r.Tokens.Add(t)
		}
	})
	var tokAdd, tokDel []uint32
	r.Tokens.Each(func(t uint32) {
		if !S0.Tokens.Has(t) {
			tokAdd = append(tokAdd, t)
		}
	})
	S0.Tokens.Each(func(t uint32) {
		if !r.Tokens.Has(t) {
			tokDel = append(tokDel, t)
		}
	})
	var tl []*jsonx.Value
	for _, e := range arr(get(tg, "$0x87fcfc4b")) {
		if r.Tokens.Has(tid(e)) {
			tl = append(tl, e)
		}
	}
	sort.SliceStable(tokAdd, func(i, j int) bool { return tokAdd[i] < tokAdd[j] })
	for _, t := range tokAdd {
		tl = append(tl, jsonx.NewObj("$0x964561c1", strData("0x"+hx(t)), "$0xc4a17a2d", jsonx.NewInt(0), "$0x75ccd129", jsonx.NewInt(0)))
	}
	sort.SliceStable(tl, func(i, j int) bool { return tid(tl[i])&0x1ff < tid(tl[j])&0x1ff })
	tg.Set("$0x87fcfc4b", jsonx.NewArr(tl...))
	// ScriptContentPersistent flags
	fls := get(B["cp"].body, "$0x7e28a2a9")
	var flagSet []string
	r.Flags.Each(func(k uint32, v bool) {
		if was, ok := S0.Flags.Get(k); ok && was == v {
			return
		}
		flagSet = append(flagSet, fmt.Sprintf("%s=%t", hx(k), v))
		for _, e := range fls.A {
			if parseHex(dat(e.Get("$0x6098a50e"))) == k {
				e.Set("$0xf4e53011", jsonx.NewBool(v))
				return
			}
		}
		fls.A = append(fls.A, jsonx.NewObj("$0x6098a50e", strData("0x"+hx(k)), "$0xf4e53011", jsonx.NewBool(v)))
	})
	// Discovery
	endTok := parseHex(g.Chapters[4].CompleteToken)
	ends := r.Tokens.Has(endTok) && !S0.Tokens.Has(endTok)
	ds := B["disc"].body
	ent := map[string]*jsonx.Value{}
	dl := get(ds, "$0xe7c7e525")
	for _, e := range arr(dl) {
		ent[dat(e.Get("$0xacec22be"))] = e
	}
	var discNew []string
	for _, c := range passed {
		if e := ent[c]; e != nil {
			e.Set("$0x56df0684", jsonx.NewInt(int64(jsonx.ToInt32(num(e.Get("$0x56df0684")))|doneBit)))
		} else if g.Filt[c] && !g.NoDiscovery[c] {
			ne := jsonx.NewObj("$0xacec22be", strData("0x"+c), "$0x56df0684", jsonx.NewInt(offeredDone))
			dl.A = append(dl.A, ne)
			ent[c] = ne
			discNew = append(discNew, c)
		}
	}
	ol := get(ds, "$0x84a65919")
	var kept []*jsonx.Value
	for _, e := range arr(ol) {
		if !passedSet[dat(e)] {
			kept = append(kept, e)
		}
	}
	ol = jsonx.NewArr(kept...)
	ds.Set("$0x84a65919", ol)
	var offers []string
	for _, x := range r.Active.Keys() {
		if !contentTypes[g.ty(x)] {
			continue
		}
		cc, has := g.Content[x]
		c, kind := cc[0], cc[1]
		if ends && has {
			if e := ent[c]; e != nil && num(e.Get("$0x56df0684")) == offerVal && offerKinds[kind] {
				e.Set("$0x56df0684", jsonx.NewInt(0x40))
			}
		}
		if S0.Active.Has(x) || c == "" || !offerKinds[kind] || !g.Filt[c] || g.NoDiscovery[c] || ent[c] != nil || passedSet[c] {
			continue
		}
		v := int64(offerVal)
		if ends {
			v = 0x40
		}
		ne := jsonx.NewObj("$0xacec22be", strData("0x"+c), "$0x56df0684", jsonx.NewInt(v))
		dl.A = append(dl.A, ne)
		ent[c] = ne
		ol.A = append(ol.A, strData("0x"+c))
		offers = append(offers, c)
	}
	// Stats_2
	rows := statRows(B["stats"].body)
	setRow := func(key string, v *jsonx.Value) bool {
		x, ok := rows.Get(key)
		if ok {
			x.arr.A[x.i] = v
		}
		return ok
	}
	if !setRow("702d5a0c.00000000@"+storyScope, jsonx.NewInt(int64(s32(stat)))) {
		return nil, errors.New("the save has no stat 702d5a0c")
	}
	var noRow []string
	for _, c := range passed {
		hit := false
		for _, h := range append([]string{c}, g.Alias[c]...) {
			k := "88b7a27f.00000000@" + h
			if rows.Has(k) && setRow(k, jsonx.NewInt(1)) {
				hit = true
				break
			}
		}
		if !hit {
			noRow = append(noRow, c)
		}
	}
	done := r.Tokens.Has(endTok)
	type1 := 0
	for _, e := range cll {
		if num(e.Get("$0x56a4ee91")) == 1 {
			type1++
		}
	}
	story := 100.0
	if !done {
		story = math.Min(100, float64(float32(float64(0.99*float64(type1)))))
	}
	v := func(k string) float64 {
		x, ok := rows.Get("d3526971." + k + "@" + storyScope)
		if !ok || x.v == 0 || math.IsNaN(x.v) {
			return 0
		}
		return x.v
	}
	a1 := v("00000000") - float64(0.5*v("ae6e9c22"))
	a2 := float64(float64(0.02*v("986f9d9b"))+float64(0.01*v("7f85cc27"))) + 0.076508
	rest := math.Max(a1, a2)
	total := float64(float32(float64(0.5*story) + rest))
	changed := len(comp) != len(S0.Completions)
	for _, c := range comp {
		if !S0.hasCompletion(c) {
			changed = true
		}
	}
	if changed {
		setRow("d3526971.ae6e9c22@"+storyScope, jsonx.NewRaw(jsonx.ToFixed(story, 6)))
		setRow("d3526971.00000000@"+storyScope, jsonx.NewRaw(jsonx.ToFixed(total, 6)))
	}
	res := map[string]string{}
	for _, b := range BLOCK {
		if t := jsonx.Stringify(B[b.K].o); t != texts[b.H] {
			res[b.H] = t
		}
	}
	var onOffer, waiting []string
	for _, x := range r.Active.Keys() {
		if contentTypes[g.ty(x)] {
			if c, ok := g.Content[x]; ok && missionKinds[c[1]] {
				onOffer = append(onOffer, HX(x)+" "+g.title(x))
			}
		}
		if s := g.Stateful[g.ty(x)]; s != "" {
			waiting = append(waiting, HX(x)+" "+s)
		}
	}
	var awarded []Award
	seenAw := map[string]bool{}
	cash := 0.0
	for _, e := range r.Log {
		if e.What != "activated" {
			continue
		}
		h := HX(e.Node)
		if seenAw[h] {
			continue
		}
		seenAw[h] = true
		if c, ok := g.Awards[h]; ok && c != 0 {
			awarded = append(awarded, Award{h, c})
			cash += c
		}
	}
	var added []string
	for _, h := range comp {
		if !S0.hasCompletion(h) {
			added = append(added, h)
		}
	}
	var statefulPushed []string
	for _, p := range out.Pushes {
		if s := g.Stateful[p.Type]; s != "" {
			statefulPushed = append(statefulPushed, p.Node+" "+s)
		}
	}
	label := stat
	if n, ok := g.Names[stat]; ok && n[1] != "" {
		label = n[1]
	}
	hexes := func(xs []uint32) []string {
		out := []string{}
		for _, x := range xs {
			out = append(out, hx(x))
		}
		return out
	}
	headerPct := story
	if done {
		headerPct = total
	}
	rep := &Report{
		Target: why, Awards: nz(awarded), Cash: cash, Chapter: out.Chapter, Passes: nz(out.Passes), Pushes: nz(out.Pushes), Holds: nz(out.Holds), Markers: nz(out.Markers),
		Active: [2]int{S0.Active.Len(), r.Active.Len()}, Finished: [2]int{S0.Finished.Len(), r.Finished.Len()},
		CompletionsAdded: nz(added), CompletionsRemoved: nz(dropped), AheadRecords: nz(o.ahead.Values()), Stat702: stat, StoryPct: story, TotalPct: total, HeaderPct: headerPct,
		Label:       "(Autosave) " + label,
		TokensAdded: hexes(tokAdd), TokensRemoved: hexes(tokDel), Flags: nz(flagSet), GuidsAdded: nz(guidAdd),
		DiscoveryNew: nz(discNew), OffersNew: nz(offers), No88b7a27fRow: nz(noRow), OnOffer: nz(onOffer), StatefulInProgress: nz(waiting),
		StatefulPushed: nz(statefulPushed),
		NotWritten: []string{
			"what the skipped missions' own scripts write: money and bank ledger, items, vehicles, phone contacts and texts, unlocks, social / news, heist and payment records, objective records, script-only tokens and flags (954f931d, a737b4c8, ...)",
			"stat 6c7628d0 (mission time) and the per-character counters 2c89e9c5",
			"nodes the game would have fired by itself on the way (texts, timers, side content): the skip pushes only what the next step needs",
		},
	}
	if bad := verify(g, res, texts); len(bad) > 0 {
		if len(bad) > 8 {
			bad = bad[:8]
		}
		return nil, errors.New("the written story does not pass its own checks: " + strings.Join(bad, "; "))
	}
	return &Result{Texts: res, Report: rep}, nil
}

func merged(base, changed map[string]string) map[string]string {
	t := make(map[string]string, len(base)+len(changed))
	for k, v := range base {
		t[k] = v
	}
	for k, v := range changed {
		t[k] = v
	}
	return t
}

// Verify checks the invariants of a written story (order, duplicates, graph, counts and masks, holder tokens, token order).
func Verify(g *Graph, changed, base map[string]string) []string { return verify(g, changed, base) }

func verify(g *Graph, changed, base map[string]string) (bad []string) {
	defer func() {
		if r := recover(); r != nil {
			bad = append(bad, fmt.Sprint(r))
		}
	}()
	t := merged(base, changed)
	ok := func(c bool, m string) {
		if !c {
			bad = append(bad, m)
		}
	}
	S, err := Read(t)
	if err != nil {
		return []string{err.Error()}
	}
	B, _ := open(t)
	fl := get(B["flow"].body, "$0xb1c573d9")
	inc := func(l []int32) bool {
		for i := 1; i < len(l); i++ {
			if l[i-1] >= l[i] {
				return false
			}
		}
		return true
	}
	ids := func(l []*jsonx.Value) []int32 {
		var out []int32
		for _, e := range l {
			out = append(out, jsonx.ToInt32(num(e.Get("$0xe30a73b2"))))
		}
		return out
	}
	ok(inc(ids(arr(get(fl, "$0xaabfe8db")))), "in-progress list not in signed-id order or has duplicates")
	ok(inc(ids(arr(get(fl, "$0xe528edb8")))), "finished list not in signed-id order or has duplicates")
	var cs []int32
	for _, h := range S.Completions {
		cs = append(cs, s32(h))
	}
	ok(inc(cs), "completion list not in signed-id order or has duplicates")
	was := map[string]float64{}
	func() {
		defer func() { _ = recover() }()
		if ob, err := open(base); err == nil {
			for _, e := range arr(get(ob["comp"].body, "$0x7ed0c5af")) {
				was[dat(e.Get("$0xea0ddfb4"))] = num(e.Get("$0x56a4ee91"))
			}
		}
	}()
	allOK := true
	for _, e := range arr(get(B["comp"].body, "$0x7ed0c5af")) {
		k := num(e.Get("$0x56a4ee91"))
		w, has := was[dat(e.Get("$0xea0ddfb4"))]
		if !(k == 1 || (has && w == k)) {
			allOK = false
			break
		}
	}
	ok(allOK, "completion type not 1 on an entry the source did not have")
	gs := map[string]bool{}
	for _, x := range S.Guids {
		gs[x] = true
	}
	ok(len(gs) == len(S.Guids), "duplicate content GUID")
	S.Finished.Each(func(x uint32) { ok(g.N.Has(x), fmt.Sprintf("finished %s not in the graph", HX(x))) })
	var was0 *OMap[uint32, *[2]int]
	if s0, err := Read(base); err == nil {
		was0 = s0.Active
	} else {
		was0 = NewOMap[uint32, *[2]int]()
	}
	S.Active.Each(func(x uint32, a *[2]int) {
		n := g.node(x)
		if n == nil {
			bad = append(bad, fmt.Sprintf("in progress %s not in the graph", HX(x)))
			return
		}
		ok(!S.Finished.Has(x), fmt.Sprintf("%s both in progress and finished", HX(x)))
		if w, has := was0.Get(x); has && w[0] == a[0] && w[1] == a[1] {
			return
		}
		k, m := a[0], a[1]
		ok(k >= 1 && k <= max(n.Max, 1) && (k == 1 || n.Type == tAND || n.Type == tNJOIN), fmt.Sprintf("%s (%s) ActivationCount %d", HX(x), n.Type, k))
		bitsOK := true
		for p, b := range portBit {
			if uint32(m)&b != 0 && !n.Ports.Has(p) {
				bitsOK = false
			}
		}
		var good bool
		if n.Type == "8ea8f71f" {
			good = m == 0 || m == 8 || m == 0x80 || m == 0x88
		} else {
			good = m == 0 || ((n.Type == "49269997" || n.Type == "cb534cdb") && m == 4) || bitsOK
		}
		ok(m&^0x1fff == 0 && good, fmt.Sprintf("%s (%s) mask 0x%x", HX(x), n.Type, m))
	})
	g.HolderTok.Each(func(x, tk uint32) {
		if S.Active.Has(x) {
			ok(S.Tokens.Has(tk), fmt.Sprintf("token %s missing while its holder %s is in progress", hx(tk), HX(x)))
		} else if S.Tokens.Has(tk) && !g.SetTok[tk] {
			other := false
			g.HolderTok.Each(func(y, u uint32) {
				if u == tk && S.Active.Has(y) {
					other = true
				}
			})
			if !other {
				bad = append(bad, fmt.Sprintf("token %s present, its holder %s not in progress", hx(tk), HX(x)))
			}
		}
	})
	var tl []int
	for _, e := range arr(get(B["tags"].body, "$0x87fcfc4b")) {
		tl = append(tl, int(parseHex(dat(e.Get("$0x964561c1")))&0x1ff))
	}
	start, end, good := 0, -1, true
	for _, b := range tl {
		if b > end+1 {
			start = b
		}
		end = max(b, end+1)
		if !(b >= start && end < 0x200) {
			good = false
			break
		}
	}
	ok(good, "tokens not in bucket (token & 0x1ff, linear probing) order")
	ok(len(tl) == S.Tokens.Len(), "duplicate token")
	return bad
}

// MenuWord is the load menu's header word (blob 0 +0x154) after a skip: bits 31-25 total %, 24-18 story %, 15-8 the
// index of the last completed mission in the game's mission list (kept when not known).
func MenuWord(g *Graph, w uint32, R *Report) (uint32, bool) {
	p := func(x float64) uint32 {
		if x > 100 {
			return 127
		}
		return uint32(math.Floor(float64(math.Min(math.Max(x, 0), 100)*1.27) + 0.5))
	}
	i, known := g.MenuIndex[R.Stat702]
	mid := w & 0xff00
	if known {
		mid = uint32(i) << 8
	}
	return (w & 0x300ff) | mid | p(R.StoryPct)<<18 | p(R.TotalPct)<<25, known
}
