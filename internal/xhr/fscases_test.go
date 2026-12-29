package xhr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProDGG/fop-go/internal/pdfscan"
	"github.com/ProDGG/fop-go/xmldom"
)

// TestFlyingSaucerCases compares the position of every text and shape with
// Flying Saucer 9.1.22. The cases are defects tools/fsdiff has found; to add
// one, copy the shrunk document to testdata/fs and run
//
//	go run ./tools/fsdiff -golden internal/xhr/testdata/fs/name.html
func TestFlyingSaucerCases(t *testing.T) {
	var fonts []FontData
	for _, s := range []string{"Regular", "Bold", "Italic", "BoldItalic"} {
		b, err := os.ReadFile("../font/data/LiberationSans-" + s + ".ttf")
		if err != nil {
			t.Fatal(err)
		}
		fonts = append(fonts, FontData{Family: "Arial", Data: b})
	}
	files, _ := filepath.Glob("testdata/fs/*.html")
	if len(files) == 0 {
		t.Fatal("no cases")
	}
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".html"), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			golden, err := os.ReadFile(strings.TrimSuffix(f, ".html") + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			doc, err := xmldom.ParseBytes(src)
			if err != nil {
				t.Fatal(err)
			}
			pdf, err := Render(doc, Options{Fonts: fonts})
			if err != nil {
				t.Fatal(err)
			}
			if d := pdfscan.Diff(pdfscan.Read(pdf), pdfscan.Parse(string(golden))); d != "" {
				t.Error(d)
			}
		})
	}
}
