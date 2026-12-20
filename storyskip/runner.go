package storyskip

import (
	"math"
	"strings"
)

// joaat of a lowercased name (the flow's port words).
func joaat(s string) uint32 {
	var h uint32
	for _, c := range []byte(strings.ToLower(s)) {
		h += uint32(c)
		h += h << 10
		h ^= h >> 6
	}
	h += h << 3
	h ^= h >> 11
	return h + h<<15
}

var portWords = []string{"read", "option4", "received", "unlocked", "continue", "option3", "completed", "activated", "fail", "option1", "option2", "pass", "option5"}

// PORT is the port hash of each word.
var PORT = map[string]uint32{}
var portBit = map[uint32]uint32{}
var portName = map[uint32]string{}

func init() {
	for i, w := range portWords {
		PORT[w] = joaat(w)
		portBit[PORT[w]] = 1 << i
		portName[PORT[w]] = w
	}
}

const (
	tRELAY    = "a46faa0e"
	tNJOIN    = "d65a6753"
	tAND      = "1868b8dd"
	tHOLDER   = "dd87b432"
	tGUIDNODE = "587765de"
	tTOKEN    = "cda832e2"
	tFLAG     = "8bc1ed56"
	INF       = 1000000000
	cPASS     = 100
	cPUSH     = 1
	cHOLD     = 1000
)

var passTypes = map[string]bool{"8c92cd03": true, "7706f79a": true, "c0d84a70": true, "aa9ac97d": true, "887a8613": true, "62b83456": true, "0a09362e": true, "530aa6e3": true, "33112d05": true, "a1726db3": true}
var contentTypes = map[string]bool{"35d4c724": true, "5ccd7730": true, "16a2ba4b": true, "3a48571f": true, "b5dacfe6": true}
var compToken = map[string]bool{"04d39f78": true, "f3c54a39": false}
var worldModes = map[string]bool{"wait": true, "soon": true, "async": true}
var missionKinds = map[string]bool{"storymission": true, "contactmission": true, "charactermission": true, "flowtask": true}
var offerKinds = map[string]bool{"storymission": true, "contactmission": true, "charactermission": true}

func notFollowed(p uint32) bool { return p == PORT["option4"] || p == PORT["option5"] }

// LogEntry is one line of the runner's log: what, node, and an extra value (a port, a count or a reason).
type LogEntry struct {
	What string
	Node uint32
	N    uint32
	Why  string
}

type event struct {
	node       uint32
	kind, port uint32
	flag       uint32
}

type link struct {
	node, port uint32
	from       int
}

// Runner is the game's flow runner as the upstream engine models it (runner_sim.Runner + the holder-token rule).
type Runner struct {
	G        *Graph
	Active   *OMap[uint32, *[2]int] // node -> [activation count, fired mask]
	Finished *OSet[uint32]
	Tokens   *OSet[uint32]
	Flags    *OMap[uint32, bool]
	linkq    []link
	evq      []event
	pending  *OMap[uint32, int]
	Log      []LogEntry
}

func NewRunner(g *Graph, active *OMap[uint32, *[2]int], finished, tokens *OSet[uint32], flags *OMap[uint32, bool]) *Runner {
	a := NewOMap[uint32, *[2]int]()
	active.Each(func(k uint32, v *[2]int) { c := *v; a.Set(k, &c) })
	return &Runner{G: g, Active: a, Finished: finished.Clone(), Tokens: tokens.Clone(), Flags: flags.Clone(), pending: NewOMap[uint32, int]()}
}

func (r *Runner) post(node, port, kind, flag uint32) bool {
	for _, e := range r.evq {
		if e.node == node && e.kind == kind && e.port == port && e.flag == flag {
			return false
		}
		if e.node == node && (e.kind == 0 || e.kind == 2) {
			return false
		}
	}
	r.evq = append(r.evq, event{node, kind, port, flag})
	return true
}

func (r *Runner) tick() {
	for {
		if len(r.linkq) > 0 {
			r.propagate()
		} else if len(r.evq) > 0 {
			e := r.evq[0]
			r.evq = r.evq[1:]
			if !r.Finished.Has(e.node) {
				r.event(e.node, e.kind, e.port)
			}
		} else {
			break
		}
	}
}

func (r *Runner) pend(t uint32, d int) {
	c, _ := r.pending.Get(t)
	c += d
	if c <= 0 {
		r.pending.Delete(t)
	} else {
		r.pending.Set(t, c)
	}
}

func (r *Runner) propagate() {
	l0 := r.linkq[0]
	var l [2][]uint32
	if n := r.G.node(l0.node); n != nil {
		l, _ = n.Ports.Get(l0.port)
	}
	if l0.from < len(l[0]) {
		for _, t := range append([]uint32(nil), l[0][l0.from:]...) {
			r.activate(t)
		}
	}
	for _, b := range l[1] {
		if !r.Finished.Has(b) {
			r.cancel(b)
		}
	}
	r.linkq = r.linkq[1:]
	if c, _ := r.pending.Get(l0.node); c <= 1 {
		r.pending.Delete(l0.node)
	} else {
		r.pend(l0.node, -1)
	}
}

