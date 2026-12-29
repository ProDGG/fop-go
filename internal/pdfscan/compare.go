package pdfscan

import (
	"bytes"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Shape is the bounding box of a painted path: x0, y0, x1, y1.
type Shape [4]float64

// Content is what a page shows, without anything beside the sheet: the texts
// from top to bottom, the shapes and the images in painting order.
type Content struct {
	Texts  []Text
	Shapes []Shape
	Images []Shape
}

// eps is the tolerance of comparisons in points.
const eps = 0.06

var mediaBoxRe = regexp.MustCompile(`/MediaBox ?\[\S+ \S+ (\S+?) (\S+?)\]`)

// Read returns the content of all pages that show text.
func Read(pdf []byte) []Content {
	w, h := 1e9, 1e9
	if m := mediaBoxRe.FindSubmatch(pdf); m != nil {
		w, _ = strconv.ParseFloat(string(m[1]), 64)
		h, _ = strconv.ParseFloat(string(m[2]), 64)
	}
	var pages []Content
	for _, s := range Streams(pdf) {
		var c Content
		texts, images := interpret(s)
		on := func(r Shape) bool { return r[0] < w && r[2] > 0 && r[1] < h && r[3] > 0 }
		for _, r := range images {
			if on(r) {
				c.Images = append(c.Images, r)
			}
		}
		for _, t := range texts {
			if t.X < w && t.Y > -t.Size && t.Y < h+t.Size {
				c.Texts = append(c.Texts, t)
			}
		}
		sort.SliceStable(c.Texts, func(i, j int) bool {
			a, b := c.Texts[i], c.Texts[j]
			if math.Abs(a.Y-b.Y) > eps {
				return a.Y > b.Y
			}
			return a.X < b.X
		})
		for _, r := range Shapes(s) {
			if on(r) {
				c.Shapes = append(c.Shapes, r)
			}
		}
		pages = append(pages, c)
	}
	return pages
}

var pathRe = regexp.MustCompile(`(-?[\d.]+) (-?[\d.]+) (-?[\d.]+) (-?[\d.]+) re|(-?[\d.]+) (-?[\d.]+) (?:m|l)\b|\b(f|S|W|n)\b\*?`)

// Shapes returns the paths a content stream paints (not the clip paths).
func Shapes(stream []byte) []Shape {
	var res []Shape
	cur, open, clip := Shape{}, false, false
	add := func(x, y float64) {
		if !open {
			cur, open = Shape{x, y, x, y}, true
			return
		}
		cur[0], cur[1] = math.Min(cur[0], x), math.Min(cur[1], y)
		cur[2], cur[3] = math.Max(cur[2], x), math.Max(cur[3], y)
	}
	num := func(b []byte) float64 { f, _ := strconv.ParseFloat(string(b), 64); return f }
	for _, m := range pathRe.FindAllSubmatch(bytes.ReplaceAll(BlankStrings(stream), []byte("\n"), []byte(" ")), -1) {
		switch {
		case m[1] != nil:
			x, y := num(m[1]), num(m[2])
			add(x, y)
			add(x+num(m[3]), y+num(m[4]))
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

// Diff describes the first difference between two documents ("" = same).
func Diff(got, want []Content) string {
	if len(got) != len(want) {
		return fmt.Sprintf("%d pages, want %d", len(got), len(want))
	}
	differ := func(a, b float64) bool { return math.Abs(a-b) > eps }
	for p := range got {
		g, w := got[p], want[p]
		for i := 0; i < len(g.Texts) && i < len(w.Texts); i++ {
			a, b := g.Texts[i], w.Texts[i]
			if differ(a.X, b.X) || differ(a.Y, b.Y) || differ(a.Size, b.Size) {
				return fmt.Sprintf("page %d: text %d at (%.2f, %.2f) size %.2f, want (%.2f, %.2f) size %.2f", p+1, i, a.X, a.Y, a.Size, b.X, b.Y, b.Size)
			}
		}
		if len(g.Texts) != len(w.Texts) {
			return fmt.Sprintf("page %d: %d text operations, want %d", p+1, len(g.Texts), len(w.Texts))
		}
		for _, k := range []struct {
			name      string
			got, want []Shape
		}{{"shape", g.Shapes, w.Shapes}, {"image", g.Images, w.Images}} {
			for i := 0; i < len(k.got) && i < len(k.want); i++ {
				for j := range k.got[i] {
					if differ(k.got[i][j], k.want[i][j]) {
						return fmt.Sprintf("page %d: %s %d %.2f, want %.2f", p+1, k.name, i, k.got[i], k.want[i])
					}
				}
			}
			if len(k.got) != len(k.want) {
				return fmt.Sprintf("page %d: %d %ss, want %d", p+1, len(k.got), k.name, len(k.want))
			}
		}
	}
	return ""
}

// Format writes the content as text; Parse reads it back.
func Format(pages []Content) string {
	var sb strings.Builder
	for _, p := range pages {
		sb.WriteString("page\n")
		for _, t := range p.Texts {
			fmt.Fprintf(&sb, "t %.2f %.2f %.2f\n", t.X, t.Y, t.Size)
		}
		for _, r := range p.Shapes {
			fmt.Fprintf(&sb, "s %.2f %.2f %.2f %.2f\n", r[0], r[1], r[2], r[3])
		}
		for _, r := range p.Images {
			fmt.Fprintf(&sb, "i %.2f %.2f %.2f %.2f\n", r[0], r[1], r[2], r[3])
		}
	}
	return sb.String()
}

// Parse reads the output of Format. The result is not nil, even without pages.
func Parse(s string) []Content {
	pages := []Content{}
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Fields(ln)
		if len(f) == 0 {
			continue
		}
		if f[0] == "page" {
			pages = append(pages, Content{})
			continue
		}
		var v [4]float64
		for i := range f[1:] {
			v[i], _ = strconv.ParseFloat(f[i+1], 64)
		}
		p := &pages[len(pages)-1]
		switch f[0] {
		case "t":
			p.Texts = append(p.Texts, Text{X: v[0], Y: v[1], Size: v[2]})
		case "s":
			p.Shapes = append(p.Shapes, v)
		case "i":
			p.Images = append(p.Images, v)
		}
	}
	return pages
}

// PageShapes returns, for every page, the bounding boxes of the painted paths
// and images in user space, sorted by position. Unlike Read it includes pages
// without text and follows transformations.
func PageShapes(pdf []byte) [][]Shape {
	var res [][]Shape
	for _, s := range pageContents(pdf) {
		_, imgs, paths := interpretAll(s)
		all := append(paths, imgs...)
		sort.SliceStable(all, func(i, j int) bool {
			for k := range all[i] {
				if d := all[i][k] - all[j][k]; math.Abs(d) > 0.2 {
					return d < 0
				}
			}
			return false
		})
		res = append(res, all)
	}
	return res
}
