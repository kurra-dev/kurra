package nuget

import (
	"archive/zip"
	"os"
	"testing"
)

// writePlainZip writes a small, unsigned package archive to f.
func writePlainZip(t *testing.T, f *os.File) {
	t.Helper()
	w := zip.NewWriter(f)
	for name, body := range map[string]string{"a.nuspec": "<package/>", "lib/net8.0/a.dll": "MZ"} {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}
