package storyskip

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

// Options of Skip and Complete (the upstream opts).
type Options struct {
	PassTarget bool   // deliver the target mission's result too
	Ending     string // "A" or "B": Protective Custody code 0 / 1
	NoEpilogue bool   // for "end": do not pass the last "The End of the Road"
	DropAhead  bool   // remove completion records still ahead of the story
	Place      bool   // for "chapter 2": also make Lucia the active character at the chapter's start spot
}

func (g *Graph) missionOf(target string) *Mission {
	s := strings.TrimSpace(target)
	if regexp.MustCompile(`^(?i)(0x)?[0-9a-f]{8}$`).MatchString(s) {
		return g.ByNode[hexU(s)]
	}
	l := strings.ToLower(s)
	for _, m := range g.Missions {
		if m.ID != "" && strings.ToLower(m.ID) == l {
			return m
		}
	}
	for _, m := range g.Missions {
		if strings.ToLower(m.Title) == l {
			return m
		}
	}
	return nil
}

func stepDone(g *Graph, S *State, s *Step, ahead *OSet[string]) bool {
	for _, x := range s.IDs {
		if c, ok := g.Content[x]; ok && c[0] != "" && S.hasCompletion(c[0]) && (ahead == nil || !ahead.Has(c[0])) {
			return true
		}
	}
	for _, x := range s.IDs {
		if !S.Finished.Has(x) {
			return false
		}
	}
	return true
}

// aheadOf: completion records ahead of the story (written by hand, not by play).
func aheadOf(g *Graph, S *State) *OSet[string] {
	cand := NewOMap[string, []uint32]()
	for _, m := range g.Missions {
		if S.CType[m.Name] == 1 {
			xs, _ := cand.Get(m.Name)
			cand.Set(m.Name, append(xs, m.ID32))
		}
	}
	if cand.Len() == 0 {
		return NewOSet[string]()
	}
	cset := NewOSet(cand.Keys()...)
	var chain []*Step
	for _, s := range g.Chain {
		if !stepDone(g, S, s, cset) {
			chain = append(chain, s)
		}
	}
	r, _ := play(g, S, playOpts{targets: []uint32{g.End}, chain: chain})
	act := map[uint32]bool{}
	S.Active.Each(func(x uint32, _ *[2]int) { act[x] = true })
	for _, e := range r.Log {
		if e.What == "activated" {
			act[e.Node] = true
		}
	}
	A := NewOSet[string]()
	cand.Each(func(c string, xs []uint32) {
		for _, x := range xs {
			if act[x] {
				A.Add(c)
				return
			}
		}
	})
	by := map[string]bool{}
	for _, c := range S.Completions {
		if A.Has(c) {
			continue
		}
		for _, h := range g.Backfill[c] {
			by[h] = true
		}
		if g.OceanBeach[c] {
			for _, h := range oceanAdds {
				by[h] = true
			}
		}
	}
	out := NewOSet[string]()
	for _, c := range A.Values() {
		if !by[c] {
			out.Add(c)
		}
	}
	return out
}

func (g *Graph) aheadIn(texts map[string]string, S *State) *OSet[string] {
	key := []string{texts[blockHash("flow")], texts[blockHash("comp")], texts[blockHash("tags")], texts[blockHash("cp")]}
	same := g.aheadKey != nil
	if same {
		for i := range key {
			if key[i] != g.aheadKey[i] {
				same = false
			}
		}
	}
	if !same {
		g.aheadVal, g.aheadKey = aheadOf(g, S), key
	}
	return g.aheadVal
}

// AheadOf is the set of completion records ahead of the story in these blocks.
func AheadOf(g *Graph, texts map[string]string) (out []string, err error) {
	defer recoverErr(&err)
	S, err := Read(texts)
	if err != nil {
		return nil, err
	}
	return g.aheadIn(texts, S).Values(), nil
}

func prefers(g *Graph, o Options) map[uint32]uint32 {
	switch o.Ending {
	case "B":
		return map[uint32]uint32{g.FinalMission: PORT["option2"]}
	case "A", "":
		return map[uint32]uint32{g.FinalMission: PORT["option1"]}
	}
	return map[uint32]uint32{}
}

type resolved struct {
	what     string
	targets  []uint32
	chain    []*Step
	epilogue bool
	mission  *Mission
	chapter  int
}

var reChapter = regexp.MustCompile(`^chapter[ :]?([1-5])$`)

