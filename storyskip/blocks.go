package storyskip

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

// The six blocks the story skip reads and writes (by hash).
var BLOCK = []struct{ K, H string }{{"flow", "d9851844"}, {"comp", "5299e475"}, {"tags", "8496351d"}, {"cp", "c5c89169"}, {"disc", "940e954d"}, {"stats", "0635cbd9"}}

const (
	storyScope  = "5b5eeffe"
	flowVersion = 4099
	flowID      = 0x5b5eeffe
	doneBit     = 0x80
	offerVal    = 0x140
	offeredDone = 0x1c0
)

func blockHash(k string) string {
	for _, b := range BLOCK {
		if b.K == k {
			return b.H
		}
	}
	return ""
}

// parseHex is parseInt(s, 16) for the 8-digit ids the blocks hold.
func parseHex(s string) uint32 {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	end := 0
	for end < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[end]) >= 0 {
		end++
	}
	v, _ := strconv.ParseUint(s[:end], 16, 64)
	return uint32(v)
}

func s32(h string) int32 { return int32(parseHex(h)) }

// get walks object keys, panicking (a JavaScript TypeError) on a missing step.
func get(v *jsonx.Value, keys ...string) *jsonx.Value {
	for _, k := range keys {
		if v == nil || v.K != jsonx.Obj {
			panic(fmt.Errorf("the block has no %s", k))
		}
		v = v.Get(k)
	}
	return v
}

func arr(v *jsonx.Value) []*jsonx.Value {
	if v == nil || v.K != jsonx.Arr {
		panic(errors.New("a list the story needs is missing"))
	}
	return v.A
}

func dat(v *jsonx.Value) string {
	d := get(v, "$data")
	if d == nil || d.K != jsonx.Str {
		panic(errors.New("a $data hash is missing"))
	}
	if len(d.S) < 2 {
		return ""
	}
	return d.S[2:]
}

func num(v *jsonx.Value) float64 { return v.Float() }

func unwrap(o *jsonx.Value) *jsonx.Value {
	first := func(v *jsonx.Value) *jsonx.Value {
		if v == nil || v.K != jsonx.Obj || v.O.Len() == 0 {
			panic(errors.New("a block is empty"))
		}
		return v.Get(v.O.Keys()[0])
	}
	w := first(first(o))
	if x := w.Get("$0x45a134ec"); x.Truthy() {
		return x
	}
	return w
}

type blk struct {
	o, body *jsonx.Value
}

type blocks map[string]*blk

// open parses the six blocks; a block that does not round-trip exactly is refused.
func open(texts map[string]string) (blocks, error) {
	B := blocks{}
	for _, b := range BLOCK {
		t, ok := texts[b.H]
		if !ok {
			return nil, fmt.Errorf("the save has no block %s", b.H)
		}
		o, err := jsonx.Parse(t)
		if err != nil {
			return nil, fmt.Errorf("block %s: %w", b.H, err)
		}
		if jsonx.Stringify(o) != t {
			return nil, fmt.Errorf("block %s does not round-trip", b.H)
		}
		B[b.K] = &blk{o: o, body: unwrap(o)}
	}
	return B, nil
}

type statRow struct {
	arr *jsonx.Value
	i   int
	v   float64
}

func statRows(o *jsonx.Value) *OMap[string, *statRow] {
	tbl := func(k string) []string {
		var out []string
		d := o.Get(k).Get("$data")
		if d == nil || d.K != jsonx.Arr {
			return out
		}
		for _, v := range d.A {
			out = append(out, hx(jsonx.ToUint32(num(v))))
		}
		return out
	}
	A, Bt, S := tbl("$0x50983a95"), tbl("$0x592f1d24"), tbl("$0xe93457ea")
	at := func(t []string, f float64) string {
		if f >= 0 && f == math.Trunc(f) && int(f) < len(t) {
			return t[int(f)]
		}
		return "undefined"
	}
	rows := NewOMap[string, *statRow]()
	for _, g := range o.O.Keys() {
		v := o.Get(g)
		if v == nil || v.K != jsonx.Obj || !v.Get("$0x92f37a48").Truthy() {
			continue
		}
		col := func(k string) []*jsonx.Value {
			d := v.Get(k).Get("$data")
			if d.Truthy() && d.K == jsonx.Arr {
				return d.A
			}
			return nil
		}
		a, b, s := col("$0x92f37a48"), col("$0x4d20ff5b"), col("$0x46be9d78")
		val := v.Get("$0x450ce2f0")
		if d := val.Get("$data"); d.Truthy() {
			val = d
		}
		for i := range a {
			var bi, si float64 = math.NaN(), math.NaN()
			if i < len(b) {
				bi = num(b[i])
			}
			if i < len(s) {
				si = num(s[i])
			}
			key := at(A, num(a[i])) + "." + at(Bt, bi) + "@" + at(S, si)
			if !rows.Has(key) {
				x := math.NaN()
				if val != nil && val.K == jsonx.Arr && i < len(val.A) {
					x = num(val.A[i])
				}
				rows.Set(key, &statRow{arr: val, i: i, v: x})
			}
		}
	}
	return rows
}

