package wbsign

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
)

const pageCount = 0x8000

// VM is the machine state of one run, as the generated script keeps it.
type VM struct {
	R [32]uint32   // 64-bit registers as uint32 pairs
	L [17]float64  // a b c d x y r n lo hi cf zf sf of TL TH pc
	V [16][32]byte // vector registers
	P [][]byte     // memory pages from the image base
	s *Signer
}

const two32 = 4294967296

func (vm *VM) page(a float64) ([]byte, int) {
	o := a - vm.s.base
	if o < 0 || o >= 0x8000000 || o != math.Trunc(o) {
		panic(fmt.Errorf("signer: unmapped %x", int64(a)))
	}
	io := int64(o)
	p := vm.P[io>>12]
	if p == nil {
		panic(fmt.Errorf("signer: unmapped %x", int64(a)))
	}
	return p, int(io & 4095)
}

func (vm *VM) rd8(a float64) byte { p, o := vm.page(a); return p[o] }
func (vm *VM) rd16(a float64) uint32 {
	return uint32(vm.rd8(a)) | uint32(vm.rd8(a+1))<<8
}
func (vm *VM) rd32(a float64) uint32 {
	p, o := vm.page(a)
	if o <= 4092 {
		return binary.LittleEndian.Uint32(p[o:])
	}
	return vm.rd16(a) | vm.rd16(a+2)<<16
}
func (vm *VM) rd64(a float64) {
	lo := vm.rd32(a)
	hi := vm.rd32(a + 4)
	vm.L[14], vm.L[15] = float64(lo), float64(hi)
}
func (vm *VM) wr8(a float64, v byte) { p, o := vm.page(a); p[o] = v }
func (vm *VM) wr16(a float64, v uint32) {
	vm.wr8(a, byte(v))
	vm.wr8(a+1, byte(v>>8))
}
func (vm *VM) wr32(a float64, v uint32) {
	p, o := vm.page(a)
	if o <= 4092 {
		binary.LittleEndian.PutUint32(p[o:], v)
		return
	}
	vm.wr16(a, v&65535)
	vm.wr16(a+2, v>>16)
}

func (vm *VM) sp() float64 { return float64(vm.R[9])*two32 + float64(vm.R[8]) }
func (vm *VM) setsp(x float64) {
	vm.R[8] = jsonx.ToUint32(x)
	vm.R[9] = jsonx.ToUint32(math.Floor(x / two32))
}
func (vm *VM) push64v(lo, hi float64) {
	s := vm.sp() - 8
	vm.setsp(s)
	vm.wr32(s, jsonx.ToUint32(lo))
	vm.wr32(s+4, jsonx.ToUint32(hi))
}
func (vm *VM) push64(x float64) {
	vm.push64v(float64(jsonx.ToUint32(x)), float64(jsonx.ToUint32(math.Floor(x/two32))))
}
func (vm *VM) pop64() float64 {
	s := vm.sp()
	vm.rd64(s)
	vm.setsp(s + 8)
	return vm.L[15]*two32 + vm.L[14]
}

// 64-bit shifts on (lo, hi) pairs, results in TL/TH; JavaScript shift counts are taken mod 32.
func (vm *VM) shl64(a, b, n uint32) {
	switch {
	case n >= 32:
		vm.L[15], vm.L[14] = float64(a<<((n-32)&31)), 0
	case n != 0:
		vm.L[15], vm.L[14] = float64(b<<n|a>>((32-n)&31)), float64(a<<n)
	default:
		vm.L[14], vm.L[15] = float64(a), float64(b)
	}
}
func (vm *VM) shr64(a, b, n uint32) {
	switch {
	case n >= 32:
		vm.L[14], vm.L[15] = float64(b>>((n-32)&31)), 0
	case n != 0:
		vm.L[14], vm.L[15] = float64(a>>n|b<<((32-n)&31)), float64(b>>n)
	default:
		vm.L[14], vm.L[15] = float64(a), float64(b)
	}
}
func (vm *VM) rol64(a, b, n uint32) {
	vm.shl64(a, b, n)
	l, h := jsonx.ToUint32(vm.L[14]), jsonx.ToUint32(vm.L[15])
	vm.shr64(a, b, 64-n)
	vm.L[14], vm.L[15] = float64(jsonx.ToUint32(vm.L[14])|l), float64(jsonx.ToUint32(vm.L[15])|h)
}
func (vm *VM) ror64(a, b, n uint32) {
	vm.shr64(a, b, n)
	l, h := jsonx.ToUint32(vm.L[14]), jsonx.ToUint32(vm.L[15])
	vm.shl64(a, b, 64-n)
	vm.L[14], vm.L[15] = float64(jsonx.ToUint32(vm.L[14])|l), float64(jsonx.ToUint32(vm.L[15])|h)
}