func (r *Runner) activate(t uint32) {
	if r.Active.Has(t) {
		r.reactivate(t)
		return
	}
	if r.Finished.Has(t) {
		return
	}
	n := r.G.node(t)
	if n == nil {
		return
	}
	pt, mark := false, false
	if len(n.Comps) == 0 {
		if n.Type == tRELAY {
			pt = true
		} else if n.Type == tNJOIN {
			if j, ok := r.G.P["ced85689"][t]; ok && j <= 1 {
				pt, mark = true, true
			}
		}
	}
	if pt || passTypes[n.Type] {
		r.Log = append(r.Log, LogEntry{What: "pass", Node: t})
		r.linkq = append(r.linkq, link{t, PORT["continue"], 0})
		r.pend(t, 1)
		if mark && n.Max > 1 {
			r.Finished.Add(t)
			r.Log = append(r.Log, LogEntry{What: "finished", Node: t, Why: "join"})
		}
		return
	}
	r.Active.Set(t, &[2]int{1, 0})
	r.Log = append(r.Log, LogEntry{What: "activated", Node: t})
	r.behave(t)
}

func (r *Runner) reactivate(t uint32) {
	a, _ := r.Active.Get(t)
	if a[0] >= r.G.node(t).Max {
		return
	}
	a[0]++
	r.Log = append(r.Log, LogEntry{What: "count", Node: t, N: uint32(a[0])})
	r.behave(t)
}

func (r *Runner) behave(t uint32) {
	n := r.G.node(t)
	if len(n.Comps) > 0 && !r.componentsHold(t, n) {
		return
	}
	a, _ := r.Active.Get(t)
	count, mask := a[0], a[1]
	switch n.Type {
	case tNJOIN:
		j, ok := r.G.P["ced85689"][t]
		if mask > 0 {
			r.post(t, 0, 3, 0)
		} else if ok && float64(count) >= j {
			r.post(t, PORT["continue"], 3, 0)
		}
	case tAND:
		if count == n.Max {
			r.post(t, PORT["continue"], 0, 0)
		} else if count > n.Max {
			r.post(t, 0, 2, 0)
		}
	default:
		r.execute(t, n)
	}
}

func (r *Runner) componentsHold(t uint32, n *Node) bool {
	for i, c := range n.Comps {
		cp := func(nm string) (float64, bool) {
			m := r.G.CProps[nm]
			if m == nil {
				return 0, false
			}
			v, ok := m[cpKey{i, t}]
			return v, ok
		}
		if c == "8e38e8ea" {
			h, ok1 := cp("hours")
			m, ok2 := cp("minutes")
			s, ok3 := cp("seconds")
			if !ok1 || !ok2 || !ok3 || float64(float64(h*3600)+float64(m*60))+s > 0 {
				return false
			}
			continue
		}
		want, ok := compToken[c]
		if !ok {
			return false
		}
		tok, ok := cp("6e4a88bf")
		if !ok || hasTok(r.Tokens, tok) != want {
			return false
		}
	}
	return true
}

func (r *Runner) prop(nm string, t uint32) (float64, bool) {
	v, ok := r.G.P[nm][t]
	return v, ok
}

func truthyF(f float64, ok bool) bool { return ok && f != 0 && !math.IsNaN(f) }

func (r *Runner) execute(t uint32, n *Node) {
	e := r.G.Beh[n.Type]
	if e == nil {
		return
	}
	m := e.Mode
	var ports []uint32
	for _, p := range e.Ports {
		ports = append(ports, joaat(p))
	}
	if v, ok := r.prop("6e4a88bf", t); n.Type == "fea4e5f0" && truthyF(v, ok) {
		r.Tokens.Add(uint32(v))
	}
	if v, ok := r.prop("e9806307", t); n.Type == "933d1311" && ok {
		b, ok2 := r.prop("1e720953", t)
		r.Flags.Set(uint32(v), truthyF(b, ok2))
	}
	if v, ok := r.prop("7bf6dc5f", t); n.Type == tHOLDER && truthyF(v, ok) {
		r.Tokens.Add(uint32(v))
	}
	if v, ok := r.prop("0c00c098", t); m == "soon" && truthyF(v, ok) {
		m = "wait"
	}
	if m == "branch" {
		var port uint32
		switch n.Type {
		case tFLAG:
			k, ok := r.prop("e9806307", t)
			if f, _ := r.Flags.Get(uint32(k)); ok && f {
				port = PORT["option2"]
			} else {
				port = PORT["option1"]
			}
		case tTOKEN:
			k, ok := r.prop("6e4a88bf", t)
			if ok && hasTok(r.Tokens, k) {
				port = PORT["option2"]
			} else {
				port = PORT["option1"]
			}
		default:
			port = PORT["option1"]
			r.Log = append(r.Log, LogEntry{What: "guess", Node: t, N: port})
		}
		r.post(t, port, 0, 0)
		return
	}
	if m == "pass" || m == "instant" || m == "async" || m == "soon" {
		if len(ports) == 0 {
			ks := n.Ports.Keys()
			if len(ks) > 0 {
				ports = []uint32{ks[0]}
			} else {
				ports = []uint32{0}
			}
		}
		r.post(t, ports[0], 0, 0)
		return
	}
	for _, p := range e.Kind1 {
		if n.Type == "8ea8f71f" {
			key := map[string]string{"unlocked": "98bab591", "activated": "e64e0807"}[p]
			v, ok := r.prop(key, t)
			if key == "" || !truthyF(v, ok) {
				continue
			}
		}
		r.post(t, joaat(p), 1, 0)
	}
}

