package savecore

import (
	"errors"
	"sort"
)

// JsavEntry is one block of a JSAV document: its hash, flag, a zero word, and its JSON text.
type JsavEntry struct {
	Hash, Flag, Z uint32
	Off, Size     uint32
	Text          string
}

// Jsav is "JSAV", a version, code-block and script-block counts, (hash, flag, 0, offset, size) per block, then one JSON
// document the entries point into. Kept as blocks plus the text between them, so an unedited document rebuilds byte for byte.
type Jsav struct {
	Ver, NCode, NScript uint32
	Entries             []*JsavEntry
	Order               []int // entry indexes in text order
	Gaps                []string
}

// ParseJsav splits a decompressed story payload.
func ParseJsav(raw []byte) (*Jsav, error) {
	if len(raw) < 16 || string(raw[:4]) != "JSAV" {
		return nil, errors.New("not a JSAV document")
	}
	d := &Jsav{Ver: u32(raw, 4), NCode: u32(raw, 8), NScript: u32(raw, 12)}
	n := int(d.NCode + d.NScript)
	head := 16 + 20*n
	if n < 0 || head > len(raw) {
		return nil, errors.New("JSAV: index out of range")
	}
	for k := 0; k < n; k++ {
		o := 16 + 20*k
		d.Entries = append(d.Entries, &JsavEntry{Hash: u32(raw, o), Flag: u32(raw, o+4), Z: u32(raw, o+8), Off: u32(raw, o+12), Size: u32(raw, o+16)})
	}
	d.Order = make([]int, n)
	for k := range d.Order {
		d.Order[k] = k
	}
	sort.SliceStable(d.Order, func(a, b int) bool { return d.Entries[d.Order[a]].Off < d.Entries[d.Order[b]].Off })
	end := len(raw)
	for end > head && raw[end-1] == 0 {
		end--
	}
	at := head
	for _, k := range d.Order {
		e := d.Entries[k]
		if int(e.Off) < at {
			return nil, errors.New("JSAV: blocks overlap")
		}
		if int(e.Off)+int(e.Size) > len(raw) {
			return nil, errors.New("JSAV: block out of range")
		}
		d.Gaps = append(d.Gaps, string(raw[at:e.Off]))
		e.Text = string(raw[e.Off : e.Off+e.Size])
		at = int(e.Off + e.Size)
	}
	if at > end {
		end = at
	}
	d.Gaps = append(d.Gaps, string(raw[at:end]))
	return d, nil
}

// BuildJsav writes the document back. The game ends the text with a zero byte and pads past the next multiple of 16
// (a text one byte short of a multiple gets 17 zeros), so there is always at least one zero.
func BuildJsav(d *Jsav) []byte {
	n := len(d.Entries)
	head := 16 + 20*n
	offs := make([][2]int, n)
	at := head
	var body []byte
	for j, k := range d.Order {
		body = append(body, d.Gaps[j]...)
		at += len(d.Gaps[j])
		t := d.Entries[k].Text
		offs[k] = [2]int{at, len(t)}
		body = append(body, t...)
		at += len(t)
	}
	tail := d.Gaps[n]
	body = append(body, tail...)
	at += len(tail)
	total := ((at+1)/16 + 1) * 16
	out := make([]byte, total)
	copy(out, "JSAV")
	put32(out, 4, d.Ver)
	put32(out, 8, d.NCode)
	put32(out, 12, d.NScript)
	for k, e := range d.Entries {
		o := 16 + 20*k
		put32(out, o, e.Hash)
		put32(out, o+4, e.Flag)
		put32(out, o+8, e.Z)
		put32(out, o+12, uint32(offs[k][0]))
		put32(out, o+16, uint32(offs[k][1]))
	}
	copy(out[head:], body)
	return out
}

// Texts is the document's blocks by hash (8 lowercase hex digits).
func (d *Jsav) Texts() map[string]string {
	m := make(map[string]string, len(d.Entries))
	for _, e := range d.Entries {
		m[Hex(e.Hash)] = e.Text
	}
	return m
}

// Entry finds a block by hash hex.
func (d *Jsav) Entry(h string) *JsavEntry {
	for _, e := range d.Entries {
		if Hex(e.Hash) == h {
			return e
		}
	}
	return nil
}

// Hex is a hash as 8 lowercase hex digits.
func Hex(v uint32) string {
	const digits = "0123456789abcdef"
	var b [8]byte
	for i := 7; i >= 0; i-- {
		b[i] = digits[v&15]
		v >>= 4
	}
	return string(b[:])
}
