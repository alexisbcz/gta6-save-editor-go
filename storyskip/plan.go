package storyskip

import (
	"fmt"
	"math"
	"sort"
	"strconv"
)

// act is what a plan does to a node: fire port P by action ("pass", "push", "hold", "branch").
type act struct {
	P   uint32
	Act string
}

type plan = *OMap[uint32, act]

var empty = NewOMap[uint32, act]()

type need struct {
	c int
	A plan
}

// Search is the planner (goalsim.Search): the cost and the actions to make a node fire a port (or become active).
type Search struct {
	G      *Graph
	r      *Runner
	prefer map[uint32]uint32
	memo   map[[2]int64]need
	stack  map[[2]int64]bool
}

func newSearch(g *Graph, r *Runner, prefer map[uint32]uint32) *Search {
	if prefer == nil {
		prefer = map[uint32]uint32{}
	}
	return &Search{G: g, r: r, prefer: prefer, memo: map[[2]int64]need{}, stack: map[[2]int64]bool{}}
}

const noPort = int64(-1)

func (s *Search) kind(x uint32) string {
	t, m := s.G.ty(x), s.G.mode(x)
	switch {
	case contentTypes[t]:
		return "content"
	case t == tAND:
		return "and"
	case t == tNJOIN:
		return "merge"
	case t == tTOKEN || t == tFLAG:
		return "cond"
	case len(s.G.node(x).Comps) > 0 || worldModes[m]:
		return "world"
	case m == "hold":
		return "hold"
	case m == "branch":
		return "branch"
	}
	return "auto"
}

func (s *Search) fireCost(x uint32, p int64) (int, string) {
	k, n := s.kind(x), s.G.node(x)
	if p != noPort && !n.Ports.Has(uint32(p)) {
		return INF, ""
	}
	switch k {
	case "content":
		if q, ok := s.prefer[x]; ok && p != int64(q) {
			return INF, ""
		}
		return cPASS, "pass"
	case "world":
		return cPUSH, "push"
	case "hold":
		return cHOLD, "hold"
	case "cond":
		if p == noPort {
			return 0, ""
		}
		var on bool
		if n.Type == tTOKEN {
			v := s.G.P["6e4a88bf"][x]
			if math.IsNaN(v) || v == 0 {
				v = 0
			}
			on = hasTok(s.r.Tokens, v)
		} else {
			v := s.G.P["e9806307"][x]
			f, _ := s.r.Flags.Get(uint32(v))
			on = f
		}
		if (p == int64(PORT["option2"])) == on {
			return 0, ""
		}
		return INF, ""
	case "branch":
		if p == noPort || p == int64(PORT["option1"]) {
			return 0, ""
		}
		return cHOLD, "branch"
	case "and", "merge":
		return 0, ""
	}
	var ports []uint32
	if b := s.G.Beh[n.Type]; b != nil {
		for _, w := range b.Ports {
			ports = append(ports, joaat(w))
		}
	}
	nat := noPort
	if len(ports) > 0 {
		nat = int64(ports[0])
	} else if ks := n.Ports.Keys(); len(ks) > 0 {
		nat = int64(ks[0])
	}
	if p == noPort || p == nat || len(ports) == 0 {
		return 0, ""
	}
	return INF, ""
}

func (s *Search) need(x uint32, p int64) need {
	key := [2]int64{int64(x), p}
	if r, ok := s.memo[key]; ok {
		return r
	}
	if s.stack[key] {
		return need{INF, empty}
	}
	s.stack[key] = true
	res := s.needOf(x, p)
	delete(s.stack, key)
	s.memo[key] = res
	return res
}

