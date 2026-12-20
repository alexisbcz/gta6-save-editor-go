package storyskip

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

// Node is one node of the story graph.
type Node struct {
	ID    uint32
	Type  string
	Max   int
	Comps []string
	Ports *OMap[uint32, [2][]uint32] // port -> list A (activated), list B (cancelled)
	Inc   [][2]uint32                // (source, port) feeding it
}

// Step is one step of the chain New Game -> end.
type Step struct {
	N       int
	Nodes   []string
	Code    int
	Chapter int
	Title   string
	NoTitle bool // the step's title is null in the data
	ID      string
	Kind    string
	Name    string
	Key     string
	I       int
	IDs     []uint32
}

// Mission is one mission of the story flow.
type Mission struct {
	Node      string
	Name      string
	ID        string
	Title     string
	Kind      string
	Chapter   int
	Step      *int
	Req       []string
	SelfStart bool
	Order     int
	ID32      uint32
}

// Chapter is one chapter's markers.
type Chapter struct {
	N             int
	Title         string
	Holder        string
	CompleteToken string
	FirstStep     int
}

// Beh is a node type's decoded behaviour.
type Beh struct {
	Mode  string
	Ports []string
	Kind1 []string
}

type cpKey struct {
	i  int
	id uint32
}

// Start is the owned state of the game's first autosave of a new game (storyflow.json start).
type Start struct {
	Active      [][3]float64
	Guids       []string
	Tokens      []string
	Flags       [][2]any // [hex, bool]
	Completions [][2]any // [hex, type]
	Disc        [][2]any // [hex, value]
	Order       []string
	Stat702     string
}

// Graph is the loaded story flow (upstream StorySkip.load).
type Graph struct {
	N            *OMap[uint32, *Node]
	P            map[string]map[uint32]float64
	CProps       map[string]map[cpKey]float64
	Tok          map[uint32]*OMap[uint32, []uint32]
	Content      map[uint32][2]string
	Beh          map[string]*Beh
	Names        map[string][2]string
	Alias        map[string][]string
	Filt         map[string]bool
	Backfill     map[string][]string
	OceanBeach   map[string]bool
	StatFreeze   string
	NoDiscovery  map[string]bool
	Guid         map[uint32]string
	Chapters     []Chapter
	End          uint32
	Epilogue     uint32
	FinalMission uint32
	Stateful     map[string]string
	Root         uint32
	MenuIndex    map[string]int
	Start        *Start
	Awards       map[string]float64
	Chain        []*Step
	Missions     []*Mission
	ByNode       map[uint32]*Mission
	Need         map[uint32]int
	HolderTok    *OMap[uint32, uint32]
	SetTok       map[uint32]bool

	owned    *ownedParts
	aheadKey []string
	aheadVal *OSet[string]
}

func hexU(s string) uint32 {
	v, _ := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 32)
	return uint32(v)
}

func toU32(v *jsonx.Value) uint32 { return jsonx.ToUint32(v.Float()) }
func toInt(v *jsonx.Value) int    { return int(v.Float()) }
func strs(v *jsonx.Value) []string {
	var out []string
	if v == nil {
		return out
	}
	for _, x := range v.A {
		out = append(out, x.S)
	}
	return out
}

