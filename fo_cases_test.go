package fop

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProDGG/fop-go/internal/pdfscan"
)

// TestApacheFOPCases compares the position of every text and shape with
// renderings that were found to be the same as Apache FOP 2.11's. The documents
// are shrunk defects of tools/fodiff; to add one, copy it to testdata/fop and run
//
//	FOPLIBS=... go run ./tools/fodiff -golden testdata/fop/name.fo
func TestApacheFOPCases(t *testing.T) {
	files, _ := filepath.Glob("testdata/fop/*.fo")
	if len(files) == 0 {
		t.Fatal("no cases")
	}
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".fo"), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			golden, err := os.ReadFile(strings.TrimSuffix(f, ".fo") + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			var pdf bytes.Buffer
			if err := RenderFO(bytes.NewReader(src), &pdf, Options{NoSystemFonts: true, MaxPages: 100}); err != nil {
				t.Fatal(err)
			}
			if d := pdfscan.Diff(pdfscan.Read(pdf.Bytes()), pdfscan.Parse(string(golden))); d != "" {
				t.Error(d)
			}
		})
	}
}
