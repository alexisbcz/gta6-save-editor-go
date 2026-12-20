//go:build js && wasm

// Command gta6save-web is the gta6save command built to WebAssembly for the web page in web/. It runs in the
// browser: the upstream page's data, the saves and every edit stay in the page's memory (the data also in the
// browser's own storage, which the page manages). It has no network code.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"syscall/js"
	"time"

	"github.com/alexisbcz/gta6-save-editor-go/editor"
	"github.com/alexisbcz/gta6-save-editor-go/gamedata"
	"github.com/alexisbcz/gta6-save-editor-go/internal/cli"
	"github.com/alexisbcz/gta6-save-editor-go/savecore"
)

var (
	data     *gamedata.Data
	name     string
	orig     *editor.MemStore // the folder as it was picked
	cur      *editor.MemStore // with the edits written so far
	attached = map[string][]byte{}
)

func bytesOf(v js.Value) []byte {
	b := make([]byte, v.Get("length").Int())
	js.CopyBytesToGo(b, v)
	return b
}

func toJS(b []byte) js.Value {
	u := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(u, b)
	return u
}

func fail(err error) any { return map[string]any{"error": err.Error()} }

// prepare(page Uint8Array, fileName) -> {files: {name: Uint8Array}, build, sha256} : the data out of the upstream page.
func prepare(args []js.Value) any {
	files, m, err := gamedata.Extract(bytesOf(args[0]), args[1].String())
	if err != nil {
		return fail(err)
	}
	out := map[string]any{}
	for n, b := range files {
		out[n] = toJS(b)
	}
	return map[string]any{"files": out, "build": m.Build, "sha256": m.SHA256}
}

// setData({name: Uint8Array}) -> {build, prepared, sha256}
func setData(args []js.Value) any {
	files := map[string][]byte{}
	for _, n := range gamedata.Files {
		v := args[0].Get(n)
		if v.IsUndefined() || v.IsNull() {
			continue
		}
		files[n] = bytesOf(v)
	}
	d, err := gamedata.LoadFiles(files)
	if err != nil {
		return fail(err)
	}
	data = d
	return map[string]any{"build": d.Build.ID, "prepared": d.Manifest.Prepared.Format(time.RFC3339), "sha256": d.Manifest.SHA256}
}

// load(folderName, paths []string, contents []Uint8Array) or load(folderName, zip Uint8Array) -> {containers}
func load(args []js.Value) any {
	var names []string
	files := map[string][]byte{}
	if args[1].InstanceOf(js.Global().Get("Uint8Array")) {
		f, n, err := savecore.ReadZip(bytesOf(args[1]))
		if err != nil {
			return fail(fmt.Errorf("not a zip: %w", err))
		}
		files, names = f, n
	} else {
		for i := 0; i < args[1].Length(); i++ {
			n := args[1].Index(i).String()
			names = append(names, n)
			files[n] = bytesOf(args[2].Index(i))
		}
	}
	o := editor.NewMemStore(names, files)
	if data == nil {
		return fail(errors.New("prepare the data first"))
	}
	f, err := editor.OpenStore(args[0].String(), o, data)
	if err != nil {
		return fail(err)
	}
	name, orig = args[0].String(), o
	cur = editor.NewMemStore(o.Names, o.Files)
	return map[string]any{"containers": len(f.Entries), "files": len(o.Names)}
}

// attach(name, Uint8Array): a file a command reads (import).
func attach(args []js.Value) any {
	attached[args[0].String()] = bytesOf(args[1])
	return nil
}

// run(args []string) -> {code, out, err}: one gta6save command on the folder in memory.
func run(args []js.Value) any {
	var a []string
	for i := 0; i < args[0].Length(); i++ {
		a = append(a, args[0].Index(i).String())
	}
	var out, errb bytes.Buffer
	env := &cli.Env{
		Out: &out, Err: &errb, InMemory: true,
		LoadData: func(string) (*gamedata.Data, error) {
			if data == nil {
				return nil, fmt.Errorf("%w: pick the upstream editor page first", gamedata.ErrMissing)
			}
			return data, nil
		},
		Open: func(_ string, d *gamedata.Data) (*editor.Folder, error) {
			if cur == nil {
				return nil, errors.New("pick a saves folder first")
			}
			return editor.OpenStore(name, cur, d)
		},
		Backup: func(*editor.Folder, string, time.Time) (string, error) {
			return "kept in this page (Download the original)", nil
		},
		ReadFile: func(n string) ([]byte, error) {
			if b, ok := attached[n]; ok {
				return b, nil
			}
			return nil, fmt.Errorf("%s: %w", n, fs.ErrNotExist)
		},
		WriteFile: func(string, []byte) error { return errors.New("no files are written here") },
	}
	code := cli.Run(env, a)
	return map[string]any{"code": code, "out": out.String(), "err": errb.String()}
}

// zip("edited"|"original") -> Uint8Array
func zipOf(args []js.Value) any {
	s := cur
	if args[0].String() == "original" {
		s = orig
	}
	if s == nil {
		return fail(errors.New("no folder"))
	}
	z, err := s.Zip()
	if err != nil {
		return fail(err)
	}
	return map[string]any{"zip": toJS(z)}
}

// changed() -> the files that differ from the folder as picked
func changed(args []js.Value) any {
	var out []any
	if cur == nil {
		return out
	}
	for _, n := range cur.Names {
		if !bytes.Equal(cur.Files[n], orig.Files[n]) {
			out = append(out, n)
		}
	}
	return out
}

// reset(): drop the edits.
func reset(args []js.Value) any {
	if orig != nil {
		cur = editor.NewMemStore(orig.Names, orig.Files)
	}
	return nil
}

func main() {
	api := map[string]func([]js.Value) any{"prepare": prepare, "setData": setData, "load": load, "attach": attach, "run": run, "zip": zipOf, "changed": changed, "reset": reset}
	o := js.Global().Get("Object").New()
	for n, f := range api {
		f := f
		o.Set(n, js.FuncOf(func(this js.Value, args []js.Value) (res any) {
			defer func() {
				if p := recover(); p != nil {
					res = map[string]any{"error": fmt.Sprint("internal error: ", p)}
				}
			}()
			return f(args)
		}))
	}
	js.Global().Set("gta6save", o)
	select {}
}
