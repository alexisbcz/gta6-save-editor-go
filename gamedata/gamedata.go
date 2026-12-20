// Package gamedata keeps the game-derived data the editor needs, which this repository does not ship: the save
// signer (the game's own code, compiled by upstream to JavaScript, with its memory snapshot), the white-box AES
// tables, the story flow graph, the game's names, its save schema and the cash slot caps. All of it is in the page the
// upstream author publishes (editor.html); `Prepare` reads it out of the user's own copy into a local data folder.
package gamedata

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
	"github.com/alexisbcz/gta6-save-editor-go/storyskip"
	"github.com/alexisbcz/gta6-save-editor-go/wbsign"
)

// Version of the data folder layout.
const Version = 1

// The files of a data folder.
const (
	fSigner   = "wbsign.js"
	fAES      = "aes.json"
	fFlow     = "storyflow.json"
	fNames    = "names.json"
	fSchema   = "schema.json"
	fBuild    = "build.json"
	fCash     = "cashslots.json"
	fManifest = "manifest.json"
)

// ErrMissing says the data folder has not been prepared.
var ErrMissing = errors.New("the game data is not prepared")

// Dir is the data folder: $GTA6_SAVE_DATA, else <user config dir>/gta6save/data.
func Dir() (string, error) {
	if d := os.Getenv("GTA6_SAVE_DATA"); d != "" {
		return d, nil
	}
	c, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(c, "gta6save", "data"), nil
}

// Manifest describes a prepared folder.
type Manifest struct {
	Version  int       `json:"version"`
	Source   string    `json:"source"`
	SHA256   string    `json:"sha256"`
	Prepared time.Time `json:"prepared"`
	Build    string    `json:"build"`
	Cases    int       `json:"signerInstructions"`
}

// scripts returns the inline <script> bodies of the page in order.
func scripts(html string) []string {
	var out []string
	for {
		i := strings.Index(html, "<script>")
		if i < 0 {
			return out
		}
		html = html[i+len("<script>"):]
		j := strings.Index(html, "</script>")
		if j < 0 {
			return out
		}
		out = append(out, html[:j])
		html = html[j+len("</script>"):]
	}
}

// constLiteral finds `const NAME = <literal>;` on one line and returns the literal.
func constLiteral(src, name string) (string, error) {
	k := "const " + name + " = "
	i := strings.Index(src, "\n"+k)
	if i < 0 {
		if strings.HasPrefix(src, k) {
			i = -1
		} else {
			return "", fmt.Errorf("the page has no %s", name)
		}
	}
	s := i + 1 + len(k)
	e := strings.IndexByte(src[s:], '\n')
	if e < 0 {
		e = len(src) - s
	}
	line := strings.TrimRight(src[s:s+e], " \t\r")
	// the literal ends at the last `;` that is followed only by a comment
	if c := strings.LastIndex(line, ";"); c >= 0 {
		rest := strings.TrimSpace(line[c+1:])
		if rest == "" || strings.HasPrefix(rest, "//") {
			return strings.TrimSpace(line[:c]), nil
		}
		// a comment may itself hold a `;`: find the first `;` followed by spaces and `//`
		for j := 0; j < len(line); j++ {
			if line[j] == ';' {
				r := strings.TrimSpace(line[j+1:])
				if r == "" || strings.HasPrefix(r, "//") {
					if json.Valid([]byte(strings.TrimSpace(line[:j]))) {
						return strings.TrimSpace(line[:j]), nil
					}
				}
			}
		}
	}
	return "", fmt.Errorf("the page's %s is not on one line", name)
}

