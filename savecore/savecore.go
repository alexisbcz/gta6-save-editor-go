// Package savecore reads and writes the story, player and settings save containers of the title's Xbox build as the
// VIctory, larp and VODKA layers store them (blob 0 "Save Game Data", blob 1 "Save Game Header"). Story saves: an
// ASAV header (0x170 bytes), then white-box AES-256-CTR(PKCS#7(LZ4(JSAV index + JSON))) and a 32-byte tag. Player
// and settings saves: an ASAV header and a plain payload.
//
// Ported from savecore.tmpl.js of github.com/0x000NULL/gta6-save-editor (MIT, Ethan Aldrich). The white-box tables
// and the signer are the game's: they are not part of this package and are loaded at run time (see gamedata).
package savecore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf16"
)

func u32(u []byte, o int) uint32      { return binary.LittleEndian.Uint32(u[o:]) }
func put32(u []byte, o int, v uint32) { binary.LittleEndian.PutUint32(u[o:], v) }

// U32 reads a little-endian word.
func U32(u []byte, o int) uint32 { return u32(u, o) }

// Joaat is Jenkins one-at-a-time over u[a:b], each byte sign-extended as the title does, with a seed.
func Joaat(u []byte, seed uint32, a, b int) uint32 {
	h := seed
	for i := a; i < b; i++ {
		h += uint32(int32(int8(u[i])))
		h += h << 10
		h ^= h >> 6
	}
	h += h << 3
	h ^= h >> 11
	return h + h<<15
}

// JoaatAll is Joaat over the whole slice with seed 0.
func JoaatAll(u []byte) uint32 { return Joaat(u, 0, 0, len(u)) }

// HeaderHash is the hash at blob 1 +0xC: chained over its own fields.
func HeaderHash(b1 []byte) uint32 {
	h := Joaat(b1, 0, 0x10, 0x18)
	for _, r := range [][2]int{{0x24, 0x124}, {0x18, 0x1c}, {0x1c, 0x20}, {0x20, 0x24}, {0x08, 0x0c}} {
		h = Joaat(b1, h, r[0], r[1])
	}
	return h
}

// AsavSum is the hash at blob 0 +0x160: over the 0x170-byte header with that field zeroed, seeded.
func AsavSum(b0 []byte) uint32 {
	h := append([]byte(nil), b0[:0x170]...)
	put32(h, 0x160, 0)
	return Joaat(h, 0x4bf672ed, 0, len(h))
}

// Signer makes the 32-byte tag over a story blob 0 without its tag.
type Signer interface {
	Sign(msg []byte) ([]byte, error)
}

// Codec holds the game's white-box AES tables (from the page the user prepared) and its signer.
type Codec struct {
	in     [16][]byte
	t      map[string]*[256]uint32
	ctx    []byte
	tr     [16]*[256]uint32
	Signer Signer
}

// AESData is the white-box data as the upstream page holds it: "in", "T" (16 tables of 256 words), "T_order", "ctx".
type AESData struct {
	In     []byte
	T      []byte
	TOrder []string
	Ctx    []byte
}

// NewCodec checks and indexes the white-box data.
func NewCodec(d AESData, s Signer) (*Codec, error) {
	if len(d.In) < 16*256 || len(d.TOrder) != 16 || len(d.T) < 1024*16 || len(d.Ctx) < 0x1101 {
		return nil, errors.New("the white-box AES data is incomplete")
	}
	c := &Codec{t: map[string]*[256]uint32{}, ctx: d.Ctx, Signer: s}
	for i := 0; i < 16; i++ {
		c.in[i] = d.In[256*i : 256*i+256]
	}
	for i, k := range d.TOrder {
		var tab [256]uint32
		for j := 0; j < 256; j++ {
			tab[j] = u32(d.T, 1024*i+4*j)
		}
		c.t[k] = &tab
	}
	for i, k := range []string{"7fe0", "93e0", "6be0", "a7e0", "a3e0", "8fe0", "7be0", "77e0", "9fe0", "73e0", "8be0", "87e0", "83e0", "6fe0", "9be0", "97e0"} {
		if c.t[k] == nil {
			return nil, fmt.Errorf("the white-box AES data has no table %s", k)
		}
		c.tr[i] = c.t[k]
	}
	return c, nil
}

