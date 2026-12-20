// Package wbsign runs the title's save signer. Upstream (jsgen.py of github.com/0x000NULL/gta6-save-editor, MIT)
// compiles the game's x86-64 signing routine into one JavaScript switch over instruction addresses that runs over a
// snapshot of the game's memory pages; that generated script is game-derived and ships only inside the author's
// published page. This package carries none of it: it reads that script from the data folder `gta6save prepare`
// made, parses its case bodies (the small JavaScript subset jsgen.py emits) and compiles them into Go closures with
// JavaScript's number semantics, then runs them exactly as the page does.
package wbsign

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

type expr func(*VM) float64
type stmt func(*VM) bool // true: jump (pc was set, `continue`)

type tokKind uint8

const (
	tNum tokKind = iota
	tIdent
	tPunct
	tStr
	tEOF
)

type token struct {
	k tokKind
	s string
	f float64
}

func lex(src string) ([]token, error) {
	var out []token
	i := 0
	puncts := []string{">>>=", ">>>", "===", "!==", "<<", ">>", "<=", ">=", "&&", "||", "(", ")", "{", "}", "[", "]", ";", ",", "?", ":", "=", "+", "-", "*", "/", "%", "&", "|", "^", "!", "~", "<", ">"}
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9':
			j := i
			if c == '0' && i+1 < len(src) && (src[i+1] == 'x' || src[i+1] == 'X') {
				j = i + 2
				for j < len(src) && strings.IndexByte("0123456789abcdefABCDEF", src[j]) >= 0 {
					j++
				}
				v, err := strconv.ParseUint(src[i+2:j], 16, 64)
				if err != nil {
					return nil, fmt.Errorf("bad hex literal %q", src[i:j])
				}
				out = append(out, token{k: tNum, f: float64(v), s: src[i:j]})
			} else {
				for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.' || src[j] == 'e' || src[j] == 'E') {
					j++
				}
				v, err := strconv.ParseFloat(src[i:j], 64)
				if err != nil {
					return nil, fmt.Errorf("bad number %q", src[i:j])
				}
				out = append(out, token{k: tNum, f: v, s: src[i:j]})
			}
			i = j
		case c == '_' || c == '$' || (c|0x20 >= 'a' && c|0x20 <= 'z'):
			j := i
			for j < len(src) && (src[j] == '_' || src[j] == '$' || src[j] == '.' || (src[j]|0x20 >= 'a' && src[j]|0x20 <= 'z') || (src[j] >= '0' && src[j] <= '9')) {
				j++
			}
			out = append(out, token{k: tIdent, s: src[i:j]})
			i = j
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(src) && src[j] != c {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(src) {
				return nil, fmt.Errorf("unterminated string")
			}
			out = append(out, token{k: tStr, s: src[i+1 : j]})
			i = j + 1
		default:
			ok := false
			for _, p := range puncts {
				if strings.HasPrefix(src[i:], p) {
					out = append(out, token{k: tPunct, s: p})
					i += len(p)
					ok = true
					break
				}
			}
			if !ok {
				return nil, fmt.Errorf("unexpected %q", c)
			}
		}
	}
	return append(out, token{k: tEOF}), nil
}

type cparser struct {
	t []token
	i int
}

func (p *cparser) peek() token { return p.t[p.i] }
func (p *cparser) next() token { t := p.t[p.i]; p.i++; return t }
func (p *cparser) is(s string) bool {
	t := p.t[p.i]
	return (t.k == tPunct || t.k == tIdent) && t.s == s
}
func (p *cparser) expect(s string) error {
	if !p.is(s) {
		return fmt.Errorf("expected %q, got %q", s, p.peek().s)
	}
	p.i++
	return nil
}

// variables the generated code uses
var locals = map[string]int{"a": 0, "b": 1, "c": 2, "d": 3, "x": 4, "y": 5, "r": 6, "n": 7, "lo": 8, "hi": 9, "cf": 10, "zf": 11, "sf": 12, "of": 13, "TL": 14, "TH": 15}

const vPC = 16

