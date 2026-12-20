package editor

import (
	"testing"

	"github.com/alexisbcz/gta6-save-editor-go/savecore"
)

func TestMemStore(t *testing.T) {
	m := NewMemStore([]string{"./a/b", `saves\X~0000000000000000\v1\0`, "saves/saves-old/c", "saves-top/d"}, map[string][]byte{
		"./a/b": []byte("1"), `saves\X~0000000000000000\v1\0`: []byte("2"), "saves/saves-old/c": []byte("3"), "saves-top/d": []byte("4"),
	})
	got, _ := m.List()
	want := []string{"a/b", "saves/X~0000000000000000/v1/0", "saves-top/d"}
	if len(got) != len(want) {
		t.Fatalf("List %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("List %v", got)
		}
	}
	if err := m.WriteFile("a/b", []byte("5")); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.ReadFile("a/b"); string(b) != "5" {
		t.Error("WriteFile")
	}
	if _, err := m.ReadFile("nope"); err == nil {
		t.Error("ReadFile of a missing file")
	}
	z, err := m.Zip()
	if err != nil {
		t.Fatal(err)
	}
	files, names, err := savecore.ReadZip(z)
	if err != nil || len(names) != 4 || string(files["a/b"]) != "5" {
		t.Errorf("zip: %v %v", names, err)
	}
	if _, err := OpenStore("x", m, nil); err == nil {
		t.Error("a folder without containers opened")
	}
}