func (vm *VM) vld(r int, a float64, n int) {
	var t [32]byte
	for i := 0; i < n; i++ {
		t[i] = vm.rd8(a + float64(i))
	}
	vm.V[r] = t
}
func (vm *VM) vst(a float64, r int, n int) {
	for i := 0; i < n; i++ {
		vm.wr8(a+float64(i), vm.V[r][i])
	}
}
func (vm *VM) memset() {
	d := float64(vm.R[3])*two32 + float64(vm.R[2])
	v := byte(vm.R[4])
	n := float64(vm.R[17])*two32 + float64(vm.R[16])
	for i := float64(0); i < n; i++ {
		vm.wr8(d+i, v)
	}
	vm.R[0], vm.R[1] = vm.R[2], vm.R[3]
}

// Signer is the compiled signer with its memory snapshot.
type Signer struct {
	base, ctx, out, stk float64
	entry               int64
	ok                  uint32
	pages               map[int][]byte
	initCtx             []byte
	h0                  [8]uint32
	cases               []stmt
	at                  map[int64]int
}

var (
	reConst = regexp.MustCompile(`const B = (0x[0-9a-fA-F]+), CTX = B \+ (0x[0-9a-fA-F]+), OUT = B \+ (0x[0-9a-fA-F]+), STK = B \+ (0x[0-9a-fA-F]+);`)
	reRun   = regexp.MustCompile(`const rc = run\((0x[0-9a-fA-F]+|\d+), CTX, OUT\) >>> 0;\s*if \(rc !== (0x[0-9a-fA-F]+|\d+)\)`)
	reCase  = regexp.MustCompile(`^case (-?\d+):`)
)

