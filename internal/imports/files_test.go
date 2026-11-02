package imports

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestFormatForName(t *testing.T) {
	for name, want := range map[string]string{
		"a.stl": "stl", "b.3MF": "3mf", "c.STEP": "step", "d.gcode": "gcode",
	} {
		if got, ok := FormatForName(name); !ok || got != want {
			t.Errorf("%s: got %q %v, want %q", name, got, ok, want)
		}
	}
	if _, ok := FormatForName("a.txt"); ok {
		t.Error("txt should not be a model format")
	}
}

func TestExtractArchiveRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "bad.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../evil.stl")
	_, _ = w.Write([]byte("solid x"))
	_ = zw.Close()
	_ = f.Close()
	if _, err := ExtractArchive(zipPath, filepath.Join(dir, "out"), 1<<20, 10); err == nil {
		t.Fatal("expected unsafe archive to be rejected")
	}
}