func resolve(g *Graph, S *State, target string, o Options, ahead *OSet[string]) (*resolved, error) {
	t := strings.ToLower(strings.TrimSpace(target))
	var todo []*Step
	for _, s := range g.Chain {
		if !stepDone(g, S, s, ahead) {
			todo = append(todo, s)
		}
	}
	if t == "end" {
		return &resolved{what: "end of the story", targets: []uint32{g.End}, chain: todo, epilogue: !o.NoEpilogue}, nil
	}
	if m := reChapter.FindStringSubmatch(t); m != nil {
		n, _ := strconv.Atoi(m[1])
		c := g.Chapters[n-1]
		first := g.Chain[c.FirstStep]
		var ch []*Step
		for _, s := range todo {
			if s.I < c.FirstStep {
				ch = append(ch, s)
			}
		}
		ft := first.Title
		if first.NoTitle {
			ft = "null"
		}
		return &resolved{what: fmt.Sprintf("start of %s: %s on offer", c.Title, ft), targets: first.IDs, chain: ch, mission: g.ByNode[first.IDs[0]], chapter: c.N}, nil
	}
	ms := g.missionOf(target)
	if ms == nil {
		return nil, fmt.Errorf("unknown target '%s': give a content node, a mission id, 'chapter N' or 'end'", target)
	}
	var step *Step
	if ms.Step != nil {
		step = g.Chain[*ms.Step]
	}
	req := map[string]bool{}
	for _, k := range ms.Req {
		req[k] = true
	}
	res := &resolved{what: fmt.Sprintf("%s (%s) on offer", ms.Title, ms.Node), mission: ms}
	if step != nil {
		res.targets = step.IDs
	} else {
		res.targets = []uint32{ms.ID32}
	}
	for _, s := range todo {
		if (step == nil || s.I < step.I) && req[s.Key] {
			res.chain = append(res.chain, s)
		}
	}
	return res, nil
}

const (
	pedBlock   = "e528fe31"
	spawnBlock = "ec2a7ce9"
)

// Placed is the two blocks a chapter 2 start can rewrite (PlayerPed, ScriptInitialSpawn).
var Placed = []string{pedBlock, spawnBlock}

var players = map[uint32]string{0x072b3ff4: "Jason", 0xd058819f: "Lucia"}

type spot struct {
	model   uint32
	pos     []string
	heading string
}

var startPlace = map[int]spot{2: {0xd058819f, []string{"-2349.977295", "-5532.449219", "6.911500"}, "130.000000"}}

func place(texts map[string]string, sp spot) (map[string]string, *PlaceWas, error) {
	pt, ok1 := texts[pedBlock]
	st, ok2 := texts[spawnBlock]
	if !ok1 || !ok2 {
		return nil, nil, errors.New("the save has no PlayerPed or ScriptInitialSpawn block")
	}
	ped, err1 := jsonx.Parse(pt)
	spawn, err2 := jsonx.Parse(st)
	if err1 != nil || err2 != nil || jsonx.Stringify(ped) != pt || jsonx.Stringify(spawn) != st {
		return nil, nil, errors.New("PlayerPed or ScriptInitialSpawn does not round-trip")
	}
	p, q := unwrap(ped), unwrap(spawn).Get("$0xdee94c27")
	at, pos := q.Get("$0x2118c848"), p.Get("$0x0c928991")
	if !pos.Truthy() || !at.Truthy() || p.Get("$0x4e97df33") == nil || q.Get("$0x72f469e2") == nil {
		return nil, nil, errors.New("the save has no player position or model in PlayerPed / ScriptInitialSpawn")
	}
	m := jsonx.ToUint32(num(p.Get("$0x4e97df33")))
	who := players[m]
	if who == "" {
		who = hx(m)
	}
	str := func(v *jsonx.Value) string {
		if v == nil {
			return "undefined"
		}
		if v.K == jsonx.Raw || v.K == jsonx.Num {
			return jsonx.NumberString(v.Float())
		}
		return jsonx.Stringify(v)
	}
	was := &PlaceWas{Who: who, Heading: str(p.Get("$0x0834e1d0"))}
	for _, k := range []string{"$x", "$y", "$z"} {
		was.Pos = append(was.Pos, str(pos.Get(k)))
	}
	p.Set("$0x4e97df33", jsonx.NewRaw(strconv.FormatUint(uint64(sp.model), 10)))
	q.Set("$0x72f469e2", jsonx.NewRaw(strconv.FormatInt(int64(int32(sp.model)), 10)))
	for i, k := range []string{"$x", "$y", "$z"} {
		pos.Set(k, jsonx.NewRaw(sp.pos[i]))
		at.Set(k, jsonx.NewRaw(sp.pos[i]))
	}
	p.Set("$0x0834e1d0", jsonx.NewRaw(sp.heading))
	res := map[string]string{}
	for _, x := range []struct {
		h string
		o *jsonx.Value
	}{{pedBlock, ped}, {spawnBlock, spawn}} {
		if t := jsonx.Stringify(x.o); t != texts[x.h] {
			res[x.h] = t
		}
	}
	return res, was, nil
}

