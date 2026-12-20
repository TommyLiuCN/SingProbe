//go:build ui

package singprobe

import (
	"bytes"
	"io/fs"
	"os"
	"testing"
)

func TestEmbeddedUI(t *testing.T) {
	dist, err := os.OpenRoot("web/dist")
	if err != nil {
		t.Fatal(err)
	}
	defer dist.Close()

	// A release must work without the source tree in its working directory.
	t.Chdir(t.TempDir())
	ui := Assets()
	if ui == nil {
		t.Fatal("no embedded UI")
	}
	if entry, err := fs.Stat(ui, "index.html"); err != nil || !entry.Mode().IsRegular() || entry.Size() == 0 {
		t.Fatal("missing or empty embedded index.html")
	}

	// Walk the build output so a missing lazy chunk or font also fails the test.
	err = fs.WalkDir(dist.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, err := dist.ReadFile(path)
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(ui, path)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			t.Errorf("embedded %s differs from web/dist", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
