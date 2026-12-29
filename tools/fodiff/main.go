// Command fodiff looks for differences between the XSL-FO engine and Apache FOP:
// it renders random documents with both, compares the position of every word
// and every painted shape, and shrinks each mismatch to a small example.
//
//	FOPLIBS=/path/to/fop/lib go run ./tools/fodiff [-n 500] [-seed 1] [-out dir] [-keep 10]
//	FOPLIBS=/path/to/fop/lib go run ./tools/fodiff [-save] [-golden] file.fo ...
//
// With file arguments only those files are compared; name.ref.pdf is used
// instead of FOP when it exists, -save writes it. -golden writes the positions of
// everything in the documents that come out the same to name.golden, for
// TestApacheFOPCases. Needs java and poppler-utils.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"html"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	fop "github.com/ProDGG/fop-go"
	"github.com/ProDGG/fop-go/internal/fopconf"
	"github.com/ProDGG/fop-go/internal/pdfscan"
)

func main() {
	n := flag.Int("n", 500, "number of random documents")
	seed := flag.Int64("seed", 1, "random seed of the first document")
	out := flag.String("out", filepath.Join(os.TempDir(), "fodiff"), "output directory")
	keep := flag.Int("keep", 10, "stop after this many mismatches")
	limit := flag.Duration("time", 10*time.Minute, "stop after this long")
	noShrink := flag.Bool("noshrink", false, "do not simplify mismatches, only list them")
	shapes := flag.Bool("shapes", true, "compare borders, backgrounds and images too")
	save := flag.Bool("save", false, "write the reference rendering of each file to name.ref.pdf")
	golden := flag.Bool("golden", false, "write the positions in each file that is the same to name.golden")
	only := flag.String("only", "", "restrict the generator to these comma-separated features ("+strings.Join(featureNames(), ",")+")")
	flag.Parse()
	must(os.MkdirAll(*out, 0o755))
	c := &comparer{ref: &reference{}, dir: *out, shapes: *shapes}

	if flag.NArg() > 0 {
		bad := 0
		for _, f := range flag.Args() {
			src, err := os.ReadFile(f)
			must(err)
			base := strings.TrimSuffix(f, filepath.Ext(f))
			c.stored = ""
			if _, err := os.Stat(base + ".ref.pdf"); err == nil && !*save {
				c.stored = base + ".ref.pdf"
			}
			c.base = filepath.Dir(f)
			d := c.diff(string(src))
			if *save {
				b, err := os.ReadFile(filepath.Join(*out, "case.ref.pdf"))
				must(err)
				must(os.WriteFile(base+".ref.pdf", b, 0o644))
			}
			if c.refused {
				d = "refused by FOP"
				bad++
			} else if d == "" {
				d = "same"
				if *golden {
					b, err := os.ReadFile(filepath.Join(*out, "case.pdf"))
					must(err)
					must(os.WriteFile(base+".golden", []byte(pdfscan.Format(pdfscan.Read(b))), 0o644))
				}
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

	start, found, done, lost := time.Now(), 0, 0, 0
	for i := int64(0); i < int64(*n) && found < *keep && time.Since(start) < *limit; i++ {
		doc := newGenerator(*seed+i, *only).document()
		d := c.diff(doc.String())
		if c.refused {
			continue
		}
		done++
		if d == "" {
			continue
		}
		if c.lost {
			fmt.Printf("seed %d: %s\n", *seed+i, d)
			lost++
			continue
		}
		found++
		if *noShrink {
			fmt.Printf("seed %d: %s\n", *seed+i, d)
			continue
		}
		c.shrink(doc, start.Add(*limit))
		fo := doc.String()
		name := filepath.Join(*out, fmt.Sprintf("seed%d", *seed+i))
		must(os.WriteFile(name+".fo", []byte(fo), 0o644))
		fmt.Printf("== seed %d: %s\n   -> %s.fo: %s\n%s\n", *seed+i, d, name, c.diff(fo), fo)
	}
	fmt.Printf("%d documents, %d mismatches, %d with text lost by FOP, %s\n", done, found, lost, time.Since(start).Round(time.Second))
	if found > 0 {
		os.Exit(1)
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "fodiff:", err)
		os.Exit(2)
	}
}

// reference is FopBatch.java, started on first use.
type reference struct {
	in  io.Writer
	out *bufio.Reader
}

func (r *reference) start(dir string) error {
	if r.in != nil {
		return nil
	}
	libs := os.Getenv("FOPLIBS")
	if st, err := os.Stat(libs); libs == "" || err != nil || !st.IsDir() {
		return fmt.Errorf("set FOPLIBS to a directory with the Apache FOP jars")
	}
	conf := filepath.Join(dir, "fop.xconf")
	xml, err := fopconf.Liberation("internal/font/data")
	if err != nil {
		return err
	}
	if err := os.WriteFile(conf, []byte(xml), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("java", "-Djava.awt.headless=true", "-cp", filepath.Join(libs, "*"), "tools/fodiff/FopBatch.java", conf)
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

func (r *reference) render(src, dst, dir string) error {
	must(r.start(dir))
	fmt.Fprintf(r.in, "%s\t%s\n", src, dst)
	ans, err := r.out.ReadString('\n')
	must(err)
	if ans = strings.TrimSpace(ans); ans != "ok" {
		return fmt.Errorf("%s", ans)
	}
	return nil
}

type comparer struct {
	ref     *reference
	dir     string
	base    string // directory of images
	stored  string // reference PDF to use instead of rendering one
	shapes  bool
	refused bool // FOP rejected the last document
	lost    bool // FOP dropped text from it: not a mismatch to be fixed
}

// diff describes the first difference between the two renderings ("" = same).
// Documents the reference refuses are not compared.
func (c *comparer) diff(fo string) string {
	src, ref, mine := filepath.Join(c.dir, "case.fo"), filepath.Join(c.dir, "case.ref.pdf"), filepath.Join(c.dir, "case.pdf")
	if c.base != "" {
		src = filepath.Join(c.base, ".case.fo")
		defer os.Remove(src)
	}
	must(os.WriteFile(src, []byte(fo), 0o644))
	c.refused, c.lost = false, false
	if c.stored != "" {
		ref = c.stored
	} else if err := c.ref.render(src, ref, c.dir); err != nil {
		c.refused = true
		return ""
	}
	type result struct {
		pdf []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		var buf bytes.Buffer
		err := fop.RenderFO(strings.NewReader(fo), &buf, fop.Options{NoSystemFonts: true, MaxPages: 2000, BaseDir: c.base})
		ch <- result{buf.Bytes(), err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return "go: " + strings.SplitN(r.err.Error(), "\n", 2)[0]
		}
		must(os.WriteFile(mine, r.pdf, 0o644))
	case <-time.After(20 * time.Second):
		return "go: hang"
	}
	want := make(chan [][]word)
	go func() { want <- words(ref) }()
	g, w := words(mine), <-want
	if d := diffWords(g, w); d != "" || !c.shapes {
		if a, b, n := letters(g), letters(w), flowLetters(fo); d != "" && b < n*98/100 && n*98/100 <= a {
			c.lost = true
			d = fmt.Sprintf("FOP loses text, %d letters of %d; %s", n-b, n, d)
		}
		return d
	}
	a, err := os.ReadFile(mine)
	must(err)
	b, err := os.ReadFile(ref)
	must(err)
	return diffShapes(pdfscan.PageShapes(a), pdfscan.PageShapes(b))
}

// letterCount leaves out hyphens, which pdftotext drops at line ends.
func letterCount(s string) int { return utf8.RuneCountInString(s) - strings.Count(s, "-") }

// letters counts the characters on all pages.
func letters(pages [][]word) (n int) {
	for _, p := range pages {
		for _, w := range p {
			n += letterCount(w.text)
		}
	}
	return
}

var (
	staticRe = regexp.MustCompile(`(?s)<fo:static-content.*?</fo:static-content>`)
	tagRe    = regexp.MustCompile(`(?s)<[^>]*>`)
)

// flowLetters counts the characters of the text in the flows of a document.
func flowLetters(fo string) (n int) {
	for _, f := range strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(staticRe.ReplaceAllString(fo, " "), " "))) {
		n += letterCount(f)
	}
	return
}

type word struct {
	text   string
	x0, y1 float64
	x1, y0 float64
}

var (
	ascentRe  = regexp.MustCompile(`/Ascent \d{3}\b`)
	descentRe = regexp.MustCompile(`/Descent -\d{3}\b`)
)

var wordRe = regexp.MustCompile(`<word xMin="([\d.-]+)" yMin="([\d.-]+)" xMax="([\d.-]+)" yMax="([\d.-]+)">(.*)</word>`)

// words returns the words of every page as reported by pdftotext -bbox.
func words(path string) [][]word {
	// the boxes pdftotext reports depend on the ascent and descent written into
	// the font descriptors, which are no part of the layout: make them equal
	b, err := os.ReadFile(path)
	must(err)
	b = ascentRe.ReplaceAll(b, []byte("/Ascent 900"))
	b = descentRe.ReplaceAll(b, []byte("/Descent -200"))
	same := strings.TrimSuffix(path, ".pdf") + ".words.pdf"
	must(os.WriteFile(same, b, 0o644))
	defer os.Remove(same)
	out, err := exec.Command("pdftotext", "-bbox", same, "-").Output()
	must(err)
	var pages [][]word
	for _, ln := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(ln), "<page") {
			pages = append(pages, nil)
		}
		if m := wordRe.FindStringSubmatch(ln); m != nil && len(pages) > 0 {
			f := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
			p := &pages[len(pages)-1]
			*p = append(*p, word{text: html.UnescapeString(m[5]), x0: f(m[1]), y0: f(m[2]), x1: f(m[3]), y1: f(m[4])})
		}
	}
	for i, p := range pages {
		sort.SliceStable(p, func(i, j int) bool {
			if math.Abs(p[i].y1-p[j].y1) > 0.3 {
				return p[i].y1 < p[j].y1
			}
			return p[i].x0 < p[j].x0
		})
		// where a word ends is pdftotext's guess: join what is close together
		var l []word
		for _, w := range p {
			if n := len(l); n > 0 && math.Abs(l[n-1].y1-w.y1) < 0.3 && w.x0-l[n-1].x1 < 1.3 && w.x0-l[n-1].x1 > -1.5 {
				l[n-1].text += w.text
				l[n-1].x1 = w.x1
				continue
			}
			l = append(l, w)
		}
		pages[i] = l
	}
	return pages
}