func (s *Search) needOf(x uint32, p int64) need {
	r, G := s.r, s.G
	if r.Finished.Has(x) {
		return need{INF, empty}
	}
	k := s.kind(x)
	if a, ok := r.Active.Get(x); ok {
		if p == noPort {
			return need{0, empty}
		}
		if k == "and" || k == "merge" {
			want := G.node(x).Max
			if k == "merge" {
				want = G.Need[x]
			}
			return s.inputs(x, max(0, want-a[0]))
		}
		c, ac := s.fireCost(x, p)
		if c >= INF {
			return need{INF, empty}
		}
		if ac != "" {
			m := NewOMap[uint32, act]()
			m.Set(x, act{uint32(p), ac})
			return need{c, m}
		}
		return need{c, empty}
	}
	n := 1
	if k == "and" {
		n = G.node(x).Max
	} else if k == "merge" {
		n = G.Need[x]
	}
	in := s.inputs(x, n)
	if in.c >= INF {
		return need{INF, empty}
	}
	if p == noPort {
		return in
	}
	c, _ := s.fireCost(x, p)
	return need{min(INF, in.c+c), in.A}
}

func (s *Search) inputs(x uint32, n int) need {
	if n <= 0 {
		return need{0, empty}
	}
	type opt struct {
		c int
		s uint32
		A plan
	}
	var opts []opt
	for _, e := range s.G.node(x).Inc {
		r := s.need(e[0], int64(e[1]))
		if r.c < INF {
			opts = append(opts, opt{r.c, e[0], r.A})
		}
	}
	if len(opts) < n {
		return need{INF, empty}
	}
	sort.SliceStable(opts, func(i, j int) bool {
		if opts[i].c != opts[j].c {
			return opts[i].c < opts[j].c
		}
		return opts[i].s < opts[j].s
	})
	tot, A := 0, NewOMap[uint32, act]()
	for _, o := range opts[:n] {
		tot += o.c
		o.A.Each(func(k uint32, v act) { A.Set(k, v) })
	}
	return need{tot, A}
}

func choosePort(g *Graph, x uint32, prefer map[uint32]uint32) (uint32, bool) {
	if p, ok := prefer[x]; ok {
		return p, true
	}
	ks := g.node(x).Ports.Keys()
	if len(ks) == 0 {
		return 0, false
	}
	b := func(c bool) int {
		if c {
			return 1
		}
		return 0
	}
	sort.SliceStable(ks, func(i, j int) bool {
		a, c := ks[i], ks[j]
		if d := b(a != PORT["completed"]) - b(c != PORT["completed"]); d != 0 {
			return d < 0
		}
		if d := b(a != PORT["option1"]) - b(c != PORT["option1"]); d != 0 {
			return d < 0
		}
		return a < c
	})
	return ks[0], true
}

func resultCode(g *Graph, x, p uint32) (int, error) {
	if g.ty(x) == "35d4c724" {
		return 0, nil
	}
	for i := 0; i < 5; i++ {
		if PORT["option"+strconv.Itoa(i+1)] == p {
			return i, nil
		}
	}
	return 0, fmt.Errorf("port %s of %s is no result port", hx(p), HX(x))
}

func resultPort(g *Graph, x uint32, code int) uint32 {
	if g.ty(x) == "35d4c724" && code == 0 {
		return PORT["completed"]
	}
	return PORT["option"+strconv.Itoa(code+1)]
}

