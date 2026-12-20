package savecore

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"
)

func TestJoaat(t *testing.T) {
	// Jenkins one-at-a-time: known values for ASCII, and bytes counted as signed (as the game does)
	if JoaatAll(nil) != 0 {
		t.Error("empty")
	}
	if got := JoaatAll([]byte("a")); got != 0xca2e9442 {
		t.Errorf("joaat(a) = %08x", got)
	}
	if got := JoaatAll([]byte("The quick brown fox jumps over the lazy dog")); got != 0x519e91f5 {
		t.Errorf("joaat(fox) = %08x", got)
	}
}

func TestLZ4RoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	cases := [][]byte{nil, []byte("a"), []byte(strings.Repeat("abc", 1000)), []byte(strings.Repeat(`{"$0x12345678":[1,2,3]},`, 5000))}
	noise := make([]byte, 70000)
	r.Read(noise)
	cases = append(cases, noise)
	mix := []byte{}
	for i := 0; i < 2000; i++ {
		if r.Intn(2) == 0 {
			mix = append(mix, noise[:r.Intn(40)]...)
		} else {
			mix = append(mix, bytes.Repeat([]byte{byte(r.Intn(4))}, r.Intn(300))...)
		}
	}
	cases = append(cases, mix)
	for i, src := range cases {
		c := LZ4Compress(src)
		got, err := LZ4Decompress(c, len(src))
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(got, src) {
			t.Fatalf("case %d: round trip differs", i)
		}
	}
	if _, err := LZ4Decompress([]byte{0xf0}, 100); err == nil {
		t.Error("a truncated block decompressed")
	}
}

func TestJsavRoundTrip(t *testing.T) {
	d := &Jsav{Ver: 3, NCode: 1, NScript: 1, Entries: []*JsavEntry{
		{Hash: 0x11111111, Text: `{"a":1}`},
		{Hash: 0x22222222, Flag: 1, Text: `{"b":[2,3]}`},
	}, Order: []int{1, 0}, Gaps: []string{"", ",", ""}}
	for pad := 0; pad < 20; pad++ {
		d.Gaps[2] = strings.Repeat(" ", pad)
		raw := BuildJsav(d)
		if len(raw)%16 != 0 || raw[len(raw)-1] != 0 {
			t.Fatalf("padding %d: length %d", pad, len(raw))
		}
		p, err := ParseJsav(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(BuildJsav(p), raw) {
			t.Fatalf("padding %d: rebuild differs", pad)
		}
		if p.Texts()["22222222"] != `{"b":[2,3]}` || p.Entry("11111111").Text != `{"a":1}` {
			t.Fatal("texts")
		}
	}
	if _, err := ParseJsav([]byte("NOPE0000000000000000")); err == nil {
		t.Error("parsed a non-JSAV payload")
	}
}

func TestZip(t *testing.T) {
	var b bytes.Buffer
	names := []string{"saves/A~0123456789abcdef/v1/0", "saves/A~0123456789abcdef/v1/1"}
	files := map[string][]byte{names[0]: []byte("zero"), names[1]: {1, 2, 3}}
	if err := WriteZip(&b, names, files); err != nil {
		t.Fatal(err)
	}
	got, order, err := ReadZip(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || !bytes.Equal(got[names[0]], files[names[0]]) || !bytes.Equal(got[names[1]], files[names[1]]) {
		t.Fatal("zip round trip")
	}
}