// Prepare reads the upstream page (editor.html, as the user downloaded it) and writes the data folder.
func Prepare(page, dir string) (*Manifest, error) {
	raw, err := os.ReadFile(page)
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(page)
	files, m, err := Extract(raw, abs)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for name, b := range files {
		tmp := filepath.Join(dir, name+".tmp")
		if err := os.WriteFile(tmp, b, 0o644); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Extract reads the data out of the upstream page's bytes and checks it; it returns the data folder's files (by
// name) and their manifest. source is what the manifest says the page was (a path or a file name).
func Extract(raw []byte, source string) (map[string][]byte, *Manifest, error) {
	html := string(raw)
	sc := scripts(html)
	var signer, core, ui string
	for _, s := range sc {
		switch {
		case strings.Contains(s, "const WBSIGN = (() => {"):
			signer = s
		case strings.Contains(s, "const SaveCore = (() => {"):
			core = s
		case strings.Contains(s, "const STORYFLOW = "):
			ui = s
		}
	}
	if signer == "" || core == "" || ui == "" {
		return nil, nil, errors.New("this does not look like the save editor page (editor.html): its signer, save core or data script is missing")
	}
	files := map[string][]byte{fSigner: []byte(signer)}
	sg, err := wbsign.Load(signer)
	if err != nil {
		return nil, nil, fmt.Errorf("the page's signer: %w", err)
	}
	aes, err := constLiteral(core, "AES")
	if err != nil {
		return nil, nil, err
	}
	files[fAES] = []byte(aes)
	for name, f := range map[string]string{"STORYFLOW": fFlow, "NAMES": fNames, "SCHEMA": fSchema, "BUILD": fBuild, "CASHSLOTS": fCash} {
		lit, err := constLiteral(ui, name)
		if err != nil {
			return nil, nil, err
		}
		if !json.Valid([]byte(lit)) {
			return nil, nil, fmt.Errorf("the page's %s is not JSON", name)
		}
		files[f] = []byte(lit)
	}
	// check that it all loads before anything is kept
	d, err := parse(files)
	if err != nil {
		return nil, nil, err
	}
	d.Signer = sg
	sum := sha256.Sum256(raw)
	m := &Manifest{Version: Version, Source: source, SHA256: hex.EncodeToString(sum[:]), Prepared: time.Now().UTC().Truncate(time.Second), Build: d.Build.ID, Cases: sg.Cases()}
	mb, _ := json.MarshalIndent(m, "", "  ")
	files[fManifest] = mb
	return files, m, nil
}

// Build is the game build the data is for (build.json).
type Build struct {
	Asav        uint32 `json:"asav"`
	ID          string `json:"id"`
	Jsav        uint32 `json:"jsav"`
	SaveVersion int    `json:"saveVersion"`
}

// Data is everything loaded.
type Data struct {
	Manifest  Manifest
	Codec     *savecore.Codec
	Signer    *wbsign.Signer
	Flow      *jsonx.Value
	graph     *storyskip.Graph
	Names     map[string]string
	Schema    *Schema
	Build     Build
	CashSlots map[string]float64
}

type aesJSON struct {
	In     string   `json:"in"`
	T      string   `json:"T"`
	TOrder []string `json:"T_order"`
	Ctx    string   `json:"ctx"`
}

func parse(files map[string][]byte) (*Data, error) {
	d := &Data{}
	var a aesJSON
	if err := json.Unmarshal(files[fAES], &a); err != nil {
		return nil, fmt.Errorf("aes.json: %w", err)
	}
	dec := func(s string) []byte { b, _ := base64.StdEncoding.DecodeString(s); return b }
	codec, err := savecore.NewCodec(savecore.AESData{In: dec(a.In), T: dec(a.T), TOrder: a.TOrder, Ctx: dec(a.Ctx)}, nil)
	if err != nil {
		return nil, err
	}
	d.Codec = codec
	if d.Flow, err = jsonx.Parse(string(files[fFlow])); err != nil {
		return nil, fmt.Errorf("storyflow.json: %w", err)
	}
	if err := json.Unmarshal(files[fNames], &d.Names); err != nil {
		return nil, fmt.Errorf("names.json: %w", err)
	}
	if d.Schema, err = parseSchema(files[fSchema]); err != nil {
		return nil, fmt.Errorf("schema.json: %w", err)
	}
	if err := json.Unmarshal(files[fBuild], &d.Build); err != nil {
		return nil, fmt.Errorf("build.json: %w", err)
	}
	if err := json.Unmarshal(files[fCash], &d.CashSlots); err != nil {
		return nil, fmt.Errorf("cashslots.json: %w", err)
	}
	if _, err := d.Graph(); err != nil {
		return nil, err
	}
	return d, nil
}

// Files are the names of a data folder's files.
var Files = []string{fSigner, fAES, fFlow, fNames, fSchema, fBuild, fCash, fManifest}

// Load reads the data folder; the signer is compiled only when a story save is written.
func Load(dir string) (*Data, error) {
	files := map[string][]byte{}
	for _, f := range []string{fAES, fFlow, fNames, fSchema, fBuild, fCash, fManifest} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%w: no %s in %s. Download the upstream editor page (editor.html) yourself and run `gta6save prepare --from editor.html`", ErrMissing, f, dir)
			}
			return nil, err
		}
		files[f] = b
	}
	d, err := load(files, "in "+dir, "run `gta6save prepare` again")
	if err != nil {
		return nil, err
	}
	d.Codec.Signer = &lazySigner{read: func() ([]byte, error) { return os.ReadFile(filepath.Join(dir, fSigner)) }, d: d}
	return d, nil
}

// LoadFiles loads the files Extract returned (kept by the caller, as a browser keeps them).
func LoadFiles(files map[string][]byte) (*Data, error) {
	for _, f := range Files {
		if _, ok := files[f]; !ok {
			return nil, fmt.Errorf("%w: no %s. Pick the upstream editor page (editor.html) again", ErrMissing, f)
		}
	}
	d, err := load(files, "kept", "pick the upstream page again")
	if err != nil {
		return nil, err
	}
	sig := files[fSigner]
	d.Codec.Signer = &lazySigner{read: func() ([]byte, error) { return sig, nil }, d: d}
	return d, nil
}

func load(files map[string][]byte, where, again string) (*Data, error) {
	d, err := parse(files)
	if err != nil {
		return nil, fmt.Errorf("the data %s is damaged (%v): %s", where, err, again)
	}
	if err := json.Unmarshal(files[fManifest], &d.Manifest); err != nil || d.Manifest.Version != Version {
		return nil, fmt.Errorf("the data %s was made by another version: %s", where, again)
	}
	return d, nil
}

type lazySigner struct {
	read func() ([]byte, error)
	d    *Data
}

func (l *lazySigner) Sign(msg []byte) ([]byte, error) {
	if l.d.Signer == nil {
		src, err := l.read()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrMissing, err)
		}
		if l.d.Signer, err = wbsign.Load(string(src)); err != nil {
			return nil, err
		}
	}
	return l.d.Signer.Sign(msg)
}

// Graph is the loaded story flow.
func (d *Data) Graph() (*storyskip.Graph, error) {
	if d.graph == nil {
		g, err := storyskip.Load(d.Flow)
		if err != nil {
			return nil, err
		}
		d.graph = g
	}
	return d.graph, nil
}

// NameOf is the game's own name for a hash (8 hex digits), or "".
func (d *Data) NameOf(h string) string { return d.Names[h] }
