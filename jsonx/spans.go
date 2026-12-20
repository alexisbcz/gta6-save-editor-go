package jsonx

import (
	"fmt"
	"sort"
	"strings"
)

// Node is a value of a JSON text with the span it sits in (the upstream page's parseSpans), so that an edit
// replaces only that span and every other byte of the block, number formats included, stays as the game wrote it.
type Node struct {
	T     byte // 'o' object, 'a' array, 's' string, 'n' number, 'b' bool, 'z' null
	Keys  []string
	Vals  []*Node
	Items []*Node
	S, E  int
}

// Get is the first property k of an object node.
func (n *Node) Get(k string) *Node {
	if n == nil || n.T != 'o' {
		return nil
	}
	for i, x := range n.Keys {
		if x == k {
			return n.Vals[i]
		}
	}
	return nil
}

// ParseSpans parses text into a span tree (accepting what the upstream parser accepts).
func ParseSpans(text string) (*Node, error) {
	p := &sp{s: text}
	n, err := p.val()
	if err != nil {
		return nil, err
	}
	p.ws()
	if p.i != len(p.s) {
		return nil, p.fail("trailing text")
	}
	return n, nil
}

type sp struct {
	s string
	i int
}

func (p *sp) fail(m string) error { return fmt.Errorf("%s at %d", m, p.i) }
func (p *sp) ws() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0 {
		p.i++
	}
}
func (p *sp) str() (int, int, error) {
	s := p.i
	p.i++
	for p.i < len(p.s) && p.s[p.i] != '"' {
		if p.s[p.i] == '\\' {
			p.i++
		}
		p.i++
	}
	if p.i >= len(p.s) {
		return 0, 0, p.fail("unterminated string")
	}
	p.i++
	return s, p.i, nil
}

func (p *sp) val() (*Node, error) {
	p.ws()
	if p.i >= len(p.s) {
		return nil, p.fail("unexpected end")
	}
	c, s := p.s[p.i], p.i
	switch c {
	case '{':
		p.i++
		n := &Node{T: 'o', S: s}
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			n.E = p.i
			return n, nil
		}
		for {
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != '"' {
				return nil, p.fail("expected a key")
			}
			a, b, err := p.str()
			if err != nil {
				return nil, err
			}
			kv, err := Parse(p.s[a:b])
			if err != nil {
				return nil, err
			}
			n.Keys = append(n.Keys, kv.S)
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != ':' {
				return nil, p.fail("expected :")
			}
			p.i++
			v, err := p.val()
			if err != nil {
				return nil, err
			}
			n.Vals = append(n.Vals, v)
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i >= len(p.s) || p.s[p.i] != '}' {
				return nil, p.fail("expected }")
			}
			p.i++
			n.E = p.i
			return n, nil
		}
	case '[':
		p.i++
		n := &Node{T: 'a', S: s}
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			n.E = p.i
			return n, nil
		}
		for {
			v, err := p.val()
			if err != nil {
				return nil, err
			}
			n.Items = append(n.Items, v)
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i >= len(p.s) || p.s[p.i] != ']' {
				return nil, p.fail("expected ]")
			}
			p.i++
			n.E = p.i
			return n, nil
		}
	case '"':
		a, b, err := p.str()
		if err != nil {
			return nil, err
		}
		return &Node{T: 's', S: a, E: b}, nil
	}
	for _, w := range []string{"true", "false", "null"} {
		if strings.HasPrefix(p.s[p.i:], w) {
			p.i += len(w)
			t := byte('b')
			if w == "null" {
				t = 'z'
			}
			return &Node{T: t, S: s, E: p.i}, nil
		}
	}
	// -?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?
	j := p.i
	if j < len(p.s) && p.s[j] == '-' {
		j++
	}
	d := j
	for j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
		j++
	}
	if j == d {
		return nil, p.fail(fmt.Sprintf("unexpected %q", c))
	}
	if j+1 < len(p.s) && p.s[j] == '.' && p.s[j+1] >= '0' && p.s[j+1] <= '9' {
		j++
		for j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
			j++
		}
	}
	if j < len(p.s) && (p.s[j] == 'e' || p.s[j] == 'E') {
		k := j + 1
		if k < len(p.s) && (p.s[k] == '+' || p.s[k] == '-') {
			k++
		}
		if k < len(p.s) && p.s[k] >= '0' && p.s[k] <= '9' {
			for k < len(p.s) && p.s[k] >= '0' && p.s[k] <= '9' {
				k++
			}
			j = k
		}
	}
	p.i = j
	return &Node{T: 'n', S: s, E: j}, nil
}

// Doc is a block being edited: its text and pending leaf replacements over it (the upstream page's Doc).
type Doc struct {
	Orig, Text string
	tree       *Node
	edits      map[int][2]any // span start -> [end int, literal string]
}

func NewDoc(text string) *Doc { return &Doc{Orig: text, Text: text, edits: map[int][2]any{}} }

// Root is the span tree of the base text.
func (d *Doc) Root() (*Node, error) {
	if d.tree == nil {
		t, err := ParseSpans(d.Text)
		if err != nil {
			return nil, err
		}
		d.tree = t
	}
	return d.tree, nil
}

// Literal is the current text of a node (with a pending edit applied).
func (d *Doc) Literal(n *Node) string {
	if e, ok := d.edits[n.S]; ok {
		return e[1].(string)
	}
	return d.Text[n.S:n.E]
}

// Set replaces a node's literal.
func (d *Doc) Set(n *Node, lit string) {
	if lit == d.Text[n.S:n.E] {
		delete(d.edits, n.S)
	} else {
		d.edits[n.S] = [2]any{n.E, lit}
	}
}

// Dirty says whether the doc differs from what was opened.
func (d *Doc) Dirty() bool { return d.Text != d.Orig || len(d.edits) > 0 }

// Result is the text with every pending edit.
func (d *Doc) Result() string {
	if len(d.edits) == 0 {
		return d.Text
	}
	starts := make([]int, 0, len(d.edits))
	for s := range d.edits {
		starts = append(starts, s)
	}
	sort.Ints(starts)
	var b strings.Builder
	at := 0
	for _, s := range starts {
		e := d.edits[s]
		b.WriteString(d.Text[at:s])
		b.WriteString(e[1].(string))
		at = e[0].(int)
	}
	b.WriteString(d.Text[at:])
	return b.String()
}

// Splice makes a structural change: f gets the text with pending edits folded in and its tree, and returns the new text.
func (d *Doc) Splice(f func(text string, root *Node) (string, error)) error {
	base := d.Result()
	root, err := ParseSpans(base)
	if err != nil {
		return err
	}
	next, err := f(base, root)
	if err != nil {
		return err
	}
	if _, err := ParseSpans(next); err != nil {
		return err
	}
	d.Text, d.tree, d.edits = next, nil, map[int][2]any{}
	return nil
}

// Replace puts a whole new text in.
func (d *Doc) Replace(text string) error {
	if _, err := ParseSpans(text); err != nil {
		return err
	}
	d.Text, d.tree, d.edits = text, nil, map[int][2]any{}
	return nil
}
