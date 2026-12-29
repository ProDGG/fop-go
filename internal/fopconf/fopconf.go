// Package fopconf writes Apache FOP configurations for the comparison tools.
package fopconf

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Liberation returns a configuration that maps the font families fop-go resolves to its bundled Liberation
// fonts to the same files in FOP. dir holds the font files.
func Liberation(dir string) (string, error) {
	var sb strings.Builder
	sb.WriteString("<fop version=\"1.0\"><renderers><renderer mime=\"application/pdf\"><fonts>\n")
	for _, fam := range []struct {
		file  string
		names []string
	}{
		{"LiberationSans", []string{"Liberation Sans", "Helvetica", "Arial", "sans-serif", "SansSerif", "any"}},
		{"LiberationSerif", []string{"Liberation Serif", "Times", "Times New Roman", "Times Roman", "serif"}},
		{"LiberationMono", []string{"Liberation Mono", "Courier", "Courier New", "monospace"}},
	} {
		for _, st := range []struct{ suffix, style, weight string }{
			{"Regular", "normal", "normal"}, {"Bold", "normal", "bold"},
			{"Italic", "italic", "normal"}, {"BoldItalic", "italic", "bold"},
		} {
			path, err := filepath.Abs(filepath.Join(dir, fam.file+"-"+st.suffix+".ttf"))
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&sb, "<font kerning=\"yes\" embed-url=\"file://%s\">", filepath.ToSlash(path))
			for _, n := range fam.names {
				fmt.Fprintf(&sb, "<font-triplet name=%q style=%q weight=%q/>", n, st.style, st.weight)
			}
			sb.WriteString("</font>\n")
		}
	}
	sb.WriteString("</fonts></renderer></renderers></fop>\n")
	return sb.String(), nil
}
