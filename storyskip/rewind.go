package storyskip

import (
	"errors"
	"sort"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

type ownedParts struct {
	tokens map[uint32]bool
	flags  map[uint32]bool
	guids  map[string]bool
	comps  map[string]bool
}

// owned is what the story graph and the pass hook own in the six blocks.
func (g *Graph) ownedParts() *ownedParts {
	if g.owned != nil {
		return g.owned
	}
	o := &ownedParts{tokens: map[uint32]bool{}, flags: map[uint32]bool{}, guids: map[string]bool{}, comps: map[string]bool{}}
	for _, nm := range []string{"7bf6dc5f", "6e4a88bf"} {
		for _, v := range g.P[nm] {
			o.tokens[jsonx.ToUint32(v)] = true
		}
	}
	for _, v := range g.CProps["6e4a88bf"] {
		o.tokens[jsonx.ToUint32(v)] = true
	}
	for _, m := range g.Tok {
		m.Each(func(_ uint32, ts []uint32) {
			for _, t := range ts {
				o.tokens[t] = true
			}
		})
	}
	for c := range g.Filt {
		o.comps[c] = true
	}
	for _, l := range g.Backfill {
		for _, c := range l {
			o.comps[c] = true
		}
	}
	for _, c := range oceanAdds {
		o.comps[c] = true
	}
	for _, v := range g.P["e9806307"] {
		o.flags[jsonx.ToUint32(v)] = true
	}
	for _, gd := range g.Guid {
		o.guids[gd] = true
	}
	g.owned = o
	return o
}

func startVal(v any) *jsonx.Value {
	switch x := v.(type) {
	case *jsonx.Value:
		if x.K == jsonx.Raw {
			return jsonx.NewNum(x.Float())
		}
		return x
	case bool:
		return jsonx.NewBool(x)
	}
	return jsonx.NewNull()
}

// unwind puts the owned parts back as the game's first autosave of a new game has them.
func unwind(g *Graph, texts map[string]string) (map[string]string, error) {
	st := g.Start
	if st == nil {
		return nil, errors.New("this data has no start state (storyflow.json start)")
	}
	B, err := open(texts)
	if err != nil {
		return nil, err
	}
	O := g.ownedParts()
	fl := get(B["flow"].body, "$0xb1c573d9")
	var al []*jsonx.Value
	for _, a := range st.Active {
		al = append(al, jsonx.NewObj("$0xe30a73b2", jsonx.NewInt(int64(jsonx.ToInt32(a[0]))), "$0xfd24cf9c", jsonx.NewNum(a[1]), "$0x7c27f103", jsonx.NewNum(a[2])))
	}
	fl.Set("$0xaabfe8db", jsonx.NewArr(al...))
	fl.Set("$0xe528edb8", jsonx.NewArr(jsonx.NewObj("$0xe30a73b2", jsonx.NewInt(0))))
	var gl []*jsonx.Value
	for _, gd := range st.Guids {
		gl = append(gl, jsonx.NewObj("$0x7ba4461c", strData(gd)))
	}
	for _, e := range arr(get(fl, "$0x93206268")) {
		if !O.guids[get(e, "$0x7ba4461c", "$data").S] {
			gl = append(gl, e)
		}
	}
	fl.Set("$0x93206268", jsonx.NewArr(gl...))
	tg := B["tags"].body
	tid := func(e *jsonx.Value) uint32 { return parseHex(dat(e.Get("$0x964561c1"))) }
	var tl []*jsonx.Value
	have := map[uint32]bool{}
	for _, e := range arr(get(tg, "$0x87fcfc4b")) {
		if !O.tokens[tid(e)] {
			tl = append(tl, e)
			have[tid(e)] = true
		}
	}
	for _, t := range st.Tokens {
		x := parseHex(t)
		if !have[x] {
			tl = append(tl, jsonx.NewObj("$0x964561c1", strData("0x"+hx(x)), "$0xc4a17a2d", jsonx.NewInt(0), "$0x75ccd129", jsonx.NewInt(0)))
		}
	}
	sort.SliceStable(tl, func(i, j int) bool { return tid(tl[i])&0x1ff < tid(tl[j])&0x1ff })
	tg.Set("$0x87fcfc4b", jsonx.NewArr(tl...))
	stFlag := NewOMap[uint32, bool]()
	for _, f := range st.Flags {
		stFlag.Set(parseHex(f[0].(string)), f[1].(bool))
	}
	cp := B["cp"].body
	var fls []*jsonx.Value
	for _, e := range arr(get(cp, "$0x7e28a2a9")) {
		k := parseHex(dat(e.Get("$0x6098a50e")))
		if !O.flags[k] {
			fls = append(fls, e)
			continue
		}
		v, ok := stFlag.Get(k)
		if !ok {
			continue
		}
		e.Set("$0xf4e53011", jsonx.NewBool(v))
		stFlag.Delete(k)
		fls = append(fls, e)
	}
	stFlag.Each(func(k uint32, v bool) {
		fls = append(fls, jsonx.NewObj("$0x6098a50e", strData("0x"+hx(k)), "$0xf4e53011", jsonx.NewBool(v)))
	})
	cp.Set("$0x7e28a2a9", jsonx.NewArr(fls...))
	cl := B["comp"].body
	var keep []*jsonx.Value
	for _, e := range arr(get(cl, "$0x7ed0c5af")) {
		if !O.comps[dat(e.Get("$0xea0ddfb4"))] {
			keep = append(keep, e)
		}
	}
	for _, c := range st.Completions {
		keep = append(keep, jsonx.NewObj("$0xea0ddfb4", strData("0x"+c[0].(string)), "$0x56a4ee91", startVal(c[1])))
	}
	sort.SliceStable(keep, func(i, j int) bool {
		return s32(dat(keep[i].Get("$0xea0ddfb4"))) < s32(dat(keep[j].Get("$0xea0ddfb4")))
	})
	cl.Set("$0x7ed0c5af", jsonx.NewArr(keep...))
	ds := B["disc"].body
	stDisc := NewOMap[string, *jsonx.Value]()
	for _, d := range st.Disc {
		stDisc.Set(d[0].(string), startVal(d[1]))
	}
	var dl []*jsonx.Value
	for _, e := range arr(get(ds, "$0xe7c7e525")) {
		c := dat(e.Get("$0xacec22be"))
		if !g.Filt[c] {
			dl = append(dl, e)
			continue
		}
		v, ok := stDisc.Get(c)
		if !ok {
			continue
		}
		e.Set("$0x56df0684", v)
		stDisc.Delete(c)
		dl = append(dl, e)
	}
	stDisc.Each(func(c string, v *jsonx.Value) {
		dl = append(dl, jsonx.NewObj("$0xacec22be", strData("0x"+c), "$0x56df0684", v))
	})
	ds.Set("$0xe7c7e525", jsonx.NewArr(dl...))
	var ol []*jsonx.Value
	for _, c := range st.Order {
		ol = append(ol, strData("0x"+c))
	}
	for _, e := range arr(get(ds, "$0x84a65919")) {
		if !g.Filt[dat(e)] {
			ol = append(ol, e)
		}
	}
	ds.Set("$0x84a65919", jsonx.NewArr(ol...))
	orig, err := Read(texts)
	if err != nil {
		return nil, err
	}
	rows := statRows(B["stats"].body)
	setRow := func(key string, v *jsonx.Value) {
		if x, ok := rows.Get(key); ok {
			x.arr.A[x.i] = v
		}
	}
	setRow("702d5a0c.00000000@"+storyScope, jsonx.NewInt(int64(s32(st.Stat702))))
	atStart := map[string]bool{}
	for _, c := range st.Completions {
		atStart[c[0].(string)] = true
	}
	for _, c := range orig.Completions {
		if g.Filt[c] && !atStart[c] {
			for _, h := range append([]string{c}, g.Alias[c]...) {
				setRow("88b7a27f.00000000@"+h, jsonx.NewInt(0))
			}
		}
	}
	res := map[string]string{}
	for _, b := range BLOCK {
		res[b.H] = jsonx.Stringify(B[b.K].o)
	}
	return res, nil
}

// Rewind is Skip for a target the story is already past: the owned parts go back to a new game's, then the skip runs.
func Rewind(g *Graph, texts map[string]string, target string, o Options) (res *Result, err error) {
	defer recoverErr(&err)
	S0, err := Read(texts)
	if err != nil {
		return nil, err
	}
	u, err := unwind(g, texts)
	if err != nil {
		return nil, err
	}
	t1 := merged(texts, u)
	o2 := o
	o2.DropAhead, o2.Place = false, false
	r, err := Skip(g, t1, target, o2)
	if err != nil {
		return nil, err
	}
	after := merged(t1, r.Texts)
	out := map[string]string{}
	for _, b := range BLOCK {
		if after[b.H] != texts[b.H] {
			out[b.H] = after[b.H]
		}
	}
	S1, err := Read(after)
	if err != nil {
		return nil, err
	}
	R := r.Report
	R.CompletionsAdded, R.CompletionsRemoved = []string{}, []string{}
	for _, c := range S1.Completions {
		if !S0.hasCompletion(c) {
			R.CompletionsAdded = append(R.CompletionsAdded, c)
		}
	}
	for _, c := range S0.Completions {
		if !S1.hasCompletion(c) {
			R.CompletionsRemoved = append(R.CompletionsRemoved, c)
		}
	}
	R.Active = [2]int{S0.Active.Len(), S1.Active.Len()}
	R.Finished = [2]int{S0.Finished.Len(), S1.Finished.Len()}
	R.Rewind, R.AheadRecords, R.Place, R.Awards, R.Cash = true, []string{}, nil, []Award{}, 0
	R.NotWritten = append([]string{"what the missions after the target wrote by their own scripts stays: money, items, vehicles, phone texts, unlocks, script-only tokens and flags"}, R.NotWritten...)
	return &Result{Texts: out, Report: R}, nil
}