// Load reads storyflow.json (the STORYFLOW data of the upstream page).
func Load(blob *jsonx.Value) (g *Graph, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the story flow data is not as expected: %v", r)
		}
	}()
	if blob == nil || blob.K != jsonx.Obj {
		return nil, errors.New("the story flow data is not an object")
	}
	for _, k := range []string{"ids", "types", "ports", "ctypes", "rows", "props", "cprops", "tok", "content", "beh", "names", "alias", "filt", "backfill", "oceanBeach", "statFreeze", "noDiscovery", "guid", "chapters", "end", "epilogue", "finalMission", "stateful", "root", "chain", "missions"} {
		if blob.Get(k) == nil {
			return nil, fmt.Errorf("the story flow data has no %q", k)
		}
	}
	ids := make([]uint32, len(blob.Get("ids").A))
	for i, x := range blob.Get("ids").A {
		ids[i] = toU32(x)
	}
	types, ctypes := strs(blob.Get("types")), strs(blob.Get("ctypes"))
	var ports []uint32
	for _, p := range blob.Get("ports").A {
		ports = append(ports, hexU(p.S))
	}
	g = &Graph{N: NewOMap[uint32, *Node]()}
	for i, row := range blob.Get("rows").A {
		ti, mx, comps, out := toInt(row.A[0]), toInt(row.A[1]), row.A[2], row.A[3]
		po := NewOMap[uint32, [2][]uint32]()
		for _, o := range out.A {
			var a, b []uint32
			for _, k := range o.A[1].A {
				a = append(a, ids[toInt(k)])
			}
			for _, k := range o.A[2].A {
				b = append(b, ids[toInt(k)])
			}
			po.Set(ports[toInt(o.A[0])], [2][]uint32{a, b})
		}
		var cs []string
		for _, c := range comps.A {
			cs = append(cs, ctypes[toInt(c)])
		}
		g.N.Set(ids[i], &Node{ID: ids[i], Type: types[ti], Max: mx, Comps: cs, Ports: po})
	}
	g.N.Each(func(_ uint32, x *Node) {
		x.Ports.Each(func(p uint32, l [2][]uint32) {
			for _, t := range l[0] {
				y, ok := g.N.Get(t)
				if !ok {
					continue
				}
				dup := false
				for _, e := range y.Inc {
					if e[0] == x.ID && e[1] == p {
						dup = true
						break
					}
				}
				if !dup {
					y.Inc = append(y.Inc, [2]uint32{x.ID, p})
				}
			}
		})
	})
	g.N.Each(func(_ uint32, x *Node) {
		sort.SliceStable(x.Inc, func(i, j int) bool {
			a, b := x.Inc[i], x.Inc[j]
			if a[0] != b[0] {
				return a[0] < b[0]
			}
			return a[1] < b[1]
		})
	})
	col := func(c *jsonx.Value) map[uint32]float64 {
		m := map[uint32]float64{}
		if c == nil || c.K != jsonx.Obj {
			return m
		}
		for _, k := range c.O.Keys() {
			n, _ := strconv.Atoi(k)
			m[ids[n]] = c.Get(k).Float()
		}
		return m
	}
	g.P = map[string]map[uint32]float64{}
	for _, k := range blob.Get("props").O.Keys() {
		g.P[k] = col(blob.Get("props").Get(k))
	}
	for _, k := range []string{"ced85689", "7bf6dc5f", "6e4a88bf", "e9806307", "1e720953", "0c00c098", "98bab591", "e64e0807"} {
		if g.P[k] == nil {
			g.P[k] = map[uint32]float64{}
		}
	}
	g.CProps = map[string]map[cpKey]float64{}
	for _, nm := range blob.Get("cprops").O.Keys() {
		c, m := blob.Get("cprops").Get(nm), map[cpKey]float64{}
		for _, k := range c.O.Keys() {
			a, b, _ := strings.Cut(k, ":")
			i, _ := strconv.Atoi(a)
			j, _ := strconv.Atoi(b)
			m[cpKey{i, ids[j]}] = c.Get(k).Float()
		}
		g.CProps[nm] = m
	}
	g.Tok = map[uint32]*OMap[uint32, []uint32]{}
	tk := blob.Get("tok")
	for _, k := range tk.O.Keys() {
		n, _ := strconv.Atoi(k)
		m := NewOMap[uint32, []uint32]()
		v := tk.Get(k)
		for _, p := range v.O.Keys() {
			var ts []uint32
			x := v.Get(p)
			if x.K == jsonx.Arr {
				for _, t := range x.A {
					ts = append(ts, toU32(t))
				}
			} else {
				ts = append(ts, toU32(x))
			}
			m.Set(hexU(p), ts)
		}
		g.Tok[ids[n]] = m
	}
	g.Content = map[uint32][2]string{}
	for _, k := range blob.Get("content").O.Keys() {
		n, _ := strconv.Atoi(k)
		v := blob.Get("content").Get(k)
		g.Content[ids[n]] = [2]string{v.A[0].S, v.A[1].S}
	}
	g.Beh = map[string]*Beh{}
	for _, k := range blob.Get("beh").O.Keys() {
		v := blob.Get("beh").Get(k)
		b := &Beh{Ports: strs(v.Get("ports")), Kind1: strs(v.Get("kind1"))}
		if m := v.Get("mode"); m != nil {
			b.Mode = m.S
		}
		g.Beh[k] = b
	}
	g.Names = map[string][2]string{}
	for _, k := range blob.Get("names").O.Keys() {
		v := blob.Get("names").Get(k)
		var t [2]string
		for i := 0; i < 2 && i < len(v.A); i++ {
			t[i] = v.A[i].S
		}
		g.Names[k] = t
	}
	g.Alias = map[string][]string{}
	for _, k := range blob.Get("alias").O.Keys() {
		g.Alias[k] = strs(blob.Get("alias").Get(k))
	}
	set := func(v *jsonx.Value) map[string]bool {
		m := map[string]bool{}
		for _, s := range strs(v) {
			m[s] = true
		}
		return m
	}
	g.Filt, g.OceanBeach, g.NoDiscovery = set(blob.Get("filt")), set(blob.Get("oceanBeach")), set(blob.Get("noDiscovery"))
	g.Backfill = map[string][]string{}
	for _, k := range blob.Get("backfill").O.Keys() {
		g.Backfill[k] = strs(blob.Get("backfill").Get(k))
	}
	g.StatFreeze = blob.Get("statFreeze").S
	g.Guid = map[uint32]string{}
	for _, k := range blob.Get("guid").O.Keys() {
		n, _ := strconv.Atoi(k)
		g.Guid[ids[n]] = blob.Get("guid").Get(k).S
	}
	for _, c := range blob.Get("chapters").A {
		g.Chapters = append(g.Chapters, Chapter{N: toInt(c.Get("n")), Title: c.Get("title").S, Holder: c.Get("holder").S, CompleteToken: c.Get("completeToken").S, FirstStep: toInt(c.Get("firstStep"))})
	}
	if len(g.Chapters) < 5 {
		return nil, errors.New("the story flow data has fewer than 5 chapters")
	}
	g.End, g.Epilogue, g.FinalMission = hexU(blob.Get("end").S), hexU(blob.Get("epilogue").S), hexU(blob.Get("finalMission").S)
	g.Stateful = map[string]string{}
	for _, k := range blob.Get("stateful").O.Keys() {
		g.Stateful[k] = blob.Get("stateful").Get(k).S
	}
	g.Root = ids[toInt(blob.Get("root"))]
	g.MenuIndex = map[string]int{}
	if mi := blob.Get("menuIndex"); mi != nil && mi.K == jsonx.Obj {
		for _, k := range mi.O.Keys() {
			g.MenuIndex[k] = toInt(mi.Get(k))
		}
	}
	g.Awards = map[string]float64{}
	if aw := blob.Get("awards"); aw != nil && aw.K == jsonx.Obj {
		for _, k := range aw.O.Keys() {
			g.Awards[k] = aw.Get(k).Float()
		}
	}
	if st := blob.Get("start"); st != nil && st.K == jsonx.Obj {
		s := &Start{Guids: strs(st.Get("guids")), Tokens: strs(st.Get("tokens")), Order: strs(st.Get("order")), Stat702: st.Get("stat702").S}
		for _, a := range st.Get("active").A {
			s.Active = append(s.Active, [3]float64{a.A[0].Float(), a.A[1].Float(), a.A[2].Float()})
		}
		for _, f := range st.Get("flags").A {
			s.Flags = append(s.Flags, [2]any{f.A[0].S, f.A[1].Truthy()})
		}
		for _, c := range st.Get("completions").A {
			s.Completions = append(s.Completions, [2]any{c.A[0].S, c.A[1]})
		}
		for _, d := range st.Get("disc").A {
			s.Disc = append(s.Disc, [2]any{d.A[0].S, d.A[1]})
		}
		g.Start = s
	}
	for i, s := range blob.Get("chain").A {
		st := &Step{N: toInt(s.Get("n")), Nodes: strs(s.Get("nodes")), Code: toInt(s.Get("code")), Chapter: toInt(s.Get("chapter")), I: i}
		for k, p := range map[string]*string{"title": &st.Title, "id": &st.ID, "kind": &st.Kind, "name": &st.Name, "key": &st.Key} {
			if v := s.Get(k); v != nil {
				*p = v.S
			}
		}
		if v := s.Get("title"); v == nil || v.K != jsonx.Str {
			st.NoTitle = true
		}
		for _, h := range st.Nodes {
			st.IDs = append(st.IDs, hexU(h))
		}
		g.Chain = append(g.Chain, st)
	}
	g.ByNode = map[uint32]*Mission{}
	for _, m := range blob.Get("missions").A {
		ms := &Mission{Node: m.Get("node").S, Req: strs(m.Get("req")), Chapter: toInt(m.Get("chapter"))}
		for k, p := range map[string]*string{"name": &ms.Name, "id": &ms.ID, "title": &ms.Title, "kind": &ms.Kind} {
			if v := m.Get(k); v != nil && v.K == jsonx.Str {
				*p = v.S
			}
		}
		if s := m.Get("step"); s != nil && s.K != jsonx.Null {
			n := toInt(s)
			ms.Step = &n
		}
		if o := m.Get("order"); o != nil {
			ms.Order = toInt(o)
		}
		ms.SelfStart = m.Get("selfStart").Truthy()
		ms.ID32 = hexU(ms.Node)
		g.Missions = append(g.Missions, ms)
		if _, ok := g.ByNode[ms.ID32]; !ok {
			g.ByNode[ms.ID32] = ms
		} else {
			g.ByNode[ms.ID32] = ms // new Map(...) keeps the last
		}
	}
	g.Need = map[uint32]int{}
	g.N.Each(func(id uint32, x *Node) {
		k := len(x.Inc)
		ced, has := g.P["ced85689"][id]
		switch x.Type {
		case tAND:
			g.Need[id] = max(1, min(k, x.Max))
		case tNJOIN:
			j := 1.0
			if has {
				j = ced
			}
			g.Need[id] = int(math.Max(1, math.Min(float64(k), j)))
		default:
			g.Need[id] = 1
		}
	})
	g.HolderTok = NewOMap[uint32, uint32]()
	g.N.Each(func(id uint32, x *Node) {
		if x.Type == tHOLDER {
			if t := g.P["7bf6dc5f"][id]; t != 0 && !math.IsNaN(t) {
				g.HolderTok.Set(id, uint32(t))
			}
		}
	})
	g.SetTok = map[uint32]bool{}
	g.N.Each(func(id uint32, x *Node) {
		if x.Type == "fea4e5f0" {
			if t := g.P["6e4a88bf"][id]; t != 0 && !math.IsNaN(t) {
				g.SetTok[uint32(t)] = true
			}
		}
	})
	for _, m := range g.Tok {
		m.Each(func(_ uint32, ts []uint32) {
			for _, t := range ts {
				g.SetTok[t] = true
			}
		})
	}
	return g, nil
}

func (g *Graph) ty(x uint32) string {
	n, ok := g.N.Get(x)
	if !ok {
		panic(fmt.Errorf("node %s is not in the graph", HX(x)))
	}
	return n.Type
}

func (g *Graph) node(x uint32) *Node { n, _ := g.N.Get(x); return n }

func (g *Graph) mode(x uint32) string {
	if b := g.Beh[g.ty(x)]; b != nil {
		return b.Mode
	}
	return ""
}

func (g *Graph) title(x uint32) string {
	c, ok := g.Content[x]
	if !ok {
		return HX(x)
	}
	t, ok := g.Names[c[0]]
	if !ok {
		return HX(x)
	}
	s := ""
	if t[0] != "" {
		s = t[0] + " "
	}
	name := t[1]
	if name == "" {
		name = c[0]
	}
	return s + `"` + name + `"`
}

func hx(n uint32) string { return fmt.Sprintf("%08x", n) }

// HX is a node id as 8 uppercase hex digits.
func HX(n uint32) string { return fmt.Sprintf("%08X", n) }
