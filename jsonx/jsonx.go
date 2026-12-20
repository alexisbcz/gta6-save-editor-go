// Package jsonx is a lossless JSON tree with the semantics of JavaScript's JSON.parse and JSON.stringify as the
// upstream editor uses them: numbers keep their source text (JSON.rawJSON), objects keep the key order a JavaScript
// object has (integer-like keys first, ascending, then the rest in insertion order), strings are re-escaped the way
// JSON.stringify writes them. A block whose Stringify differs from its text is one the upstream engine refuses.
package jsonx

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Kind is the type of a Value.
type Kind uint8

const (
	Null Kind = iota
	Bool
	Num // a JavaScript number made by code (formatted as Number.prototype.toString)
	Raw // a number literal kept as written (JSON.rawJSON)
	Str
	Arr
	Obj
)

// Value is one JSON value. Arrays and objects are shared by pointer, as in JavaScript.
type Value struct {
	K   Kind
	B   bool
	N   float64
	S   string // Raw: the literal; Str: the decoded string
	lit string // Str: the literal JSON.stringify writes
	A   []*Value
	O   *Object
}

// Object is a JavaScript object's own properties in their iteration order.
type Object struct {
	keys []string
	m    map[string]*Value
}

func NewObject() *Object { return &Object{m: map[string]*Value{}} }

// Constructors.
func NewNull() *Value          { return &Value{K: Null} }
func NewBool(b bool) *Value    { return &Value{K: Bool, B: b} }
func NewNum(f float64) *Value  { return &Value{K: Num, N: f} }
func NewInt(i int64) *Value    { return &Value{K: Num, N: float64(i)} }
func NewRaw(lit string) *Value { return &Value{K: Raw, S: lit} }
func NewStr(s string) *Value   { return &Value{K: Str, S: s, lit: quote(s)} }
func NewArr(a ...*Value) *Value {
	if a == nil {
		a = []*Value{}
	}
	return &Value{K: Arr, A: a}
}
func NewObj(kv ...any) *Value {
	o := NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1].(*Value))
	}
	return &Value{K: Obj, O: o}
}

// arrayIndex says whether k is a canonical array index ("0", "17", not "01"), which JavaScript orders first.
func arrayIndex(k string) (uint32, bool) {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	if v >= 1<<32-1 {
		return 0, false
	}
	return uint32(v), true
}

// Set adds or replaces a property; a new property goes where JavaScript would put it.
func (o *Object) Set(k string, v *Value) {
	if _, ok := o.m[k]; ok {
		o.m[k] = v
		return
	}
	o.m[k] = v
	if idx, ok := arrayIndex(k); ok {
		at := 0
		for at < len(o.keys) {
			j, ok2 := arrayIndex(o.keys[at])
			if !ok2 || j > idx {
				break
			}
			at++
		}
		o.keys = append(o.keys, "")
		copy(o.keys[at+1:], o.keys[at:])
		o.keys[at] = k
		return
	}
	o.keys = append(o.keys, k)
}

func (o *Object) Get(k string) *Value { return o.m[k] }
func (o *Object) Has(k string) bool   { _, ok := o.m[k]; return ok }
func (o *Object) Keys() []string      { return o.keys }
func (o *Object) Len() int            { return len(o.keys) }
func (o *Object) Delete(k string) {
	if _, ok := o.m[k]; !ok {
		return
	}
	delete(o.m, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			return
		}
	}
}

// Get is v[k] for an object (nil when v is not an object or has no k).
func (v *Value) Get(k string) *Value {
	if v == nil || v.K != Obj {
		return nil
	}
	return v.O.Get(k)
}

// Set is v[k] = x on an object.
func (v *Value) Set(k string, x *Value) { v.O.Set(k, x) }

// Index is v[i] for an array.
func (v *Value) Index(i int) *Value {
	if v == nil || v.K != Arr || i < 0 || i >= len(v.A) {
		return nil
	}
	return v.A[i]
}

// Truthy is JavaScript's ToBoolean.
func (v *Value) Truthy() bool {
	if v == nil {
		return false
	}
	switch v.K {
	case Null:
		return false
	case Bool:
		return v.B
	case Num:
		return v.N != 0 && !math.IsNaN(v.N)
	case Raw:
		f := v.Float()
		return f != 0 && !math.IsNaN(f)
	case Str:
		return v.S != ""
	}
	return true
}

