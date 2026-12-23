package dashboard

import (
	"bytes"
	"io/fs"
	"os"
	"slices"
	"testing"
)

func TestEmbeddedFiles(t *testing.T) {
	var files []string
	err := fs.WalkDir(assets, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"app.css", "app.js", "dist/index.html"}; !slices.Equal(files, want) {
		t.Fatalf("embedded files = %v, want %v", files, want)
	}
	for _, file := range files {
		name := file
		if file == "dist/index.html" {
			name = "index.html"
		}
		got, err := ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("embedded %s does not match %s", name, file)
		}
	}
}
