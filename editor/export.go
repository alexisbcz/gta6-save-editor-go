package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
)

// Export file: one container's blocks as JSON for hand edits. Each block's JSON is embedded as it is, only indented
// (every number, string and key stays as the game wrote it), so an unchanged block imports back byte for byte.

// FormatVersion of the export file.
const FormatVersion = 1

// Indent indents a JSON text without touching any token.
func Indent(text, prefix, step string) string {
	var b strings.Builder
	depth, inStr, esc := 0, false, false
	nl := func() {
		b.WriteByte('\n')
		b.WriteString(prefix)
		for i := 0; i < depth; i++ {
			b.WriteString(step)
		}
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inStr {
			b.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case ' ', '\t', '\n', '\r':
		case '"':
			inStr = true
			b.WriteByte(c)
		case '{', '[':
			b.WriteByte(c)
			// an empty container stays on one line
			j := i + 1
			for j < len(text) && strings.IndexByte(" \t\r\n", text[j]) >= 0 {
				j++
			}
			if j < len(text) && (text[j] == '}' || text[j] == ']') {
				b.WriteByte(text[j])
				i = j
				continue
			}
			depth++
			nl()
		case '}', ']':
			depth--
			nl()
			b.WriteByte(c)
		case ',':
			b.WriteByte(c)
			nl()
		case ':':
			b.WriteString(": ")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Compact removes the whitespace outside strings.
func Compact(text string) string {
	var b strings.Builder
	inStr, esc := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inStr {
			b.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		case '"':
			inStr = true
		}
		b.WriteByte(c)
	}
	return b.String()
}

// Export writes the container's blocks (story), its document (settings) or its words (player).
func (e *Entry) Export() ([]byte, error) {
	var b bytes.Buffer
	q := func(s string) string { return jsonx.Quote(s) }
	fmt.Fprintf(&b, "{\n  \"gta6save\": %d,\n  \"container\": %s,\n  \"kind\": %s,\n  \"label\": %s,\n", FormatVersion, q(e.Name), q(e.C.Kind), q(e.C.Label))
	switch {
	case e.C.Jsav != nil || e.Docs != nil:
		b.WriteString("  \"blocks\": [")
		for k, d := range e.Docs {
			if k > 0 {
				b.WriteString(",")
			}
			h, name := "document", ""
			if e.C.Jsav != nil {
				h = savecore.Hex(e.C.Jsav.Entries[k].Hash)
				name = e.d.NameOf(h)
			}
			fmt.Fprintf(&b, "\n    {\n      \"hash\": %s,\n      \"name\": %s,\n      \"data\": %s\n    }", q(h), q(name), Indent(d.Result(), "      ", "  "))
		}
		b.WriteString("\n  ]\n}\n")
	default:
		ws, _ := json.Marshal(e.Words)
		fmt.Fprintf(&b, "  \"words\": %s\n}\n", ws)
	}
	return b.Bytes(), nil
}

// ImportChange is one block an import changes.
type ImportChange struct {
	Hash, Name string
	Before     int
	After      int
}

type exportFile struct {
	Version   int    `json:"gta6save"`
	Container string `json:"container"`
	Kind      string `json:"kind"`
	Blocks    []struct {
		Hash string          `json:"hash"`
		Data json.RawMessage `json:"data"`
	} `json:"blocks"`
	Words []uint32 `json:"words"`
}

// Import reads an export file back into the container. A block whose compacted JSON equals the compacted original is
// left as the game wrote it; a changed one must be valid JSON. Blocks missing from the file are left alone.
func (e *Entry) Import(file []byte) ([]ImportChange, error) {
	var f exportFile
	dec := json.NewDecoder(bytes.NewReader(file))
	dec.UseNumber()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("not an export file: %w", err)
	}
	if f.Version != FormatVersion {
		return nil, fmt.Errorf("export file version %d (this tool reads %d)", f.Version, FormatVersion)
	}
	if f.Container != e.Name {
		return nil, fmt.Errorf("the file is an export of %s, not of %s", f.Container, e.Name)
	}
	var out []ImportChange
	if f.Words != nil {
		if e.Words == nil || len(f.Words) != len(e.Words) {
			return nil, errors.New("the file's words do not fit this container")
		}
		n := 0
		for i, w := range f.Words {
			if e.Words[i] != w {
				n++
			}
			e.Words[i] = w
		}
		if n > 0 {
			out = append(out, ImportChange{Hash: "words", Before: len(e.Words), After: n})
		}
		return out, nil
	}
	seen := map[string]bool{}
	for _, b := range f.Blocks {
		if seen[b.Hash] {
			return nil, fmt.Errorf("block %s is in the file twice", b.Hash)
		}
		seen[b.Hash] = true
		k := -1
		if e.C.Jsav != nil {
			k = indexOf(e.C.Jsav, b.Hash)
		} else if b.Hash == "document" {
			k = 0
		}
		if k < 0 {
			return nil, fmt.Errorf("this container has no block %s", b.Hash)
		}
		d := e.Docs[k]
		text := Compact(string(b.Data))
		if text == Compact(d.Result()) {
			continue
		}
		if _, err := jsonx.Parse(text); err != nil {
			return nil, fmt.Errorf("block %s: %w", b.Hash, err)
		}
		before := len(d.Result())
		if err := d.Replace(text); err != nil {
			return nil, fmt.Errorf("block %s: %w", b.Hash, err)
		}
		name := ""
		if e.C.Jsav != nil {
			name = e.d.NameOf(b.Hash)
		}
		out = append(out, ImportChange{Hash: b.Hash, Name: name, Before: before, After: len(text)})
	}
	return out, nil
}
