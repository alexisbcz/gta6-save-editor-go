package jsonx

import (
	"math"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	for _, s := range []string{
		`{"$0x1":1.500000,"b":[1,2.0,-0,3e5,true,false,null],"c":{"$data":"0x0000abcd"}}`,
		`{"s":"tab\tquote\"back\\slash é \u0001"}`,
		`[]`, `{}`, `"x"`, `-12.25e-3`,
	} {
		v, err := Parse(s)
		if err != nil {
			t.Fatal(s, err)
		}
		if got := Stringify(v); got != s {
			t.Errorf("round trip %s -> %s", s, got)
		}
	}
}

func TestNotCanonical(t *testing.T) {
	// what JSON.stringify writes differently: the upstream engine refuses such a block
	for in, want := range map[string]string{
		`{"a": 1}`:            `{"a":1}`,
		`"\/"`:                `"/"`,
		`"\u0041"`:            `"A"`,
		`{"b":1,"2":0,"1":0}`: `{"1":0,"2":0,"b":1}`,
		`{"a":1,"a":2}`:       `{"a":2}`,
		`"\ud800"`:            `"\ud800"`,
	} {
		v, err := Parse(in)
		if err != nil {
			t.Fatal(in, err)
		}
		if got := Stringify(v); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
}

func TestBad(t *testing.T) {
	for _, s := range []string{`{`, `[1,]`, `01`, `1.`, `"a`, `{"a":1}x`, "\"\x01\"", `tru`} {
		if _, err := Parse(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
}

func TestNumberString(t *testing.T) {
	for f, want := range map[float64]string{0: "0", 1: "1", -1: "-1", 0.1: "0.1", 1e21: "1e+21", 1e-7: "1e-7", 123456789012: "123456789012",
		1.5e-6: "0.0000015", 2 << 60: "2305843009213694000", 96.02999877929688: "96.02999877929688", math.Inf(1): "Infinity"} {
		if got := NumberString(f); got != want {
			t.Errorf("%v -> %s, want %s", f, got, want)
		}
	}
}

func TestToFixed(t *testing.T) {
	for _, c := range []struct {
		f    float64
		want string
	}{{0, "0.000000"}, {100, "100.000000"}, {1.0 / 128, "0.007813"}, {0.5, "0.500000"}, {-0.0000001, "-0.000000"}, {96.02999877929688, "96.029999"}, {2.5, "2.500000"}} {
		if got := ToFixed(c.f, 6); got != c.want {
			t.Errorf("%v -> %s, want %s", c.f, got, c.want)
		}
	}
	if got := ToFixed(2.5, 0); got != "3" {
		t.Errorf("2.5 toFixed(0) = %s, want 3 (ties go up)", got)
	}
}

func TestConversions(t *testing.T) {
	if ToInt32(4294967295) != -1 || ToUint32(-1) != 4294967295 || ToUint32(math.NaN()) != 0 || ToUint32(4294967296+5) != 5 || ToInt32(2147483648) != -2147483648 {
		t.Error("ToInt32 / ToUint32")
	}
}

func TestSpans(t *testing.T) {
	d := NewDoc(`{"a":[1,2.50,3],"b":{"c":"x"}}`)
	r, err := d.Root()
	if err != nil {
		t.Fatal(err)
	}
	n := r.Get("a").Items[1]
	if d.Literal(n) != "2.50" {
		t.Fatal(d.Literal(n))
	}
	d.Set(n, "7")
	if d.Result() != `{"a":[1,7,3],"b":{"c":"x"}}` || !d.Dirty() {
		t.Fatal(d.Result())
	}
	if err := d.Splice(func(text string, root *Node) (string, error) {
		a := root.Get("a")
		return text[:a.E-1] + ",4" + text[a.E-1:], nil
	}); err != nil {
		t.Fatal(err)
	}
	if d.Result() != `{"a":[1,7,3,4],"b":{"c":"x"}}` {
		t.Fatal(d.Result())
	}
}