func num(s string) (float64, error) {
	if strings.HasPrefix(s, "0x") {
		v, err := strconv.ParseUint(s[2:], 16, 64)
		return float64(v), err
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return float64(v), err
}

func lineValue(src, name string) (string, error) {
	k := "\nconst " + name + " = "
	i := strings.Index(src, k)
	if i < 0 {
		return "", fmt.Errorf("the signer script has no %s", name)
	}
	i += len(k)
	j := strings.IndexByte(src[i:], '\n')
	if j < 0 {
		return "", fmt.Errorf("the signer script's %s is cut off", name)
	}
	v := strings.TrimSpace(src[i : i+j])
	return strings.TrimSuffix(v, ";"), nil
}

// Load compiles the signer script (the first script of the upstream page, WBSIGN) that `prepare` saved.
func Load(src string) (*Signer, error) {
	s := &Signer{pages: map[int][]byte{}, at: map[int64]int{}}
	m := reConst.FindStringSubmatch(src)
	if m == nil {
		return nil, errors.New("the signer script has no memory layout line: is this the page's WBSIGN script?")
	}
	vals := make([]float64, 4)
	for i := range vals {
		v, err := num(m[i+1])
		if err != nil {
			return nil, err
		}
		vals[i] = v
	}
	s.base, s.ctx, s.out, s.stk = vals[0], vals[0]+vals[1], vals[0]+vals[2], vals[0]+vals[3]
	m = reRun.FindStringSubmatch(src)
	if m == nil {
		return nil, errors.New("the signer script has no entry point")
	}
	e, err := num(m[1])
	if err != nil {
		return nil, err
	}
	okv, err := num(m[2])
	if err != nil {
		return nil, err
	}
	s.entry, s.ok = int64(e), uint32(okv)
	// pages
	pv, err := lineValue(src, "PAGES")
	if err != nil {
		return nil, err
	}
	var pages [][2]json.RawMessage
	if err := json.Unmarshal([]byte(pv), &pages); err != nil {
		return nil, fmt.Errorf("the signer's pages: %w", err)
	}
	for _, p := range pages {
		var rva uint64
		var data string
		if err := json.Unmarshal(p[0], &rva); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(p[1], &data); err != nil {
			return nil, err
		}
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return nil, err
		}
		if len(b) < 4096 {
			b = append(b, make([]byte, 4096-len(b))...)
		}
		s.pages[int(uint32(rva)>>12)] = b
	}
	iv, err := lineValue(src, "INIT_CTX")
	if err != nil {
		return nil, err
	}
	if s.initCtx, err = base64.StdEncoding.DecodeString(strings.Trim(iv, `'"`)); err != nil {
		return nil, err
	}
	hv, err := lineValue(src, "H0")
	if err != nil {
		return nil, err
	}
	var h0 []uint32
	if err := json.Unmarshal([]byte(hv), &h0); err != nil || len(h0) != 8 {
		return nil, errors.New("the signer's H0 is not 8 words")
	}
	copy(s.h0[:], h0)
	// the cases
	a := strings.Index(src, "switch (pc) {")
	b := strings.Index(src, "default: throw new Error('no code at")
	if a < 0 || b < a {
		return nil, errors.New("the signer script has no instruction switch")
	}
	for _, f := range []string{"function rd32(a)", "function push64v(lo, hi)", "function shl64(a, b, n)", "function mul64(a, b, c, d)", "function vxorm(d, x, a, n)", "function memset()", "if (pc === -B) return R[0];"} {
		if !strings.Contains(src, f) {
			return nil, fmt.Errorf("the signer script was made by another generator (no %q)", f)
		}
	}
	for _, line := range strings.Split(src[a+len("switch (pc) {"):b], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cm := reCase.FindStringSubmatch(line)
		if cm == nil {
			return nil, fmt.Errorf("unexpected line in the signer switch: %.60s", line)
		}
		pc, _ := strconv.ParseInt(cm[1], 10, 64)
		toks, err := lex(line[len(cm[0]):])
		if err != nil {
			return nil, fmt.Errorf("case %#x: %w", pc, err)
		}
		p := &cparser{t: toks}
		body, err := p.stmts("")
		if err != nil {
			return nil, fmt.Errorf("case %#x: %w", pc, err)
		}
		if _, dup := s.at[pc]; dup {
			return nil, fmt.Errorf("case %#x twice", pc)
		}
		s.at[pc] = len(s.cases)
		s.cases = append(s.cases, seq(body))
	}
	if len(s.cases) == 0 {
		return nil, errors.New("the signer switch is empty")
	}
	if _, ok := s.at[s.entry]; !ok {
		return nil, errors.New("the signer's entry point has no code")
	}
	return s, nil
}

func (s *Signer) fresh() *VM {
	vm := &VM{s: s, P: make([][]byte, pageCount)}
	for pg, u := range s.pages {
		if pg >= 0 && pg < pageCount {
			vm.P[pg] = append([]byte(nil), u...)
		}
	}
	for pg := int(s.ctx-s.base) >> 12; pg < int(s.ctx-s.base)>>12+2; pg++ {
		vm.P[pg] = make([]byte, 4096)
	}
	for pg := int(s.stk-s.base-0x40000) >> 12; pg < int(s.stk-s.base)>>12+4; pg++ {
		vm.P[pg] = make([]byte, 4096)
	}
	return vm
}

