// Command fsdiff looks for differences between the HTML engine and the real
// Flying Saucer: it renders random documents with both, compares where every
// piece of text and every rectangle ends up, and shrinks each mismatch to a
// small example.
//
//	(cd java-service && mvn -B package)
//	go run ./tools/fsdiff [-n 500] [-seed 1] [-out dir] [-keep 10]
//	go run ./tools/fsdiff [-save | -golden] file.html ...
//
// With file arguments only those files are compared. The reference of
// name.html is taken from name.golden or name.ref.pdf when that exists,
// otherwise java is needed. -save writes these PDFs, -golden the positions (the
// tests of internal/xhr use them).
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ProDGG/fop-go/internal/font"
	"github.com/ProDGG/fop-go/internal/pdfscan"
	"github.com/ProDGG/fop-go/internal/xhr"
	"github.com/ProDGG/fop-go/xmldom"

	_ "github.com/ProDGG/fop-go" // installs the SVG loader
)

const fontDir = "internal/font/data"

func main() {
	n := flag.Int("n", 500, "number of random documents")
	seed := flag.Int64("seed", 1, "random seed of the first document")
	out := flag.String("out", filepath.Join(os.TempDir(), "fsdiff"), "output directory")
	keep := flag.Int("keep", 10, "stop after this many mismatches")
	jar := flag.String("jar", "java-service/target/report-service.jar", "report-service.jar")
	limit := flag.Duration("time", 10*time.Minute, "stop after this long")
	only := flag.String("only", "", "restrict the generator to these comma-separated features ("+strings.Join(featureNames(), ",")+")")
	save := flag.Bool("save", false, "write the reference rendering of each file to name.ref.pdf")
	golden := flag.Bool("golden", false, "write the positions in the reference rendering of each file to name.golden")
	corpus := flag.String("corpus", "", "write the random documents and their references to this directory instead of comparing")
	flag.Parse()
	must(os.MkdirAll(*out, 0o755))
	ref := &reference{jar: *jar}
	fonts, err := loadFonts()
	must(err)
	c := &comparer{ref: ref, fonts: fonts, dir: *out}

	if flag.NArg() > 0 {
		bad := 0
		for _, f := range flag.Args() {
			src, err := os.ReadFile(f)
			must(err)
			base := strings.TrimSuffix(f, filepath.Ext(f))
			c.stored = nil
			if !*save && !*golden {
				if b, err := os.ReadFile(base + ".golden"); err == nil {
					c.stored = pdfscan.Parse(string(b))
				} else if b, err := os.ReadFile(base + ".ref.pdf"); err == nil {
					c.stored = pdfscan.Read(b)
				}
			}
			d := c.diff(string(src))
			if *save {
				must(os.WriteFile(base+".ref.pdf", c.want, 0o644))
			}
			if *golden {
				must(os.WriteFile(base+".golden", []byte(pdfscan.Format(pdfscan.Read(c.want))), 0o644))
			}
			if d == "" {
				d = "same"
			} else {
				bad++
			}
			fmt.Printf("%s: %s\n", f, d)
		}
		if bad > 0 {
			os.Exit(1)
		}
		return
	}

	if *corpus != "" {
		must(os.MkdirAll(*corpus, 0o755))
		for i := int64(0); i < int64(*n); i++ {
			html := newGenerator(*seed+i, *only).document().String()
			pdf, err := ref.render(html, *out)
			if err != nil {
				continue // refused by Flying Saucer
			}
			name := filepath.Join(*corpus, fmt.Sprintf("%05d", *seed+i))
			must(os.WriteFile(name+".html", []byte(html), 0o644))
			must(os.WriteFile(name+".golden", []byte(pdfscan.Format(pdfscan.Read(pdf))), 0o644))
		}
		return
	}

	start, found, done := time.Now(), 0, 0
	for i := int64(0); i < int64(*n) && found < *keep && time.Since(start) < *limit; i++ {
		g := newGenerator(*seed+i, *only)
		doc := g.document()
		done++
		d := c.diff(doc.String())
		if d == "" {
			continue
		}
		found++
		c.shrink(doc, start.Add(*limit))
		html := doc.String()
		name := filepath.Join(*out, fmt.Sprintf("seed%d", *seed+i))
		must(os.WriteFile(name+".html", []byte(html), 0o644))
		fmt.Printf("== seed %d: %s\n   -> %s.html: %s\n%s\n", *seed+i, d, name, c.diff(html), html)
	}
	fmt.Printf("%d documents, %d mismatches, %s\n", done, found, time.Since(start).Round(time.Second))
	if found > 0 {
		os.Exit(1)
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "fsdiff:", err)
		os.Exit(2)
	}
}