// Float is the upstream num(): a raw number as a Number, a number as itself; NaN for anything else.
func (v *Value) Float() float64 {
	if v == nil {
		return math.NaN()
	}
	switch v.K {
	case Num:
		return v.N
	case Raw:
		f, err := strconv.ParseFloat(v.S, 64)
		if err != nil {
			var ne *strconv.NumError
			if errors.As(err, &ne) && ne.Err == strconv.ErrRange {
				return f
			}
			return math.NaN()
		}
		return f
	case Bool:
		if v.B {
			return 1
		}
		return 0
	case Null:
		return 0
	}
	return math.NaN()
}

// IsNumber says whether v is a number (raw or not).
func (v *Value) IsNumber() bool { return v != nil && (v.K == Num || v.K == Raw) }

// Parse is JSON.parse(text, reviver keeping every number as JSON.rawJSON(source)).
func Parse(text string) (*Value, error) {
	p := &parser{s: text}
	p.ws()
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	p.ws()
	if p.i != len(p.s) {
		return nil, p.fail("unexpected text after JSON")
	}
	return v, nil
}

type parser struct {
	s string
	i int
}

func (p *parser) fail(m string) error { return fmt.Errorf("JSON: %s at %d", m, p.i) }

func (p *parser) ws() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *parser) value() (*Value, error) {
	if p.i >= len(p.s) {
		return nil, p.fail("unexpected end")
	}
	switch c := p.s[p.i]; {
	case c == '{':
		p.i++
		o := NewObject()
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			return &Value{K: Obj, O: o}, nil
		}
		for {
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != '"' {
				return nil, p.fail("expected a key")
			}
			k, _, err := p.str()
			if err != nil {
				return nil, err
			}
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != ':' {
				return nil, p.fail("expected :")
			}
			p.i++
			p.ws()
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			o.Set(k, v) // a repeated key keeps its first place and takes the last value, as in JavaScript
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == '}' {
				p.i++
				return &Value{K: Obj, O: o}, nil
			}
			return nil, p.fail("expected , or }")
		}
	case c == '[':
		p.i++
		a := []*Value{}
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			return &Value{K: Arr, A: a}, nil
		}
		for {
			p.ws()
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			a = append(a, v)
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				return &Value{K: Arr, A: a}, nil
			}
			return nil, p.fail("expected , or ]")
		}
	case c == '"':
		s, lit, err := p.str()
		if err != nil {
			return nil, err
		}
		return &Value{K: Str, S: s, lit: lit}, nil
	case c == 't' && strings.HasPrefix(p.s[p.i:], "true"):
		p.i += 4
		return NewBool(true), nil
	case c == 'f' && strings.HasPrefix(p.s[p.i:], "false"):
		p.i += 5
		return NewBool(false), nil
	case c == 'n' && strings.HasPrefix(p.s[p.i:], "null"):
		p.i += 4
		return NewNull(), nil
	case c == '-' || (c >= '0' && c <= '9'):
		return p.num()
	}
	return nil, p.fail(fmt.Sprintf("unexpected %q", p.s[p.i]))
}

func (p *parser) num() (*Value, error) {
	s := p.i
	if p.s[p.i] == '-' {
		p.i++
	}
	digits := func() int {
		n := 0
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
			n++
		}
		return n
	}
	if p.i < len(p.s) && p.s[p.i] == '0' {
		p.i++
	} else if digits() == 0 {
		return nil, p.fail("bad number")
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		if digits() == 0 {
			return nil, p.fail("bad number")
		}
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if digits() == 0 {
			return nil, p.fail("bad number")
		}
	}
	return NewRaw(p.s[s:p.i]), nil
}