// State is the story state of a save.
type State struct {
	Active      *OMap[uint32, *[2]int]
	Finished    *OSet[uint32]
	Guids       []string
	Tokens      *OSet[uint32]
	Flags       *OMap[uint32, bool]
	Completions []string
	CType       map[string]float64
	Disc        *OMap[string, float64]
	Order       []string
	Stat702     string
}

func (s *State) hasCompletion(c string) bool {
	for _, x := range s.Completions {
		if x == c {
			return true
		}
	}
	return false
}

func stateOf(B blocks) (*State, error) {
	fl := get(B["flow"].body, "$0xb1c573d9")
	st := statRows(B["stats"].body)
	hdr := get(fl, "$0x34a340f1")
	if num(get(hdr, "$0x53149a19")) != flowVersion || jsonx.ToUint32(num(get(hdr, "$0xe30a73b2"))) != flowID {
		return nil, errors.New("ScriptFlow header is not 4099 / 5b5eeffe")
	}
	S := &State{Active: NewOMap[uint32, *[2]int](), Finished: NewOSet[uint32](), Tokens: NewOSet[uint32](), Flags: NewOMap[uint32, bool](), CType: map[string]float64{}, Disc: NewOMap[string, float64]()}
	for _, e := range arr(get(fl, "$0xaabfe8db")) {
		m := 0.0
		if x := e.Get("$0x7c27f103"); x != nil && x.K != jsonx.Null {
			m = num(x)
		}
		S.Active.Set(jsonx.ToUint32(num(e.Get("$0xe30a73b2"))), &[2]int{int(num(e.Get("$0xfd24cf9c"))), int(m)})
	}
	for _, e := range arr(get(fl, "$0xe528edb8")) {
		if x := jsonx.ToUint32(num(e.Get("$0xe30a73b2"))); x != 0 {
			S.Finished.Add(x)
		}
	}
	for _, g := range arr(get(fl, "$0x93206268")) {
		S.Guids = append(S.Guids, get(g, "$0x7ba4461c", "$data").S)
	}
	for _, e := range arr(get(B["tags"].body, "$0x87fcfc4b")) {
		S.Tokens.Add(parseHex(dat(e.Get("$0x964561c1"))))
	}
	for _, e := range arr(get(B["cp"].body, "$0x7e28a2a9")) {
		S.Flags.Set(parseHex(dat(e.Get("$0x6098a50e"))), e.Get("$0xf4e53011").Truthy())
	}
	for _, e := range arr(get(B["comp"].body, "$0x7ed0c5af")) {
		c := dat(e.Get("$0xea0ddfb4"))
		S.Completions = append(S.Completions, c)
		S.CType[c] = num(e.Get("$0x56a4ee91"))
	}
	for _, e := range arr(get(B["disc"].body, "$0xe7c7e525")) {
		S.Disc.Set(dat(e.Get("$0xacec22be")), num(e.Get("$0x56df0684")))
	}
	for _, e := range arr(get(B["disc"].body, "$0x84a65919")) {
		S.Order = append(S.Order, dat(e))
	}
	S.Stat702 = "00000000"
	if r, ok := st.Get("702d5a0c.00000000@" + storyScope); ok {
		S.Stat702 = hx(jsonx.ToUint32(r.v))
	}
	return S, nil
}

// Read is the story state of a save's blocks.
func Read(texts map[string]string) (s *State, err error) {
	defer recoverErr(&err)
	B, err := open(texts)
	if err != nil {
		return nil, err
	}
	return stateOf(B)
}

func recoverErr(err *error) {
	if r := recover(); r != nil {
		if e, ok := r.(error); ok {
			*err = e
			return
		}
		*err = fmt.Errorf("%v", r)
	}
}