func truthy(f float64) bool { return f != 0 && !math.IsNaN(f) }
func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// statements of one case body (or the inside of an if block) up to `}` or the end
func (p *cparser) stmts(end string) ([]stmt, error) {
	var out []stmt
	for {
		if p.peek().k == tEOF || (end != "" && p.is(end)) {
			return out, nil
		}
		s, err := p.stmt()
		if err != nil {
			return nil, err
		}
		if s != nil {
			out = append(out, s)
		}
	}
}

func seq(ss []stmt) stmt {
	switch len(ss) {
	case 0:
		return func(*VM) bool { return false }
	case 1:
		return ss[0]
	}
	return func(vm *VM) bool {
		for _, s := range ss {
			if s(vm) {
				return true
			}
		}
		return false
	}
}

func (p *cparser) stmt() (stmt, error) {
	t := p.peek()
	if t.k == tPunct && t.s == ";" {
		p.i++
		return nil, nil
	}
	if t.k != tIdent {
		return nil, fmt.Errorf("unexpected %q at the start of a statement", t.s)
	}
	switch t.s {
	case "if":
		p.i++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		c, err := p.expr()
		if err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		if err := p.expect("{"); err != nil {
			return nil, err
		}
		body, err := p.stmts("}")
		if err != nil {
			return nil, err
		}
		if err := p.expect("}"); err != nil {
			return nil, err
		}
		b := seq(body)
		return func(vm *VM) bool {
			if truthy(c(vm)) {
				return b(vm)
			}
			return false
		}, nil
	case "continue":
		p.i++
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		return func(*VM) bool { return true }, nil
	case "throw":
		p.i++
		if err := p.expect("new"); err != nil {
			return nil, err
		}
		if err := p.expect("Error"); err != nil {
			return nil, err
		}
		if err := p.expect("("); err != nil {
			return nil, err
		}
		m := p.next()
		if m.k != tStr {
			return nil, fmt.Errorf("throw without a message")
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		msg := m.s
		return func(*VM) bool { panic(fmt.Errorf("signer: %s", msg)) }, nil
	}
	// assignment or call
	if p.t[p.i+1].k == tPunct && p.t[p.i+1].s == "(" {
		e, err := p.call()
		if err != nil {
			return nil, err
		}
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		return func(vm *VM) bool { e(vm); return false }, nil
	}
	name := p.next().s
	reg := -1
	if name == "R" {
		if err := p.expect("["); err != nil {
			return nil, err
		}
		k := p.next()
		if k.k != tNum {
			return nil, fmt.Errorf("R index is not a number")
		}
		reg = int(k.f)
		if err := p.expect("]"); err != nil {
			return nil, err
		}
		if reg < 0 || reg >= 32 {
			return nil, fmt.Errorf("R[%d] out of range", reg)
		}
	}
	op := p.next()
	if op.k != tPunct || (op.s != "=" && op.s != ">>>=") {
		return nil, fmt.Errorf("expected an assignment after %s, got %q", name, op.s)
	}
	v, err := p.expr()
	if err != nil {
		return nil, err
	}
	if err := p.expect(";"); err != nil {
		return nil, err
	}
	if reg >= 0 {
		if op.s != "=" {
			return nil, fmt.Errorf("R[%d] %s", reg, op.s)
		}
		return func(vm *VM) bool { vm.R[reg] = jsonx.ToUint32(v(vm)); return false }, nil
	}
	var slot int
	if name == "pc" {
		slot = vPC
	} else if s, ok := locals[name]; ok {
		slot = s
	} else {
		return nil, fmt.Errorf("assignment to unknown variable %s", name)
	}
	if op.s == ">>>=" {
		return func(vm *VM) bool {
			vm.L[slot] = float64(jsonx.ToUint32(vm.L[slot]) >> (jsonx.ToUint32(v(vm)) & 31))
			return false
		}, nil
	}
	return func(vm *VM) bool { vm.L[slot] = v(vm); return false }, nil
}

func (p *cparser) expr() (expr, error) { return p.ternary() }

func (p *cparser) ternary() (expr, error) {
	c, err := p.binary(0)
	if err != nil {
		return nil, err
	}
	if !p.is("?") {
		return c, nil
	}
	p.i++
	a, err := p.ternary()
	if err != nil {
		return nil, err
	}
	if err := p.expect(":"); err != nil {
		return nil, err
	}
	b, err := p.ternary()
	if err != nil {
		return nil, err
	}
	return func(vm *VM) float64 {
		if truthy(c(vm)) {
			return a(vm)
		}
		return b(vm)
	}, nil
}

var levels = [][]string{{"||"}, {"&&"}, {"|"}, {"^"}, {"&"}, {"===", "!=="}, {"<", ">", "<=", ">="}, {"<<", ">>", ">>>"}, {"+", "-"}, {"*", "/", "%"}}

func (p *cparser) binary(level int) (expr, error) {
	if level == len(levels) {
		return p.unary()
	}
	l, err := p.binary(level + 1)
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.k != tPunct {
			return l, nil
		}
		found := false
		for _, o := range levels[level] {
			if t.s == o {
				found = true
			}
		}
		if !found {
			return l, nil
		}
		p.i++
		r, err := p.binary(level + 1)
		if err != nil {
			return nil, err
		}
		l = binop(t.s, l, r)
	}
}