func diffWords(got, want [][]word) string {
	if len(got) != len(want) {
		return fmt.Sprintf("%d pages, want %d", len(got), len(want))
	}
	for p := range got {
		for i := 0; i < len(got[p]) && i < len(want[p]); i++ {
			g, w := got[p][i], want[p][i]
			if g.text != w.text {
				return fmt.Sprintf("page %d: word %d %q at (%.2f, %.2f), want %q at (%.2f, %.2f)", p+1, i, g.text, g.x0, g.y1, w.text, w.x0, w.y1)
			}
			if math.Abs(g.x0-w.x0) > 0.2 || math.Abs(g.x1-w.x1) > 0.2 {
				return fmt.Sprintf("page %d: x of word %q %.2f..%.2f, want %.2f..%.2f (y %.2f, want %.2f)", p+1, g.text, g.x0, g.x1, w.x0, w.x1, g.y1, w.y1)
			}
			if math.Abs(g.y1-w.y1) > 0.05 {
				return fmt.Sprintf("page %d: y of word %q %.2f, want %.2f (off by %.2f)", p+1, g.text, g.y1, w.y1, g.y1-w.y1)
			}
		}
		if len(got[p]) != len(want[p]) {
			return fmt.Sprintf("page %d: %d words, want %d", p+1, len(got[p]), len(want[p]))
		}
	}
	return ""
}

func diffShapes(got, want [][]pdfscan.Shape) string {
	for p := 0; p < len(got) && p < len(want); p++ {
		if len(got[p]) != len(want[p]) {
			return fmt.Sprintf("page %d: %d shapes, want %d", p+1, len(got[p]), len(want[p]))
		}
		for i := range got[p] {
			for k := range got[p][i] {
				if math.Abs(got[p][i][k]-want[p][i][k]) > 0.1 {
					return fmt.Sprintf("page %d: shape %d %.2f, want %.2f", p+1, i, got[p][i], want[p][i])
				}
			}
		}
	}
	return ""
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