// block is the white-box AES-256 block function.
func (c *Codec) block(x []byte) [16]byte {
	rk := func(i int) uint32 { return u32(c.ctx, 4*i) }
	w := func(i int) uint32 {
		return uint32(c.in[i][x[i]])<<24 | uint32(c.in[i+1][x[i+1]])<<16 | uint32(c.in[i+2][x[i+2]])<<8 | uint32(c.in[i+3][x[i+3]])
	}
	s0, s1, s2, s3 := w(0)^rk(0), w(4)^rk(1), w(8)^rk(2), w(12)^rk(3)
	t := c.tr
	for r := 1; r < 14; r++ {
		k := 4 * r
		n0 := t[0][(s1>>16)&255] ^ t[1][(s2>>8)&255] ^ t[2][s0>>24] ^ t[3][s3&255] ^ rk(k)
		n1 := t[4][(s3>>8)&255] ^ t[5][(s2>>16)&255] ^ t[6][s1>>24] ^ t[7][s0&255] ^ rk(k+1)
		n2 := t[8][(s3>>16)&255] ^ t[9][(s0>>8)&255] ^ t[10][s2>>24] ^ t[11][s1&255] ^ rk(k+2)
		n3 := t[12][(s1>>8)&255] ^ t[13][(s0>>16)&255] ^ t[14][s3>>24] ^ t[15][s2&255] ^ rk(k+3)
		s0, s1, s2, s3 = n0, n1, n2, n3
	}
	o := func(i int, v uint32) byte { return c.ctx[0xf0+0x100*i+int(v)] }
	return [16]byte{o(0, s0>>24), o(1, (s1>>16)&255), o(2, (s2>>8)&255), o(3, s3&255),
		o(4, s1>>24), o(5, (s2>>16)&255), o(6, (s3>>8)&255), o(7, s0&255),
		o(8, s2>>24), o(9, (s3>>16)&255), o(10, (s0>>8)&255), o(11, s1&255),
		o(12, s3>>24), o(13, (s0>>16)&255), o(14, (s1>>8)&255), o(15, s2&255)}
}

// CTR XORs the keystream into data in place (the same call encrypts and decrypts).
func (c *Codec) CTR(data []byte) []byte {
	ctr := append([]byte(nil), c.ctx[0x10f0:0x1100]...)
	width := int(c.ctx[0x1100])
	for o := 0; o < len(data); o += 16 {
		k := c.block(ctr)
		for i := 0; i < 16 && o+i < len(data); i++ {
			data[o+i] ^= k[i]
		}
		for i := 15; i >= 16-width; i-- {
			ctr[i]++
			if ctr[i] != 0 {
				break
			}
		}
	}
	return data
}

// Kind names a container's type (blob 0 +8).
var kinds = map[uint32]string{1: "story", 2: "settings", 3: "player"}

// Container is one opened save container.
type Container struct {
	Kind  string
	B0    []byte
	B1    []byte
	Label string
	Slot  string
	Raw   []byte
	Jsav  *Jsav

	// Optional header changes for Build.
	NewLabel      *string
	NewCompletion *float32 // blob 0 +0x158
	NewMenuWord   *uint32  // blob 0 +0x154, blob 1 +0x18
	NewTime       *uint32  // blob 0 +0x20, blob 1 +0x10 (Unix seconds)
}

// Time is the header time (blob 0 +0x20): at start the game opens the story save with the newest one.
func (c *Container) Time() uint32 { return u32(c.B0, 0x20) }

// MenuWord is blob 0 +0x154.
func (c *Container) MenuWord() uint32 { return u32(c.B0, 0x154) }

// Completion is blob 0 +0x158.
func (c *Container) Completion() float32 { return math.Float32frombits(u32(c.B0, 0x158)) }

func utf16z(u []byte, a, b int) string {
	var units []uint16
	for i := a; i+1 < b; i += 2 {
		ch := uint16(u[i]) | uint16(u[i+1])<<8
		if ch == 0 {
			break
		}
		units = append(units, ch)
	}
	return string(utf16.Decode(units))
}

// Open reads a container from its two blobs (b1 may be nil).
func (c *Codec) Open(b0, b1 []byte) (*Container, error) {
	if len(b0) >= 16 && u32(b0, 8) == 20130315 && u32(b0, 12) == 0 {
		return nil, errors.New("this is an encrypted PlayStation save image (sdimg_…). It's locked to the console that made it, so it can't be opened here. The editor reads the Xbox build's saves that larp, VODKA and VIctory write")
	}
	if len(b0) < 0x170 || string(b0[:4]) != "ASAV" {
		return nil, errors.New("blob 0 is not an ASAV save")
	}
	if u32(b0, 0x160) != AsavSum(b0) {
		return nil, errors.New("blob 0 header checksum does not match")
	}
	if b1 != nil && (len(b1) < 0x124 || u32(b1, 8) != JoaatAll(b0) || u32(b1, 0xc) != HeaderHash(b1)) {
		return nil, errors.New("blob 1 does not match blob 0")
	}
	kind := kinds[u32(b0, 8)]
	if kind == "" {
		kind = "unknown"
	}
	slot := string(b0[0x128:0x150])
	if i := strings.IndexByte(slot, 0); i >= 0 {
		slot = slot[:i]
	}
	ct := &Container{Kind: kind, B0: b0, B1: b1, Label: utf16z(b0, 0x28, 0x128), Slot: slot}
	if u32(b0, 0x0c)&2 != 0 {
		if c == nil {
			return nil, errors.New("this is an encrypted story save: run `gta6save prepare` first")
		}
		plen, rlen := int(u32(b0, 0x18))-0x170, int(u32(b0, 0x1c))-0x170
		if len(b0) < 0x170+32 || plen < 0 || plen > len(b0)-0x170-32 || rlen < 0 {
			return nil, errors.New("blob 0 sizes are out of range")
		}
		payload := c.CTR(append([]byte(nil), b0[0x170:len(b0)-32]...))
		raw, err := LZ4Decompress(payload[:plen], rlen)
		if err != nil {
			return nil, err
		}
		ct.Raw = raw
		if ct.Jsav, err = ParseJsav(raw); err != nil {
			return nil, err
		}
	} else {
		ct.Raw = append([]byte(nil), b0[0x170:]...)
	}
	return ct, nil
}