func binop(op string, l, r expr) expr {
	switch op {
	case "||":
		return func(vm *VM) float64 {
			if a := l(vm); truthy(a) {
				return a
			}
			return r(vm)
		}
	case "&&":
		return func(vm *VM) float64 {
			if a := l(vm); !truthy(a) {
				return a
			}
			return r(vm)
		}
	case "|":
		return func(vm *VM) float64 { return float64(jsonx.ToInt32(l(vm)) | jsonx.ToInt32(r(vm))) }
	case "^":
		return func(vm *VM) float64 { return float64(jsonx.ToInt32(l(vm)) ^ jsonx.ToInt32(r(vm))) }
	case "&":
		return func(vm *VM) float64 { return float64(jsonx.ToInt32(l(vm)) & jsonx.ToInt32(r(vm))) }
	case "===":
		return func(vm *VM) float64 { return b2f(l(vm) == r(vm)) }
	case "!==":
		return func(vm *VM) float64 { return b2f(l(vm) != r(vm)) }
	case "<":
		return func(vm *VM) float64 { return b2f(l(vm) < r(vm)) }
	case ">":
		return func(vm *VM) float64 { return b2f(l(vm) > r(vm)) }
	case "<=":
		return func(vm *VM) float64 { return b2f(l(vm) <= r(vm)) }
	case ">=":
		return func(vm *VM) float64 { return b2f(l(vm) >= r(vm)) }
	case "<<":
		return func(vm *VM) float64 { return float64(jsonx.ToInt32(l(vm)) << (jsonx.ToUint32(r(vm)) & 31)) }
	case ">>":
		return func(vm *VM) float64 { return float64(jsonx.ToInt32(l(vm)) >> (jsonx.ToUint32(r(vm)) & 31)) }
	case ">>>":
		return func(vm *VM) float64 { return float64(jsonx.ToUint32(l(vm)) >> (jsonx.ToUint32(r(vm)) & 31)) }
	case "+":
		return func(vm *VM) float64 { return l(vm) + r(vm) }
	case "-":
		return func(vm *VM) float64 { return l(vm) - r(vm) }
	case "*":
		return func(vm *VM) float64 { return l(vm) * r(vm) }
	case "/":
		return func(vm *VM) float64 { return l(vm) / r(vm) }
	case "%":
		return func(vm *VM) float64 { return math.Mod(l(vm), r(vm)) }
	}
	panic("unknown operator " + op)
}

func (p *cparser) unary() (expr, error) {
	t := p.peek()
	if t.k == tPunct {
		switch t.s {
		case "!", "-", "~", "+":
			p.i++
			e, err := p.unary()
			if err != nil {
				return nil, err
			}
			switch t.s {
			case "!":
				return func(vm *VM) float64 { return b2f(!truthy(e(vm))) }, nil
			case "-":
				return func(vm *VM) float64 { return -e(vm) }, nil
			case "~":
				return func(vm *VM) float64 { return float64(^jsonx.ToInt32(e(vm))) }, nil
			}
			return e, nil
		}
	}
	return p.primary()
}

