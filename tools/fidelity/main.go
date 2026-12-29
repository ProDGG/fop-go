// Command fidelity compares fop-go with Apache FOP on XSL-FO files.
//
//	FOPLIBS=/path/to/fop/lib [FOPCONF=fop.xconf] go run ./tools/fidelity [file.fo ...]
//
// Without arguments testdata/fidelity/*.fo is used. Needs java, a FOP 2.x
// classpath in $FOPLIBS and poppler-utils (pdftotext). Output goes to $OUT
// (default /tmp/fidelity). Unless $FOPCONF names a configuration, one is
// generated that gives FOP the Liberation fonts bundled with fop-go, so that
// both sides lay out the same glyphs.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	libs := os.Getenv("FOPLIBS")
	if st, err := os.Stat(libs); libs == "" || err != nil || !st.IsDir() {
		fmt.Fprintln(os.Stderr, "set FOPLIBS to a directory with Apache FOP jars")
		os.Exit(2)
	}
	out := os.Getenv("OUT")
	if out == "" {
		out = "/tmp/fidelity"
	}
	must(os.MkdirAll(out, 0o755))
	files := os.Args[1:]
	if len(files) == 0 {
		files, _ = filepath.Glob("testdata/fidelity/*.fo")
	}
	conf := os.Getenv("FOPCONF")
	if conf == "" {
		conf = filepath.Join(out, "fop.xconf")
		must(os.WriteFile(conf, []byte(fopConfig()), 0o644))
	}
	bin := filepath.Join(out, "fop-go")
	must(run("go", "build", "-o", bin, "./cmd/fop-go"))
	cmpBin := filepath.Join(out, "pdfcmp")
	must(run("go", "build", "-o", cmpBin, "./tools/pdfcmp"))
	for _, f := range files {
		n := strings.TrimSuffix(filepath.Base(f), ".fo")
		ref, mine := filepath.Join(out, n+".ref.pdf"), filepath.Join(out, n+".pdf")
		args := []string{"-Djava.awt.headless=true", "-cp", filepath.Join(libs, "*"), "org.apache.fop.cli.Main"}
		args = append(args, "-c", conf, "-fo", f, "-pdf", ref)
		if o, err := exec.Command("java", args...).CombinedOutput(); err != nil {
			os.WriteFile(filepath.Join(out, n+".ref.log"), o, 0o644)
			fmt.Printf("FOP failed on %s (see %s.ref.log)\n", n, filepath.Join(out, n))
		}
		if err := run(bin, "-q", "-fo", f, "-pdf", mine); err != nil {
			fmt.Printf("%-22s fop-go failed: %v\n", n, err)
			continue
		}
		o, _ := exec.Command(cmpBin, "words", mine, ref).Output()
		lines := strings.Split(strings.TrimSpace(string(o)), "\n")
		if len(lines) > 2 {
			lines = lines[len(lines)-2:]
		}
		fmt.Printf("%-22s %s\n", n, strings.Join(lines, " "))
	}
}

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stderr = os.Stderr
	return c.Run()
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "fidelity:", err)
		os.Exit(1)
	}
}

// fopConfig maps the font families fop-go resolves to its bundled Liberation
// fonts to the same files in FOP.
func fopConfig() string {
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
			path, err := filepath.Abs(filepath.Join("internal/font/data", fam.file+"-"+st.suffix+".ttf"))
			must(err)
			fmt.Fprintf(&sb, "<font kerning=\"yes\" embed-url=\"file://%s\">", filepath.ToSlash(path))
			for _, n := range fam.names {
				fmt.Fprintf(&sb, "<font-triplet name=%q style=%q weight=%q/>", n, st.style, st.weight)
			}
			sb.WriteString("</font>\n")
		}
	}
	sb.WriteString("</fonts></renderer></renderers></fop>\n")
	return sb.String()
}