func deliver(g *Graph, r *Runner, x uint32, code int) error {
	if !r.Active.Has(x) {
		return fmt.Errorf("%s is not active: the runner would ignore its result", HX(x))
	}
	port := resultPort(g, x, code)
	if m := g.Tok[x]; m != nil {
		ts, _ := m.Get(port)
		for _, t := range ts {
			r.Tokens.Add(t)
		}
	}
	r.post(x, port, 0, 0)
	return nil
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func mustCode(g *Graph, x, p uint32) int {
	c, err := resultCode(g, x, p)
	must(err)
	return c
}

// raceFirst (R16): world pushes that win a list-B race against the result about to be delivered.
func raceFirst(g *Graph, r *Runner, sr *Search, x, p uint32, done map[string]bool) []struct {
	k uint32
	v act
} {
	c := NewRunner(g, r.Active, r.Finished, r.Tokens, r.Flags)
	must(deliver(g, c, x, mustCode(g, x, p)))
	c.tick()
	fired := map[uint32]bool{}
	for _, e := range c.Log {
		if e.What == "pass" || e.What == "fire" {
			fired[e.Node] = true
		}
	}
	acts := NewOMap[uint32, act]()
	for _, e := range c.Log {
		b := e.Node
		if e.What != "finished" || e.Why != "B target" || r.Finished.Has(b) || sr.kind(b) != "world" {
			continue
		}
		g.node(b).Ports.Each(func(q uint32, l [2][]uint32) {
			hit := false
			for _, y := range l[1] {
				if fired[y] && sr.kind(y) == "auto" {
					hit = true
					break
				}
			}
			if !hit {
				return
			}
			nd := sr.need(b, int64(q))
			if nd.c >= cPASS {
				return
			}
			bad := false
			nd.A.Each(func(k uint32, v act) {
				if v.Act != "push" || g.Stateful[g.ty(k)] != "" || done[strconv.FormatUint(uint64(k), 10)+":"+strconv.FormatUint(uint64(v.P), 10)] {
					bad = true
				}
			})
			if bad {
				return
			}
			nd.A.Each(func(k uint32, v act) { acts.Set(k, v) })
		})
	}
	var out []struct {
		k uint32
		v act
	}
	acts.Each(func(k uint32, v act) {
		done[strconv.FormatUint(uint64(k), 10)+":"+strconv.FormatUint(uint64(v.P), 10)] = true
		out = append(out, struct {
			k uint32
			v act
		}{k, v})
	})
	return out
}

// Pass is one mission result the skip delivers.
type Pass struct {
	Step    int     `json:"step"`
	Node    string  `json:"node"`
	Code    int     `json:"code"`
	Port    string  `json:"port"`
	Title   string  `json:"title"`
	Chapter *int    `json:"chapter,omitempty"`
	Why     *string `json:"why"`
}

// Push is one world push or hold the skip makes.
type Push struct {
	Step    int      `json:"step"`
	Node    string   `json:"node"`
	Port    string   `json:"port"`
	Type    string   `json:"type"`
	Comps   []string `json:"comps"`
	Chapter int      `json:"chapter"`
	Why     *string  `json:"why"`
}

type playOut struct {
	Passes  []Pass
	Pushes  []Push
	Holds   []Push
	Ran     []uint32
	Markers [][3]any
	Stall   string
	Done    bool
	Steps   int
	Hit     uint32
	HasHit  bool
	Chapter int
}

type playOpts struct {
	targets  []uint32
	chain    []*Step
	prefer   map[uint32]uint32
	maxSteps int
	epilogue bool
}

// play is the goal-directed play (goalsim.run) from S toward the targets (done when one is activated) along the chain.
func play(g *Graph, S *State, o playOpts) (*Runner, *playOut) {
	if o.maxSteps == 0 {
		o.maxSteps = 3000
	}
	r := NewRunner(g, S.Active, S.Finished, S.Tokens, S.Flags)
	r.tick()
	order := map[uint32]int{}
	for i, s := range o.chain {
		for _, x := range s.IDs {
			order[x] = i
		}
	}
	tset := NewOSet(o.targets...)
	raced := map[string]bool{}
	out := &playOut{}
	holderCh := map[uint32]int{}
	for _, c := range g.Chapters {
		holderCh[hexU(c.Holder)] = c.N
	}
	chapter := 0
	r.Active.Each(func(x uint32, _ *[2]int) { chapter = max(chapter, holderCh[x]) })
	seen, n := len(r.Log), 0
	scan := func() {
		for _, e := range r.Log[seen:] {
			if e.What == "activated" {
				if c, ok := holderCh[e.Node]; ok {
					chapter = max(chapter, c)
					out.Markers = append(out.Markers, [3]any{n, HX(e.Node), "chapter " + strconv.Itoa(c)})
				}
				if g.ty(e.Node) == tGUIDNODE {
					out.Ran = append(out.Ran, e.Node)
				}
			}
			if tset.Has(e.Node) && (e.What == "activated" || e.What == "pass") && !out.HasHit {
				out.Hit, out.HasHit = e.Node, true
			}
		}
		seen = len(r.Log)
	}
	pass := func(x, p uint32, why *string) {
		code := mustCode(g, x, p)
		ch := chapter
		out.Passes = append(out.Passes, Pass{Step: n, Node: HX(x), Code: code, Port: portName[p], Title: g.title(x), Chapter: &ch, Why: why})
		must(deliver(g, r, x, code))
	}
	for n = 1; n <= o.maxSteps; n++ {
		scan()
		if !out.HasHit {
			for _, t := range tset.Values() {
				if r.Active.Has(t) {
					out.Hit, out.HasHit = t, true
					break
				}
			}
		}
		if out.HasHit {
			out.Done = true
			break
		}
		sr := newSearch(g, r, o.prefer)
		passed := map[string]bool{}
		for _, q := range out.Passes {
			passed[q.Node] = true
		}
		var goalTitle *string
		var best *struct {
			n need
			x uint32
		}
		found := false
		for _, s := range o.chain {
			skip, all := false, true
			for _, x := range s.IDs {
				if passed[HX(x)] {
					skip = true
				}
				if !r.Finished.Has(x) {
					all = false
				}
			}
			if skip || all {
				continue
			}
			best = nil
			for _, x := range s.IDs {
				nd := sr.need(x, noPort)
				if best == nil || nd.c < best.n.c {
					best = &struct {
						n need
						x uint32
					}{nd, x}
				}
			}
			if best.n.c < INF {
				found = true
				if !s.NoTitle {
					goalTitle = sp(s.Title)
				}
				break
			}
		}
		if !found {
			best = nil
			for _, t := range tset.Values() {
				nd := sr.need(t, noPort)
				if best == nil || nd.c < best.n.c {
					best = &struct {
						n need
						x uint32
					}{nd, t}
				}
			}
			goalTitle = sp("target")
		}
		cost, A, gx := best.n.c, best.n.A, best.x
		if r.Active.Has(gx) && contentTypes[g.ty(gx)] {
			A = NewOMap[uint32, act]()
			p, _ := choosePort(g, gx, o.prefer)
			A.Set(gx, act{p, "pass"})
		}
		if cost >= INF || A.Len() == 0 {
			gt := "null"
			if goalTitle != nil {
				gt = *goalTitle
			}
			out.Stall = fmt.Sprintf("the next step %s (%s) cannot be reached from this state", gt, HX(gx))
			break
		}
		type kv struct {
			k uint32
			v act
		}
		var acts, ps []kv
		A.Each(func(k uint32, v act) {
			if v.Act != "pass" {
				acts = append(acts, kv{k, v})
			} else {
				ps = append(ps, kv{k, v})
			}
		})
		ord := func(x uint32) int {
			if i, ok := order[x]; ok {
				return i
			}
			return 1000000
		}
		sort.SliceStable(ps, func(i, j int) bool {
			if d := ord(ps[i].k) - ord(ps[j].k); d != 0 {
				return d < 0
			}
			return ps[i].k < ps[j].k
		})
		if len(ps) > 0 {
			acts = append(acts, ps[0])
			race := raceFirst(g, r, sr, ps[0].k, ps[0].v.P, raced)
			if len(race) > 0 {
				acts = acts[:0]
				for _, x := range race {
					acts = append(acts, kv{x.k, x.v})
				}
				goalTitle = sp("race before " + g.title(ps[0].k))
			}
		}
		for _, a := range acts {
			if a.v.Act == "pass" {
				pass(a.k, a.v.P, goalTitle)
				continue
			}
			nd := g.node(a.k)
			pn := portName[a.v.P]
			if pn == "" {
				pn = hx(a.v.P)
			}
			ph := Push{Step: n, Node: HX(a.k), Port: pn, Type: nd.Type, Comps: append([]string{}, nd.Comps...), Chapter: chapter, Why: goalTitle}
			if a.v.Act == "push" {
				out.Pushes = append(out.Pushes, ph)
			} else {
				out.Holds = append(out.Holds, ph)
			}
			r.post(a.k, a.v.P, 0, 0)
		}
		r.tick()
	}
	scan()
	out.Steps = n
	if out.Done && o.epilogue && r.Active.Has(g.Epilogue) {
		n++
		p, _ := choosePort(g, g.Epilogue, o.prefer)
		pass(g.Epilogue, p, sp("epilogue"))
		r.tick()
		scan()
	}
	out.Chapter = chapter
	return r, out
}

func sp(s string) *string { return &s }