func (p *cparser) primary() (expr, error) {
	t := p.peek()
	switch t.k {
	case tNum:
		p.i++
		v := t.f
		return func(*VM) float64 { return v }, nil
	case tPunct:
		if t.s == "(" {
			p.i++
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			if err := p.expect(")"); err != nil {
				return nil, err
			}
			return e, nil
		}
	case tIdent:
		if p.t[p.i+1].k == tPunct && p.t[p.i+1].s == "(" {
			return p.call()
		}
		p.i++
		switch t.s {
		case "true":
			return func(*VM) float64 { return 1 }, nil
		case "false":
			return func(*VM) float64 { return 0 }, nil
		case "R":
			if err := p.expect("["); err != nil {
				return nil, err
			}
			k := p.next()
			if k.k != tNum || k.f < 0 || k.f >= 32 {
				return nil, fmt.Errorf("bad R index")
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			reg := int(k.f)
			return func(vm *VM) float64 { return float64(vm.R[reg]) }, nil
		case "pc":
			return func(vm *VM) float64 { return vm.L[vPC] }, nil
		}
		if s, ok := locals[t.s]; ok {
			return func(vm *VM) float64 { return vm.L[s] }, nil
		}
		return nil, fmt.Errorf("unknown name %s", t.s)
	}
	return nil, fmt.Errorf("unexpected %q", t.s)
}

// the helper functions of the generated script (their bodies are the jsgen.py template, implemented in mem.go)
var arity = map[string]int{"rd8": 1, "rd16": 1, "rd32": 1, "rd64": 1, "wr8": 2, "wr16": 2, "wr32": 2, "wr64": 3, "push64": 1, "push64v": 2,
	"pop64": 0, "shl64": 3, "shr64": 3, "rol64": 3, "ror64": 3, "mul64": 4, "vzu": 0, "vld": 3, "vst": 3, "vcp": 3, "vxor": 4, "vxorm": 4,
	"memset": 0, "Math.floor": 1, "Math.pow": 2, "Math.imul": 2}

func (p *cparser) call() (expr, error) {
	name := p.next().s
	n, ok := arity[name]
	if !ok {
		return nil, fmt.Errorf("unknown function %s", name)
	}
	if err := p.expect("("); err != nil {
		return nil, err
	}
	var args []expr
	for !p.is(")") {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		args = append(args, e)
		if p.is(",") {
			p.i++
		}
	}
	p.i++
	if len(args) != n {
		return nil, fmt.Errorf("%s takes %d arguments, got %d", name, n, len(args))
	}
	a := func(i int) expr { return args[i] }
	switch name {
	case "rd8":
		x := a(0)
		return func(vm *VM) float64 { return float64(vm.rd8(x(vm))) }, nil
	case "rd16":
		x := a(0)
		return func(vm *VM) float64 { return float64(vm.rd16(x(vm))) }, nil
	case "rd32":
		x := a(0)
		return func(vm *VM) float64 { return float64(vm.rd32(x(vm))) }, nil
	case "rd64":
		x := a(0)
		return func(vm *VM) float64 { vm.rd64(x(vm)); return 0 }, nil
	case "wr8":
		x, v := a(0), a(1)
		return func(vm *VM) float64 { ad := x(vm); vm.wr8(ad, byte(jsonx.ToUint32(v(vm)))); return 0 }, nil
	case "wr16":
		x, v := a(0), a(1)
		return func(vm *VM) float64 { ad := x(vm); vm.wr16(ad, jsonx.ToUint32(v(vm))); return 0 }, nil
	case "wr32":
		x, v := a(0), a(1)
		return func(vm *VM) float64 { ad := x(vm); vm.wr32(ad, jsonx.ToUint32(v(vm))); return 0 }, nil
	case "wr64":
		x, lo, hi := a(0), a(1), a(2)
		return func(vm *VM) float64 {
			ad := x(vm)
			l, h := jsonx.ToUint32(lo(vm)), jsonx.ToUint32(hi(vm))
			vm.wr32(ad, l)
			vm.wr32(ad+4, h)
			return 0
		}, nil
	case "push64":
		x := a(0)
		return func(vm *VM) float64 { vm.push64(x(vm)); return 0 }, nil
	case "push64v":
		lo, hi := a(0), a(1)
		return func(vm *VM) float64 { l := lo(vm); vm.push64v(l, hi(vm)); return 0 }, nil
	case "pop64":
		return func(vm *VM) float64 { return vm.pop64() }, nil
	case "shl64", "shr64", "rol64", "ror64":
		f := map[string]func(*VM, uint32, uint32, uint32){"shl64": (*VM).shl64, "shr64": (*VM).shr64, "rol64": (*VM).rol64, "ror64": (*VM).ror64}[name]
		x, y, z := a(0), a(1), a(2)
		return func(vm *VM) float64 {
			av := x(vm)
			bv := y(vm)
			f(vm, jsonx.ToUint32(av), jsonx.ToUint32(bv), jsonx.ToUint32(z(vm)))
			return 0
		}, nil
	case "mul64":
		w, x, y, z := a(0), a(1), a(2), a(3)
		return func(vm *VM) float64 {
			av, bv, cv := w(vm), x(vm), y(vm)
			dv := z(vm)
			p := (uint64(jsonx.ToUint32(bv))<<32 | uint64(jsonx.ToUint32(av))) * (uint64(jsonx.ToUint32(dv))<<32 | uint64(jsonx.ToUint32(cv)))
			vm.L[14], vm.L[15] = float64(uint32(p)), float64(uint32(p>>32))
			return 0
		}, nil
	case "vzu":
		return func(vm *VM) float64 {
			for i := range vm.V {
				clear(vm.V[i][16:])
			}
			return 0
		}, nil
	case "vld":
		r, x, n := a(0), a(1), a(2)
		return func(vm *VM) float64 { rv := int(r(vm)); ad := x(vm); vm.vld(rv, ad, int(n(vm))); return 0 }, nil
	case "vst":
		x, r, n := a(0), a(1), a(2)
		return func(vm *VM) float64 { ad := x(vm); rv := int(r(vm)); vm.vst(ad, rv, int(n(vm))); return 0 }, nil
	case "vcp":
		d, s, n := a(0), a(1), a(2)
		return func(vm *VM) float64 {
			dv, sv, nv := int(d(vm)), int(s(vm)), int(n(vm))
			var t [32]byte
			copy(t[:nv], vm.V[sv][:nv])
			vm.V[dv] = t
			return 0
		}, nil
	case "vxor":
		d, x, y, n := a(0), a(1), a(2), a(3)
		return func(vm *VM) float64 {
			dv, xv, yv, nv := int(d(vm)), int(x(vm)), int(y(vm)), int(n(vm))
			var t [32]byte
			for i := 0; i < nv; i++ {
				t[i] = vm.V[xv][i] ^ vm.V[yv][i]
			}
			vm.V[dv] = t
			return 0
		}, nil
	case "vxorm":
		d, x, ad, n := a(0), a(1), a(2), a(3)
		return func(vm *VM) float64 {
			dv, xv := int(d(vm)), int(x(vm))
			av := ad(vm)
			nv := int(n(vm))
			var t [32]byte
			for i := 0; i < nv; i++ {
				t[i] = vm.V[xv][i] ^ vm.rd8(av+float64(i))
			}
			vm.V[dv] = t
			return 0
		}, nil
	case "memset":
		return func(vm *VM) float64 { vm.memset(); return 0 }, nil
	case "Math.floor":
		x := a(0)
		return func(vm *VM) float64 { return math.Floor(x(vm)) }, nil
	case "Math.pow":
		x, y := a(0), a(1)
		return func(vm *VM) float64 { b := x(vm); return math.Pow(b, y(vm)) }, nil
	case "Math.imul":
		x, y := a(0), a(1)
		return func(vm *VM) float64 { u := jsonx.ToUint32(x(vm)); return float64(int32(u * jsonx.ToUint32(y(vm)))) }, nil
	}
	return nil, fmt.Errorf("unknown function %s", name)
}