// Skip moves the story to a target: a content node ("A03CE927"), a mission id, "chapter N" or "end".
func Skip(g *Graph, texts map[string]string, target string, o Options) (res *Result, err error) {
	defer recoverErr(&err)
	B, err := open(texts)
	if err != nil {
		return nil, err
	}
	S0, err := stateOf(B)
	if err != nil {
		return nil, err
	}
	A0 := g.aheadIn(texts, S0)
	T, err := resolve(g, S0, target, o, A0)
	if err != nil {
		return nil, err
	}
	prefer := prefers(g, o)
	if T.mission != nil {
		c := T.mission.Name
		if g.Filt[c] && S0.hasCompletion(c) && !A0.Has(c) {
			return nil, fmt.Errorf("%s is already done in this save", T.mission.Title)
		}
		all := true
		for _, x := range T.targets {
			if !S0.Finished.Has(x) {
				all = false
			}
		}
		if all {
			return nil, fmt.Errorf("%s can no longer happen in this save: its content ended without a result", T.mission.Title)
		}
	}
	for _, x := range T.targets {
		if x == g.End && S0.Tokens.Has(parseHex(g.Chapters[4].CompleteToken)) {
			return nil, errors.New("the story is already complete in this save")
		}
	}
	r, out := play(g, S0, playOpts{targets: T.targets, chain: T.chain, prefer: prefer, epilogue: T.epilogue})
	if !out.Done {
		s := out.Stall
		if s == "" {
			s = "no progress within the step limit"
		}
		return nil, fmt.Errorf("cannot reach %s: %s", T.what, s)
	}
	if o.PassTarget && T.mission != nil {
		if err := passHit(g, r, out, prefer, -1); err != nil {
			return nil, err
		}
	}
	res, err = write(g, texts, B, S0, r, out, T.what, writeOpts{ahead: A0, drop: o.DropAhead})
	if err != nil {
		return nil, err
	}
	if sp, ok := startPlace[T.chapter]; ok && !o.PassTarget {
		P := &Place{Who: players[sp.model], Pos: sp.pos, Heading: sp.heading}
		res.Report.Place = P
		pl, was, perr := place(merged(texts, res.Texts), sp)
		if perr != nil {
			P.Error = perr.Error()
		} else {
			P.Was = was
			if o.Place {
				for k, v := range pl {
					res.Texts[k] = v
				}
				P.Applied = true
				ch := len(pl) > 0
				P.Changed = &ch
			}
		}
	}
	return res, nil
}

func passHit(g *Graph, r *Runner, out *playOut, prefer map[uint32]uint32, code int) error {
	x, seen := out.Hit, len(r.Log)
	if !r.Active.Has(x) || !contentTypes[g.ty(x)] {
		return fmt.Errorf("%s is not a mission on offer: nothing to pass", HX(x))
	}
	var p uint32
	if code < 0 {
		p, _ = choosePort(g, x, prefer)
	} else {
		p = resultPort(g, x, code)
	}
	c, err := resultCode(g, x, p)
	if err != nil {
		return err
	}
	ch := out.Chapter
	out.Passes = append(out.Passes, Pass{Step: out.Steps + 1, Node: HX(x), Code: c, Port: portName[p], Title: g.title(x), Chapter: &ch, Why: sp("target")})
	if err := deliver(g, r, x, c); err != nil {
		return err
	}
	r.tick()
	for _, e := range r.Log[seen:] {
		if e.What == "activated" && g.ty(e.Node) == tGUIDNODE {
			out.Ran = append(out.Ran, e.Node)
		}
	}
	return nil
}

// Complete delivers one on-offer mission's result (code 0 unless given), then lets the flow settle.
func Complete(g *Graph, texts map[string]string, node string, code int, o Options) (res *Result, err error) {
	defer recoverErr(&err)
	B, err := open(texts)
	if err != nil {
		return nil, err
	}
	S0, err := stateOf(B)
	if err != nil {
		return nil, err
	}
	A0 := g.aheadIn(texts, S0)
	x := parseHex(node)
	if !S0.Active.Has(x) || !g.N.Has(x) || !contentTypes[g.ty(x)] {
		return nil, fmt.Errorf("%s is not a mission on offer in this save", HX(x))
	}
	r := NewRunner(g, S0.Active, S0.Finished, S0.Tokens, S0.Flags)
	out := &playOut{}
	out.Passes = append(out.Passes, Pass{Step: 1, Node: HX(x), Code: code, Port: portName[resultPort(g, x, code)], Title: g.title(x), Why: sp("complete")})
	if err := deliver(g, r, x, code); err != nil {
		return nil, err
	}
	r.tick()
	for _, e := range r.Log {
		if e.What == "activated" && g.ty(e.Node) == tGUIDNODE {
			out.Ran = append(out.Ran, e.Node)
		}
	}
	return write(g, texts, B, S0, r, out, "complete "+g.title(x), writeOpts{ahead: A0, drop: o.DropAhead})
}

