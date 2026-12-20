package savecore

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"time"
)

// ReadZip reads every file of a zip (stored or deflated entries; VIctory's F1 EXPORT SAVE makes one).
func ReadZip(data []byte) (map[string][]byte, []string, error) {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, err
	}
	files, names := map[string][]byte{}, []string{}
	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		if strings.HasSuffix(name, "/") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, nil, err
		}
		if _, ok := files[name]; !ok {
			names = append(names, name)
		}
		files[name] = b
	}
	return files, names, nil
}

// WriteZip writes the files as stored (uncompressed) entries in the given order, as the upstream page does
// (VIctory's F1 IMPORT SAVE reads them).
func WriteZip(w io.Writer, names []string, files map[string][]byte) error {
	z := zip.NewWriter(w)
	now := time.Now()
	for _, n := range names {
		h := &zip.FileHeader{Name: n, Method: zip.Store, Modified: now}
		f, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err := f.Write(files[n]); err != nil {
			return err
		}
	}
	return z.Close()
}
