// Package editor works on a saves folder the way the upstream page does: it finds the containers, picks the story
// save the game will open, edits blocks, and writes containers back over the files they came from (after a backup).
package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alexisbcz/gta6-save-editor-go/gamedata"
	"github.com/alexisbcz/gta6-save-editor-go/jsonx"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
)

// Entry is one container of the folder, at its newest version.
type Entry struct {
	Name   string // <name>~<16 hex>
	Rel    string // its vN folder, relative to the root
	Dir    string // absolute vN folder
	V      int
	C      *savecore.Container
	Docs   []*jsonx.Doc // story: one per JSAV block; settings: one for the whole text
	Words  []uint32     // player: the payload as words
	words0 []uint32
	d      *gamedata.Data
}

// Folder is an opened saves folder.
type Folder struct {
	Root    string
	Entries []*Entry
	Data    *gamedata.Data
}

var reFile = regexp.MustCompile(`^(.*/)?([^/]+~[0-9A-Fa-f]{16})/v(\d+)/([01]|manifest)$`)

// Open reads every container under root (a saves folder or a folder above it; `saves-…` backup folders are skipped).
func Open(root string, d *gamedata.Data) (*Folder, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	type found struct {
		key, name, rel string
		v              int
	}
	by := map[string]*found{}
	files := map[string]bool{}
	err = filepath.WalkDir(abs, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(abs, p)
		rel = filepath.ToSlash(rel)
		if e.IsDir() {
			if p != abs && strings.HasPrefix(e.Name(), "saves-") {
				return filepath.SkipDir
			}
			return nil
		}
		files[rel] = true
		m := reFile.FindStringSubmatch(rel)
		if m == nil {
			return nil
		}
		key := m[1] + m[2]
		v, _ := strconv.Atoi(m[3])
		if cur := by[key]; cur == nil || v > cur.v {
			by[key] = &found{key: key, name: m[2], rel: fmt.Sprintf("%s/v%d", key, v), v: v}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var keys []string
	for k, f := range by {
		if files[f.rel+"/0"] && files[f.rel+"/1"] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("no save containers found (looked for <name>~<16 hex>/vN/0 and /1)")
	}
	sort.Strings(keys)
	F := &Folder{Root: abs, Data: d}
	var codec *savecore.Codec
	if d != nil {
		codec = d.Codec
	}
	for _, k := range keys {
		f := by[k]
		dir := filepath.Join(abs, filepath.FromSlash(f.rel))
		b0, err := os.ReadFile(filepath.Join(dir, "0"))
		if err != nil {
			return nil, err
		}
		b1, err := os.ReadFile(filepath.Join(dir, "1"))
		if err != nil {
			return nil, err
		}
		c, err := codec.Open(b0, b1)
		if err != nil {
			return nil, fmt.Errorf("%s/0: %w", f.rel, err)
		}
		e := &Entry{Name: f.name, Rel: f.rel, Dir: dir, V: f.v, C: c, d: d}
		switch {
		case c.Jsav != nil:
			for _, je := range c.Jsav.Entries {
				e.Docs = append(e.Docs, jsonx.NewDoc(je.Text))
			}
		case c.Kind == "settings":
			e.Docs = []*jsonx.Doc{jsonx.NewDoc(string(c.Raw))}
		default:
			for i := 0; i+4 <= len(c.Raw); i += 4 {
				e.Words = append(e.Words, savecore.U32(c.Raw, i))
			}
			e.words0 = append([]uint32(nil), e.Words...)
		}
		F.Entries = append(F.Entries, e)
	}
	return F, nil
}

// Short is the container's name without its id (SARC0015, Player).
func (e *Entry) Short() string { return strings.SplitN(e.Name, "~", 2)[0] }

// Story is the story save the game opens: the newest header time.
func (f *Folder) Story() *Entry {
	var best *Entry
	for _, e := range f.Entries {
		if e.C.Kind == "story" && (best == nil || e.C.Time() > best.C.Time()) {
			best = e
		}
	}
	return best
}

// Find picks a container by its short name, full name or slot ("" means the story save the game opens).
func (f *Folder) Find(name string) (*Entry, error) {
	if name == "" {
		if s := f.Story(); s != nil {
			return s, nil
		}
		return nil, errors.New("this folder has no story save")
	}
	for _, e := range f.Entries {
		if strings.EqualFold(e.Name, name) || strings.EqualFold(e.Short(), name) || strings.EqualFold(e.C.Slot, name) {
			return e, nil
		}
	}
	return nil, fmt.Errorf("no container %q in this folder", name)
}

// Dirty says whether the container differs from what was opened.
func (e *Entry) Dirty() bool {
	for _, d := range e.Docs {
		if d.Dirty() {
			return true
		}
	}
	for i, w := range e.Words {
		if w != e.words0[i] {
			return true
		}
	}
	return e.C.NewLabel != nil && *e.C.NewLabel != e.C.Label
}

// Texts is the story's blocks by hash, with pending edits.
func (e *Entry) Texts() map[string]string {
	m := map[string]string{}
	if e.C.Jsav == nil {
		return m
	}
	for k, je := range e.C.Jsav.Entries {
		m[savecore.Hex(je.Hash)] = e.Docs[k].Result()
	}
	return m
}

// BlockIndex finds a story block by the game's name for its hash (Inventory_2, Stats_2, ...).
func (e *Entry) BlockIndex(name string) int {
	if e.C.Jsav == nil || e.data() == nil {
		return -1
	}
	for k, je := range e.C.Jsav.Entries {
		if e.data().NameOf(savecore.Hex(je.Hash)) == name {
			return k
		}
	}
	return -1
}

func (e *Entry) data() *gamedata.Data { return e.d }

// ReplaceTexts puts whole new texts into story blocks (by hash).
func (e *Entry) ReplaceTexts(texts map[string]string) error {
	for k, je := range e.C.Jsav.Entries {
		if t, ok := texts[savecore.Hex(je.Hash)]; ok {
			if err := e.Docs[k].Replace(t); err != nil {
				return fmt.Errorf("block %s: %w", savecore.Hex(je.Hash), err)
			}
		}
	}
	return nil
}

// Built is one rebuilt container.
type Built struct {
	E      *Entry
	B0, B1 []byte
}

// Build rebuilds the changed containers and reads each back (the page's buildOutputs). The edited story gets the
// current time, so the game opens it; any other changed story save gets the current time less a second.
func (f *Folder) Build(main *Entry, now time.Time) ([]Built, error) {
	var out []Built
	for _, e := range f.Entries {
		if !e.Dirty() {
			continue
		}
		c := e.C
		if c.Jsav != nil {
			for k, d := range e.Docs {
				t := d.Result()
				if _, err := jsonx.Parse(t); err != nil {
					return nil, fmt.Errorf("%s block %s is not JSON: %w", e.Short(), savecore.Hex(c.Jsav.Entries[k].Hash), err)
				}
				c.Jsav.Entries[k].Text = t
			}
		} else if e.Docs != nil {
			c.Raw = []byte(e.Docs[0].Result())
		} else if e.Words != nil {
			raw := append([]byte(nil), c.Raw...)
			for i, w := range e.Words {
				raw[4*i], raw[4*i+1], raw[4*i+2], raw[4*i+3] = byte(w), byte(w>>8), byte(w>>16), byte(w>>24)
			}
			c.Raw = raw
		}
		if c.Kind == "story" {
			t := uint32(now.Unix())
			if e != main {
				t--
			}
			c.NewTime = &t
		}
		b0, b1, err := f.Data.Codec.BuildChecked(c)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Short(), err)
		}
		out = append(out, Built{E: e, B0: b0, B1: b1})
	}
	return out, nil
}

