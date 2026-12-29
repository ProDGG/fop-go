package xhr

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/ProDGG/fop-go/internal/pdfscan"
	"github.com/ProDGG/fop-go/xmldom"
)

// TestImitatedStyles checks what is drawn when a family has no italic or bold
// face: Flying Saucer 9.1.22 shears the letters by 0.21256 for font-style
// italic (not for oblique) and strokes them with 0.04 em for a missing weight.
func TestImitatedStyles(t *testing.T) {
	data, err := os.ReadFile("../font/data/LiberationSans-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	render := func(body string, fonts []FontData) (slants []float64, content string) {
		doc, err := xmldom.ParseString(`<html><body style="font: 10pt Arial">` + body + `</body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		pdf, err := Render(doc, Options{Fonts: fonts})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range pdfscan.Pages(pdf)[0] {
			slants = append(slants, x.M[2])
		}
		return slants, string(pdfscan.Streams(pdf)[0])
	}
	regular := []FontData{{Family: "Arial", Data: data}}
	for _, c := range []struct {
		name, body string
		fonts      []FontData
		slant      float64
		outline    bool
	}{
		{"normal", "x", regular, 0, false},
		{"italic", "<i>x</i>", regular, 0.21256, false},
		{"oblique", `<span style="font-style:oblique">x</span>`, regular, 0, false},
		{"bold", "<b>x</b>", regular, 0, true},
		{"bold italic", "<b><i>x</i></b>", regular, 0.21256, true},
		{"bundled Arial italic", "<i>x</i>", nil, 0.21256, false},
		{"bundled Arial bold", "<b>x</b>", nil, 0, false},
		{"bundled Helvetica italic", `<i style="font-family:Helvetica">x</i>`, nil, 0, false},
	} {
		slants, content := render(c.body, c.fonts)
		if len(slants) != 1 || math.Abs(slants[0]-c.slant) > 1e-6 {
			t.Errorf("%s: slants %v, want %v", c.name, slants, c.slant)
		}
		if got := strings.Contains(content, "2 Tr 0.4005 w"); got != c.outline {
			t.Errorf("%s: outline %v, want %v", c.name, got, c.outline)
		}
	}
}
