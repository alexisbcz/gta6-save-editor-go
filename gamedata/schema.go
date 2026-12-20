package gamedata

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

// Field types of the game's save schema (its parser reflection data), as the upstream page numbers them.
const (
	TBool   = 0
	TF32    = 7
	TStr    = 11
	TStruct = 12
	TArray  = 13
	TBitset = 15
	TMap    = 16
	TVec3   = 20
	TGUID   = 39
)

// Member is one field of a struct: [hash, type, sub, extra, count].
type Member struct {
	Hash  string
	Type  int
	Sub   int
	Extra *jsonx.Value // a struct name (string) or an element member (array)
}

// Schema is {s: {struct: [base, size, members]}, b: {block: struct}}.
type Schema struct {
	S     map[string]*jsonx.Value
	B     map[string]string
	cache map[string][]Member
}

func parseSchema(b []byte) (*Schema, error) {
	v, err := jsonx.Parse(string(b))
	if err != nil {
		return nil, err
	}
	s := &Schema{S: map[string]*jsonx.Value{}, B: map[string]string{}, cache: map[string][]Member{}}
	if v.Get("s") == nil || v.Get("b") == nil {
		return nil, fmt.Errorf("no s or b")
	}
	for _, k := range v.Get("s").O.Keys() {
		s.S[k] = v.Get("s").Get(k)
	}
	var bm map[string]string
	if err := json.Unmarshal([]byte(jsonx.Stringify(v.Get("b"))), &bm); err != nil {
		return nil, err
	}
	s.B = bm
	return s, nil
}

func memberOf(v *jsonx.Value) Member {
	m := Member{}
	if v == nil || v.K != jsonx.Arr {
		return m
	}
	if len(v.A) > 0 {
		m.Hash = v.A[0].S
	}
	if len(v.A) > 1 {
		m.Type = int(v.A[1].Float())
	}
	if len(v.A) > 2 {
		m.Sub = int(v.A[2].Float())
	}
	if len(v.A) > 3 {
		m.Extra = v.A[3]
	}
	return m
}

// Members of a struct, base members first, as the game writes them.
func (s *Schema) Members(sn string) []Member {
	if m, ok := s.cache[sn]; ok {
		return m
	}
	var out []Member
	if st := s.S[sn]; st != nil && st.K == jsonx.Arr && len(st.A) >= 3 {
		if base := st.A[0]; base.Truthy() && base.K == jsonx.Str {
			out = append(out, s.Members(base.S)...)
		}
		for _, x := range st.A[2].A {
			out = append(out, memberOf(x))
		}
	}
	s.cache[sn] = out
	return out
}

// Member finds a struct's field by key ("$0x<hash>").
func (s *Schema) Member(sn, key string) (Member, bool) {
	if !strings.HasPrefix(key, "$0x") || len(key) != 11 {
		return Member{}, false
	}
	for _, m := range s.Members(sn) {
		if m.Hash == key[3:] {
			return m, true
		}
	}
	return Member{}, false
}

var contentName = map[int]string{1: "char_array", 2: "char_array", 3: "short_array", 4: "short_array", 5: "int_array", 6: "int_array", 14: "int_array", 31: "int64_array", 32: "int64_array", 7: "float_array"}

func f6zero() string { return "0.000000" }

// DefaultText is a new value for a member, as the game would write it.
func (s *Schema) DefaultText(m Member, depth int) string {
	switch m.Type {
	case TBool:
		return "false"
	case TF32:
		return f6zero()
	case TVec3, 40:
		return `{"$x":0.000000,"$y":0.000000,"$z":0.000000}`
	case TGUID:
		return `{"$data":"00000000-0000-0000-0000-000000000000"}`
	case TStr:
		switch m.Sub {
		case 14:
			return `{"$data":"0x0000000000000000"}`
		case 3, 8:
			return `{"$data":""}`
		}
		return `{"$data":"0x00000000"}`
	case TStruct:
		sn := ""
		if m.Extra != nil && m.Extra.K == jsonx.Str {
			sn = m.Extra.S
		}
		return s.StructDefault(sn, m.Sub == 3, depth)
	case TArray:
		e := m.Extra
		if e == nil || e.K != jsonx.Arr || !e.Truthy() {
			return "[]"
		}
		em := memberOf(e)
		if em.Type == TStruct || em.Type == TStr || em.Type == TBool || contentName[em.Type] == "" {
			return "[]"
		}
		return `{"$content":"` + contentName[em.Type] + `"}`
	case TBitset:
		return `{"$bits":0,"$content":"int_array"}`
	case TMap:
		return "[]"
	}
	return "0"
}

// StructDefault is a new struct value with every field at its default.
func (s *Schema) StructDefault(sn string, poly bool, depth int) string {
	if sn == "" || depth > 12 {
		return "{}"
	}
	var parts []string
	for _, m := range s.Members(sn) {
		parts = append(parts, `"$0x`+m.Hash+`":`+s.DefaultText(m, depth+1))
	}
	if poly {
		v, _ := strconv.ParseUint(sn, 16, 64)
		parts = append([]string{`"$type":` + strconv.FormatUint(v, 10)}, parts...)
	}
	return "{" + strings.Join(parts, ",") + "}"
}