func (s *Signer) run(vm *VM, entry int64, rcx, rdx float64) (rc uint32, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	vm.setsp(s.stk - 0x1000)
	vm.push64(0)
	vm.R[2], vm.R[3] = jsonx.ToUint32(rcx), uint32(math.Floor(rcx/two32))
	vm.R[4], vm.R[5] = jsonx.ToUint32(rdx), uint32(math.Floor(rdx/two32))
	vm.L[vPC] = float64(entry)
	stop := -s.base
	for {
		pc := vm.L[vPC]
		if pc == stop {
			return vm.R[0], nil
		}
		k, ok := s.at[int64(pc)]
		if !ok || pc != math.Trunc(pc) {
			return 0, fmt.Errorf("signer: no code at %x", int64(pc))
		}
		for {
			if s.cases[k](vm) {
				break
			}
			k++ // falls through into the next case
			if k == len(s.cases) {
				return 0, fmt.Errorf("signer: no code at %x", int64(vm.L[vPC]))
			}
		}
	}
}

// Context builds the signer context as the title's update leaves it (upstream context()).
func (s *Signer) Context(msg []byte) []byte {
	c := append([]byte(nil), s.initCtx...)
	if len(msg) == 0 {
		return c
	}
	h := s.h0
	full := len(msg) - len(msg)%64
	for o := 0; o < full; o += 64 {
		h = compress(h, msg[o:o+64])
	}
	binary.LittleEndian.PutUint32(c[0:], uint32(64+full))
	binary.LittleEndian.PutUint32(c[4:], 0)
	c[0x1a8] = 1
	copy(c[0x1a9:], msg[full:])
	binary.LittleEndian.PutUint32(c[0x1f0:], uint32(len(msg)-full))
	binary.LittleEndian.PutUint32(c[0x1f4:], 0)
	for i, v := range h {
		binary.LittleEndian.PutUint32(c[0x1f8+4*i:], v)
	}
	return c
}

// Sign returns the 32-byte tag of msg (a story blob 0 without its tag).
func (s *Signer) Sign(msg []byte) ([]byte, error) {
	vm := s.fresh()
	c := s.Context(msg)
	for i, b := range c {
		vm.wr8(s.ctx+float64(i), b)
	}
	rc, err := s.run(vm, s.entry, s.ctx, s.out)
	if err != nil {
		return nil, err
	}
	if rc != s.ok {
		return nil, fmt.Errorf("signer failed %x", rc)
	}
	out := make([]byte, 32)
	for i := range out {
		out[i] = vm.rd8(s.out + float64(i))
	}
	return out, nil
}

// Cases is the number of compiled instructions.
func (s *Signer) Cases() int { return len(s.cases) }

var k256 = [64]uint32{0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5, 0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174, 0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da, 0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967, 0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85, 0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070, 0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3, 0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2}

func rr(x uint32, k uint) uint32 { return x>>k | x<<(32-k) }

// compress is one SHA-256 compression of a 64-byte block.
func compress(h [8]uint32, m []byte) [8]uint32 {
	var w [64]uint32
	for i := 0; i < 16; i++ {
		w[i] = binary.BigEndian.Uint32(m[4*i:])
	}
	for i := 16; i < 64; i++ {
		s0 := rr(w[i-15], 7) ^ rr(w[i-15], 18) ^ w[i-15]>>3
		s1 := rr(w[i-2], 17) ^ rr(w[i-2], 19) ^ w[i-2]>>10
		w[i] = w[i-16] + s0 + w[i-7] + s1
	}
	a, b, c, d, e, f, g, hh := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7]
	for i := 0; i < 64; i++ {
		t1 := hh + (rr(e, 6) ^ rr(e, 11) ^ rr(e, 25)) + (e&f ^ ^e&g) + k256[i] + w[i]
		t2 := (rr(a, 2) ^ rr(a, 13) ^ rr(a, 22)) + (a&b ^ a&c ^ b&c)
		hh, g, f, e, d, c, b, a = g, f, e, d+t1, c, b, a, t1+t2
	}
	return [8]uint32{a + h[0], b + h[1], c + h[2], d + h[3], e + h[4], f + h[5], g + h[6], hh + h[7]}
}