func loadFonts() ([]xhr.FontData, error) {
	var res []xhr.FontData
	for _, s := range []string{"Regular", "Bold", "Italic", "BoldItalic"} {
		b, err := os.ReadFile(filepath.Join(fontDir, "LiberationSans-"+s+".ttf"))
		if err != nil {
			return nil, err
		}
		ft, err := font.Parse(b)
		if err != nil {
			return nil, err
		}
		res = append(res, xhr.FontData{Family: "Arial", Font: ft})
	}
	return res, nil
}

// reference is reportsvc.Batch, started on first use.
type reference struct {
	jar string
	in  io.Writer
	out *bufio.Reader
}

func (r *reference) start() error {
	if r.in != nil {
		return nil
	}
	jar := r.jar
	if _, err := os.Stat(jar); err != nil {
		return fmt.Errorf("%w (build it with: cd java-service && mvn -B package)", err)
	}
	cmd := exec.Command("java", "-Djava.awt.headless=true",
		"-Duser.language=en", "-Duser.country=GB", // the default paper size depends on the locale
		"-cp", jar, "reportsvc.Batch", fontDir)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	r.in, r.out = in, bufio.NewReader(out)
	return cmd.Start()
}

func (r *reference) render(html, dir string) ([]byte, error) {
	must(r.start())
	src, dst := filepath.Join(dir, "case.html"), filepath.Join(dir, "case.ref.pdf")
	if err := os.WriteFile(src, []byte(html), 0o644); err != nil {
		return nil, err
	}
	fmt.Fprintf(r.in, "%s\t%s\n", src, dst)
	ans, err := r.out.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if ans = strings.TrimSpace(ans); ans != "ok" {
		return nil, fmt.Errorf("%s", ans)
	}
	return os.ReadFile(dst)
}

type comparer struct {
	ref   *reference
	fonts []xhr.FontData
	dir   string

	stored []pdfscan.Content // reference to use instead of rendering one
	want   []byte            // the last reference that was rendered
}

// diff describes the first difference between the two renderings ("" = same).
// Documents the reference refuses are not compared.
func (c *comparer) diff(html string) string {
	want := c.stored
	if want == nil {
		pdf, err := c.ref.render(html, c.dir)
		if err != nil {
			return ""
		}
		c.want, want = pdf, pdfscan.Read(pdf)
	}
	doc, err := xmldom.ParseString(html)
	if err != nil {
		return "go: " + err.Error()
	}
	type result struct {
		pdf []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		p, err := xhr.Render(doc, xhr.Options{Fonts: c.fonts, MaxPages: 2000, MarginBlanks: true})
		ch <- result{p, err}
	}()
	var got []byte
	select {
	case r := <-ch:
		if r.err != nil {
			return "go: " + r.err.Error()
		}
		got = r.pdf
	case <-time.After(20 * time.Second):
		return "go: hang"
	}
	_ = os.WriteFile(filepath.Join(c.dir, "case.pdf"), got, 0o644)
	return pdfscan.Diff(pdfscan.Read(got), want)
}

var kindRe = regexp.MustCompile(`[\d.-]+|\[.*?\]`)

// kindOf strips the numbers of a difference, so that shrinking does not drift
// to another defect.
func kindOf(diff string) string { return kindRe.ReplaceAllString(diff, "") }

// shrink removes nodes and declarations as long as the documents still differ.
func (c *comparer) shrink(doc *document, deadline time.Time) {
	kind := kindOf(c.diff(doc.String()))
	differs := func() bool { return kindOf(c.diff(doc.String())) == kind }
	for changed := true; changed && time.Now().Before(deadline); {
		changed = false
		for _, undo := range doc.reductions() {
			restore := undo()
			if restore == nil {
				continue
			}
			if differs() {
				changed = true
			} else {
				restore()
			}
		}
	}
}