// str reads a string literal: its value (as UTF-8, lone surrogates as WTF-8) and the literal JSON.stringify writes for it.
func (p *parser) str() (string, string, error) {
	p.i++ // opening quote
	var units []uint16
	plain := true
	start := p.i
	for {
		if p.i >= len(p.s) {
			return "", "", p.fail("unterminated string")
		}
		c := p.s[p.i]
		if c == '"' {
			break
		}
		if c < 0x20 {
			return "", "", p.fail("control character in string")
		}
		if c == '\\' {
			if plain {
				units = toUnits(p.s[start:p.i])
				plain = false
			}
			p.i++
			if p.i >= len(p.s) {
				return "", "", p.fail("unterminated string")
			}
			e := p.s[p.i]
			p.i++
			switch e {
			case '"', '\\', '/':
				units = append(units, uint16(e))
			case 'b':
				units = append(units, 8)
			case 'f':
				units = append(units, 12)
			case 'n':
				units = append(units, 10)
			case 'r':
				units = append(units, 13)
			case 't':
				units = append(units, 9)
			case 'u':
				if p.i+4 > len(p.s) {
					return "", "", p.fail("bad \\u escape")
				}
				v, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 16)
				if err != nil {
					return "", "", p.fail("bad \\u escape")
				}
				units = append(units, uint16(v))
				p.i += 4
			default:
				return "", "", p.fail("bad escape")
			}
			continue
		}
		if !plain {
			r, n := utf8.DecodeRuneInString(p.s[p.i:])
			if r == utf8.RuneError && n == 1 {
				return "", "", p.fail("invalid UTF-8")
			}
			units = utf16.AppendRune(units, r)
			p.i += n
			continue
		}
		p.i++
	}
	end := p.i
	p.i++
	if plain {
		s := p.s[start:end]
		if !utf8.ValidString(s) {
			return "", "", p.fail("invalid UTF-8")
		}
		return s, quoteUnits(nil, s), nil
	}
	return fromUnits(units), quoteUnits(units, ""), nil
}

func toUnits(s string) []uint16 {
	u := make([]uint16, 0, len(s))
	for _, r := range s {
		u = utf16.AppendRune(u, r)
	}
	return u
}

// fromUnits makes a Go string of UTF-16 units; a lone surrogate becomes its 3-byte WTF-8 form.
func fromUnits(u []uint16) string {
	var b strings.Builder
	for i := 0; i < len(u); i++ {
		c := u[i]
		if c >= 0xd800 && c < 0xdc00 && i+1 < len(u) && u[i+1] >= 0xdc00 && u[i+1] < 0xe000 {
			b.WriteRune(utf16.DecodeRune(rune(c), rune(u[i+1])))
			i++
			continue
		}
		if c >= 0xd800 && c < 0xe000 {
			b.WriteByte(byte(0xe0 | c>>12))
			b.WriteByte(byte(0x80 | (c>>6)&0x3f))
			b.WriteByte(byte(0x80 | c&0x3f))
			continue
		}
		b.WriteRune(rune(c))
	}
	return b.String()
}

// quoteUnits writes a string literal as JSON.stringify does (well-formed JSON.stringify: lone surrogates escaped).
// With units nil, s (valid UTF-8) is the string.
func quoteUnits(units []uint16, s string) string {
	if units == nil {
		simple := true
		for i := 0; i < len(s); i++ {
			if c := s[i]; c < 0x20 || c == '"' || c == '\\' {
				simple = false
				break
			}
		}
		if simple {
			return `"` + s + `"`
		}
		units = toUnits(s)
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(units); i++ {
		c := units[i]
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == 8:
			b.WriteString(`\b`)
		case c == 12:
			b.WriteString(`\f`)
		case c == 10:
			b.WriteString(`\n`)
		case c == 13:
			b.WriteString(`\r`)
		case c == 9:
			b.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(&b, `\u%04x`, c)
		case c >= 0xd800 && c < 0xdc00 && i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] < 0xe000:
			b.WriteRune(utf16.DecodeRune(rune(c), rune(units[i+1])))
			i++
		case c >= 0xd800 && c < 0xe000:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			b.WriteRune(rune(c))
		}
	}
	b.WriteByte('"')
	return b.String()
}

func quote(s string) string {
	if utf8.ValidString(s) {
		return quoteUnits(nil, s)
	}
	return quoteUnits(toUnits(s), "")
}

// Quote is JSON.stringify of a string.
func Quote(s string) string { return quote(s) }

// Stringify is JSON.stringify(v) with no spacing.
func Stringify(v *Value) string {
	var b strings.Builder
	write(&b, v)
	return b.String()
}

func write(b *strings.Builder, v *Value) {
	switch v.K {
	case Null:
		b.WriteString("null")
	case Bool:
		if v.B {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case Num:
		if math.IsNaN(v.N) || math.IsInf(v.N, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(NumberString(v.N))
		}
	case Raw:
		b.WriteString(v.S)
	case Str:
		b.WriteString(v.lit)
	case Arr:
		b.WriteByte('[')
		for i, x := range v.A {
			if i > 0 {
				b.WriteByte(',')
			}
			write(b, x)
		}
		b.WriteByte(']')
	case Obj:
		b.WriteByte('{')
		for i, k := range v.O.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(quote(k))
			b.WriteByte(':')
			write(b, v.O.m[k])
		}
		b.WriteByte('}')
	}
}