func writeLabel(u []byte, at int, s string) {
	for i := at; i < at+0x100; i++ {
		u[i] = 0
	}
	units := utf16.Encode([]rune(s))
	for i := 0; i < len(units) && i < 127; i++ {
		u[at+2*i] = byte(units[i])
		u[at+2*i+1] = byte(units[i] >> 8)
	}
}

// Build rebuilds blob 0 and blob 1 from c.Jsav (story) or c.Raw (others), updating every size, checksum and the tag.
func (c *Codec) Build(ct *Container) (b0, b1 []byte, err error) {
	hdr := append([]byte(nil), ct.B0[:0x170]...)
	if ct.NewLabel != nil {
		writeLabel(hdr, 0x28, *ct.NewLabel)
	}
	if ct.NewCompletion != nil {
		put32(hdr, 0x158, math.Float32bits(*ct.NewCompletion))
	}
	if ct.NewMenuWord != nil {
		put32(hdr, 0x154, *ct.NewMenuWord)
	}
	if ct.NewTime != nil {
		put32(hdr, 0x20, *ct.NewTime)
	}
	if u32(hdr, 0x0c)&2 != 0 {
		if c == nil || c.Signer == nil {
			return nil, nil, errors.New("the signer is not loaded: run `gta6save prepare` first")
		}
		raw := BuildJsav(ct.Jsav)
		packed := LZ4Compress(raw)
		pad := 16 - len(packed)%16
		body := make([]byte, len(packed)+pad)
		copy(body, packed)
		for i := len(packed); i < len(body); i++ {
			body[i] = byte(pad)
		}
		b0 = make([]byte, 0x170+len(body)+32)
		put32(hdr, 0x18, uint32(0x170+len(packed)))
		put32(hdr, 0x1c, uint32(0x170+len(raw)))
		put32(hdr, 0x168, uint32(len(b0)))
		copy(b0, hdr)
		copy(b0[0x170:], c.CTR(body))
		put32(b0, 0x160, AsavSum(b0))
		tag, err := c.Signer.Sign(b0[:len(b0)-32])
		if err != nil {
			return nil, nil, err
		}
		copy(b0[len(b0)-32:], tag)
	} else {
		b0 = make([]byte, 0x170+len(ct.Raw))
		put32(hdr, 0x1c, uint32(len(b0)))
		put32(hdr, 0x168, uint32(len(b0)))
		copy(b0, hdr)
		copy(b0[0x170:], ct.Raw)
		put32(b0, 0x160, AsavSum(b0))
	}
	b1 = append([]byte(nil), ct.B1...)
	if ct.NewLabel != nil {
		writeLabel(b1, 0x24, *ct.NewLabel)
	}
	if ct.NewMenuWord != nil {
		put32(b1, 0x18, *ct.NewMenuWord)
	}
	if ct.NewTime != nil {
		put32(b1, 0x10, *ct.NewTime)
	}
	put32(b1, 4, uint32(len(b0)))
	put32(b1, 0x1c, u32(b0, 0x18))
	put32(b1, 0x20, u32(b0, 0x1c))
	put32(b1, 8, JoaatAll(b0))
	put32(b1, 0xc, HeaderHash(b1))
	return b0, b1, nil
}

// BuildChecked builds and re-opens the result, as the upstream page does before it offers a download: sizes, checksums,
// decryption, and the document must read back exactly as edited.
func (c *Codec) BuildChecked(ct *Container) (b0, b1 []byte, err error) {
	b0, b1, err = c.Build(ct)
	if err != nil {
		return nil, nil, err
	}
	check, err := c.Open(b0, b1)
	if err != nil {
		return nil, nil, fmt.Errorf("self-check failed: the rebuilt save does not open: %w", err)
	}
	want := ct.Raw
	if ct.Jsav != nil {
		want = BuildJsav(ct.Jsav)
	}
	if !bytes.Equal(check.Raw, want) {
		return nil, nil, errors.New("self-check failed: the rebuilt save does not read back as edited")
	}
	return b0, b1, nil
}