// MissionState is one mission with its state in a save.
type MissionState struct {
	Node        string   `json:"node"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Kind        string   `json:"kind"`
	Chapter     int      `json:"chapter"`
	Order       int      `json:"order"`
	InChain     bool     `json:"inChain"`
	Record      bool     `json:"record"`
	State       string   `json:"state"`
	AheadRecord bool     `json:"aheadRecord"`
	Waits       []string `json:"waits"`
	SelfStart   bool     `json:"-"`
}

// Missions lists every mission in flow order with its state: done, on offer, cut off or not yet.
func Missions(g *Graph, texts map[string]string) (list []MissionState, err error) {
	defer recoverErr(&err)
	S, err := Read(texts)
	if err != nil {
		return nil, err
	}
	A := g.aheadIn(texts, S)
	comp := map[string]bool{}
	for _, c := range S.Completions {
		if !A.Has(c) {
			comp[c] = true
		}
	}
	writers := map[uint32]map[uint32]bool{}
	for x, m := range g.Tok {
		m.Each(func(_ uint32, ts []uint32) {
			for _, u := range ts {
				if writers[u] == nil {
					writers[u] = map[uint32]bool{}
				}
				writers[u][x] = true
			}
		})
	}
	needed := map[string]bool{}
	for _, m := range g.Missions {
		if S.Active.Has(m.ID32) || (g.Filt[m.Name] && comp[m.Name]) {
			for _, k := range m.Req {
				needed[k] = true
			}
		}
	}
	own := func(x uint32) map[uint32]bool {
		s := g.ByNode[x].Step
		out := map[uint32]bool{}
		if s == nil {
			out[x] = true
		} else {
			for _, y := range g.Chain[*s].IDs {
				out[y] = true
			}
		}
		return out
	}
	below := func(s uint32, mine map[uint32]bool) []uint32 {
		var out []uint32
		g.node(s).Ports.Each(func(_ uint32, l [2][]uint32) {
			for _, t := range l[0] {
				tn := g.node(t)
				if tn == nil {
					continue
				}
				all := true
				for _, e := range tn.Inc {
					if !mine[e[0]] {
						all = false
					}
				}
				if all {
					out = append(out, t)
				}
			}
		})
		return out
	}
	played := func(x uint32) bool {
		step, mine := g.ByNode[x].Step, own(x)
		if step != nil && needed[g.Chain[*step].Key] {
			return true
		}
		outOf := func(w uint32) bool {
			m := g.ByNode[w]
			return m != nil && g.Filt[m.Name] && !comp[m.Name]
		}
		if tm := g.Tok[x]; tm != nil {
			hit := false
			tm.Each(func(_ uint32, ts []uint32) {
				for _, u := range ts {
					if hit || !S.Tokens.Has(u) {
						continue
					}
					all := true
					for w := range writers[u] {
						if !mine[w] && !outOf(w) {
							all = false
						}
					}
					if all {
						hit = true
					}
				}
			})
			if hit {
				return true
			}
		}
		seen := func(t uint32) bool { return S.Active.Has(t) || S.Finished.Has(t) }
		if S.Finished.Has(x) {
			seen = func(t uint32) bool { return S.Active.Has(t) }
		}
		q := below(x, mine)
		for d := 0; d < 3 && len(q) > 0; d++ {
			for _, t := range q {
				if seen(t) {
					return true
				}
			}
			var nq []uint32
			for _, t := range q {
				if !contentTypes[g.ty(t)] {
					nq = append(nq, below(t, map[uint32]bool{t: true})...)
				}
			}
			q = nq
		}
		return false
	}
	for _, m := range g.Missions {
		rec := g.Filt[m.Name]
		var state string
		switch {
		case rec && comp[m.Name]:
			state = "done"
		case S.Active.Has(m.ID32):
			state = "on offer"
		case !rec && played(m.ID32):
			state = "done"
		case S.Finished.Has(m.ID32):
			state = "cut off"
		default:
			state = "not yet"
		}
		waits := []string{}
		for _, k := range m.Req {
			for _, c := range g.Chain {
				if c.Key == k {
					if !stepDone(g, S, c, A) {
						waits = append(waits, k)
					}
					break
				}
			}
		}
		list = append(list, MissionState{Node: m.Node, ID: m.ID, Title: m.Title, Kind: m.Kind, Chapter: m.Chapter, Order: m.Order, InChain: m.Step != nil, Record: rec, State: state, AheadRecord: A.Has(m.Name), Waits: waits, SelfStart: m.SelfStart})
	}
	return list, nil
}