func (r *Runner) exit(node uint32) {
	r.Active.Delete(node)
	r.Log = append(r.Log, LogEntry{What: "exit", Node: node})
}

func (r *Runner) event(node, kind, port uint32) {
	a, ok := r.Active.Get(node)
	if !ok {
		return
	}
	mx := r.G.node(node).Max
	switch {
	case kind == 0:
		r.exit(node)
	case kind == 1:
	case kind == 2 || (kind == 3 && !(a[1] > 0) && port == 0):
		if a[0] >= mx {
			r.exit(node)
		}
	case kind == 3:
		if a[0] < mx {
			r.Active.Delete(node)
			if !r.Finished.Has(node) {
				r.Finished.Add(node)
				r.Log = append(r.Log, LogEntry{What: "finished", Node: node, Why: "kind3"})
			}
		}
		r.exit(node)
	}
	if port == 0 {
		return
	}
	bit := portBit[port]
	if uint32(a[1])&bit == bit {
		return
	}
	a[1] |= int(bit)
	r.Log = append(r.Log, LogEntry{What: "fire", Node: node, N: port})
	r.linkq = append(r.linkq, link{node, port, 0})
	r.pend(node, 1)
}

func (r *Runner) targets(node uint32) []uint32 {
	n := r.G.node(node)
	if n == nil {
		return nil
	}
	var out []uint32
	n.Ports.Each(func(p uint32, l [2][]uint32) {
		if !notFollowed(p) {
			out = append(out, l[0]...)
		}
	})
	return out
}

func (r *Runner) downstream(node uint32) *OSet[uint32] {
	out := NewOSet[uint32]()
	type frame struct {
		ts []uint32
		i  int
	}
	stack := []*frame{{r.targets(node), 0}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		if f.i >= len(f.ts) {
			stack = stack[:len(stack)-1]
			continue
		}
		t := f.ts[f.i]
		f.i++
		tn := r.G.node(t)
		if tn == nil || tn.Type == tNJOIN || out.Has(t) {
			continue
		}
		out.Add(t)
		stack = append(stack, &frame{r.targets(t), 0})
	}
	return out
}

func (r *Runner) holders() []uint32 {
	var out []uint32
	r.Active.Each(func(x uint32, _ *[2]int) {
		if r.G.node(x).Type == tHOLDER {
			out = append(out, x)
		}
	})
	return out
}

func (r *Runner) cancel(b uint32) {
	before := r.holders()
	if r.Active.Delete(b) {
		r.Log = append(r.Log, LogEntry{What: "cancel", Node: b, Why: "B target"})
	}
	if !r.Finished.Has(b) {
		r.Finished.Add(b)
		r.Log = append(r.Log, LogEntry{What: "finished", Node: b, Why: "B target"})
	}
	r.downstream(b).Each(func(d uint32) {
		fin := r.G.node(d).Type == tAND || r.pending.Has(d)
		if r.Active.Delete(d) {
			r.Log = append(r.Log, LogEntry{What: "cancel", Node: d, Why: "downstream"})
		}
		if fin {
			if !r.Finished.Has(d) {
				r.Finished.Add(d)
				r.Log = append(r.Log, LogEntry{What: "finished", Node: d, Why: "downstream"})
			}
		} else {
			r.Log = append(r.Log, LogEntry{What: "removed", Node: d})
		}
	})
	var gone []uint32
	for _, x := range before {
		if !r.Active.Has(x) {
			gone = append(gone, x)
		}
	}
	if len(gone) == 0 {
		return
	}
	keep := map[float64]bool{}
	for _, x := range r.holders() {
		if v, ok := r.G.P["7bf6dc5f"][x]; ok {
			keep[v] = true
		}
	}
	for _, x := range gone {
		t, ok := r.G.P["7bf6dc5f"][x]
		if truthyF(t, ok) && !keep[t] && r.Tokens.Has(uint32(t)) {
			r.Tokens.Delete(uint32(t))
			r.Log = append(r.Log, LogEntry{What: "untoken", Node: x, N: uint32(t)})
		}
	}
}

// hasTok is tokens.has(v) for a number v.
func hasTok(s *OSet[uint32], v float64) bool {
	return v >= 0 && v < 4294967296 && v == math.Trunc(v) && s.Has(uint32(v))
}