// Backup writes a zip of every file of every container as it is on disk now; returns its path.
func (f *Folder) Backup(dir string, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := filepath.Base(f.Root)
	var names []string
	files := map[string][]byte{}
	for _, e := range f.Entries {
		ents, err := os.ReadDir(e.Dir)
		if err != nil {
			return "", err
		}
		for _, x := range ents {
			if x.IsDir() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(e.Dir, x.Name()))
			if err != nil {
				return "", err
			}
			n := base + "/" + e.Rel + "/" + x.Name()
			names = append(names, n)
			files[n] = b
		}
	}
	p := filepath.Join(dir, fmt.Sprintf("%s ORIGINAL backup %s.zip", base, now.Format("20060102-150405")))
	var buf bytes.Buffer
	if err := savecore.WriteZip(&buf, names, files); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	// read it back
	got, _, err := savecore.ReadZip(buf.Bytes())
	if err != nil || len(got) != len(files) {
		return "", errors.New("the backup zip does not read back")
	}
	for n, b := range files {
		if !bytes.Equal(got[n], b) {
			return "", errors.New("the backup zip does not read back")
		}
	}
	return p, nil
}

// Write puts the rebuilt containers over the files they came from and reads each back.
func (f *Folder) Write(built []Built) error {
	for _, b := range built {
		for _, x := range []struct {
			n string
			d []byte
		}{{"0", b.B0}, {"1", b.B1}} {
			p := filepath.Join(b.E.Dir, x.n)
			tmp := p + ".gta6save-tmp"
			if err := os.WriteFile(tmp, x.d, 0o644); err != nil {
				return err
			}
			if err := os.Rename(tmp, p); err != nil {
				return err
			}
			back, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(back, x.d) {
				return fmt.Errorf("%s read back different: restore the backup zip", p)
			}
		}
	}
	return nil
}
