// Command fsdiff looks for differences between the HTML engine and the real
// Flying Saucer: it renders random documents with both, compares where every
// piece of text and every rectangle ends up, and shrinks each mismatch to a
// small example.
//
//	(cd java-service && mvn -B package)
//	go run ./tools/fsdiff [-n 500] [-seed 1] [-out dir] [-keep 10] [file.html ...]
//
// With file arguments only those files are compared. Needs java.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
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
	flag.Parse()
	must(os.MkdirAll(*out, 0o755))
	ref, err := startReference(*jar)
	must(err)
	fonts, err := loadFonts()
	must(err)
	c := &comparer{ref: ref, fonts: fonts, dir: *out}

	if flag.NArg() > 0 {
		bad := 0
		for _, f := range flag.Args() {
			src, err := os.ReadFile(f)
			must(err)
			d := c.diff(string(src))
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

// reference is a running reportsvc.Batch.
type reference struct {
	in  io.Writer
	out *bufio.Reader
}

func startReference(jar string) (*reference, error) {
	if _, err := os.Stat(jar); err != nil {
		return nil, fmt.Errorf("%w (build it with: cd java-service && mvn -B package)", err)
	}
	cmd := exec.Command("java", "-Djava.awt.headless=true",
		"-Duser.language=en", "-Duser.country=GB", // the default paper size depends on the locale
		"-cp", jar, "reportsvc.Batch", fontDir)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	return &reference{in, bufio.NewReader(out)}, cmd.Start()
}

func (r *reference) render(html, dir string) ([]byte, error) {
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
}

// diff describes the first difference between the two renderings ("" = same).
// Documents the reference refuses are not compared.
func (c *comparer) diff(html string) string {
	want, err := c.ref.render(html, c.dir)
	if err != nil {
		return ""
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
		p, err := xhr.Render(doc, xhr.Options{Fonts: c.fonts, MaxPages: 2000})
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
	gs, ws := pageStreams(got), pageStreams(want)
	sheet := mediaBox(want)
	if len(gs) != len(ws) {
		return fmt.Sprintf("%d pages, want %d", len(gs), len(ws))
	}
	for i := range gs {
		if d := compareText(textsOn(sheet, gs[i]), textsOn(sheet, ws[i])); d != "" {
			return fmt.Sprintf("page %d: %s", i+1, d)
		}
		if d := compareRects(rectsOn(sheet, gs[i]), rectsOn(sheet, ws[i])); d != "" {
			return fmt.Sprintf("page %d: %s", i+1, d)
		}
	}
	return ""
}

// pageStreams returns the content streams that are not fonts, images or CMaps.
func pageStreams(pdf []byte) [][]byte {
	return pdfscan.Streams(pdf)
}

var mediaBoxRe = regexp.MustCompile(`/MediaBox ?\[\S+ \S+ (\S+?) (\S+?)\]`)

func mediaBox(pdf []byte) rect {
	r := rect{0, 0, 1e9, 1e9}
	if m := mediaBoxRe.FindSubmatch(pdf); m != nil {
		r[2], _ = strconv.ParseFloat(string(m[1]), 64)
		r[3], _ = strconv.ParseFloat(string(m[2]), 64)
	}
	return r
}

// textsOn and rectsOn leave out what is painted beside the sheet.
func textsOn(sheet rect, stream []byte) []pdfscan.Text {
	var res []pdfscan.Text
	for _, t := range pdfscan.Run(stream) {
		if t.X < sheet[2] && t.Y > sheet[1]-t.Size && t.Y < sheet[3]+t.Size {
			res = append(res, t)
		}
	}
	return res
}

func rectsOn(sheet rect, stream []byte) []rect {
	var res []rect
	for _, r := range rects(stream) {
		if r[0] < sheet[2] && r[2] > sheet[0] && r[1] < sheet[3] && r[3] > sheet[1] {
			res = append(res, r)
		}
	}
	return res
}

const eps = 0.06

func compareText(got, want []pdfscan.Text) string {
	key := func(t []pdfscan.Text) {
		sort.SliceStable(t, func(i, j int) bool {
			if math.Abs(t[i].Y-t[j].Y) > eps {
				return t[i].Y > t[j].Y
			}
			return t[i].X < t[j].X
		})
	}
	key(got)
	key(want)
	for i := 0; i < len(got) && i < len(want); i++ {
		g, w := got[i], want[i]
		if math.Abs(g.X-w.X) > eps || math.Abs(g.Y-w.Y) > eps || math.Abs(g.Size-w.Size) > eps {
			return fmt.Sprintf("text %d at (%.2f, %.2f) size %.2f, want (%.2f, %.2f) size %.2f", i, g.X, g.Y, g.Size, w.X, w.Y, w.Size)
		}
	}
	if len(got) != len(want) {
		return fmt.Sprintf("%d text operations, want %d", len(got), len(want))
	}
	return ""
}

type rect [4]float64

var rectRe = regexp.MustCompile(`(-?[\d.]+) (-?[\d.]+) (-?[\d.]+) (-?[\d.]+) re|(-?[\d.]+) (-?[\d.]+) (?:m|l)\b|\b(f|S|W|n)\b\*?`)

// rects returns the bounding box of every painted path, in painting order.
func rects(stream []byte) []rect {
	var res []rect
	cur, open, clip := rect{}, false, false
	add := func(x, y float64) {
		if !open {
			cur, open = rect{x, y, x, y}, true
			return
		}
		cur[0], cur[1] = math.Min(cur[0], x), math.Min(cur[1], y)
		cur[2], cur[3] = math.Max(cur[2], x), math.Max(cur[3], y)
	}
	num := func(b []byte) float64 { f, _ := strconv.ParseFloat(string(b), 64); return f }
	for _, m := range rectRe.FindAllSubmatch(bytes.ReplaceAll(pdfscan.BlankStrings(stream), []byte("\n"), []byte(" ")), -1) {
		switch {
		case m[1] != nil:
			x, y, w, h := num(m[1]), num(m[2]), num(m[3]), num(m[4])
			add(x, y)
			add(x+w, y+h)
		case m[5] != nil:
			add(num(m[5]), num(m[6]))
		case m[7][0] == 'W':
			clip = true
		default:
			line := m[7][0] == 'S'
			if open && !clip && (line || cur[2]-cur[0] > 0.001 && cur[3]-cur[1] > 0.001) {
				res = append(res, cur)
			}
			open, clip = false, false
		}
	}
	return res
}

func compareRects(got, want []rect) string {
	for i := 0; i < len(got) && i < len(want); i++ {
		for k := range got[i] {
			if math.Abs(got[i][k]-want[i][k]) > eps {
				return fmt.Sprintf("shape %d %.2f, want %.2f", i, got[i], want[i])
			}
		}
	}
	if len(got) != len(want) {
		return fmt.Sprintf("%d shapes, want %d", len(got), len(want))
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
