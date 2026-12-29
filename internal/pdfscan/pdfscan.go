// Package pdfscan extracts text origins from PDF page content streams. It
// understands q/Q/cm/BT/Tm/Td/Tf and is meant for comparing PDFs produced by
// fop-go, Apache FOP, Flying Saucer + iText and similar writers.
package pdfscan

import (
	"bytes"
	"compress/zlib"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
)

// Text is one text-showing operation: the origin on the PDF page (y up), the
// font size and the full text matrix.
type Text struct {
	X, Y, Size float64
	M          [6]float64
}

// Streams returns the decoded content streams that contain text operators.
func Streams(pdf []byte) [][]byte {
	var res [][]byte
	rest := pdf
	for {
		i := bytes.Index(rest, []byte("stream"))
		if i < 0 {
			break
		}
		// skip "endstream" occurrences
		if i >= 3 && string(rest[i-3:i]) == "end" {
			rest = rest[i+6:]
			continue
		}
		s := i + 6
		if s < len(rest) && rest[s] == '\r' {
			s++
		}
		if s < len(rest) && rest[s] == '\n' {
			s++
		}
		e := bytes.Index(rest[s:], []byte("endstream"))
		if e < 0 {
			break
		}
		body := rest[s : s+e]
		rest = rest[s+e+9:]
		var data []byte
		if zr, err := zlib.NewReader(bytes.NewReader(body)); err == nil {
			if d, err := io.ReadAll(zr); err == nil {
				data = d
			}
		}
		if data == nil {
			if bytes.Contains(body, []byte("BT")) && bytes.Contains(body, []byte("ET")) {
				data = body
			} else {
				continue
			}
		}
		if bytes.Contains(data, []byte("BT")) && bytes.Contains(data, []byte("Tf")) {
			res = append(res, data)
		}
	}
	return res
}

var tokRe = regexp.MustCompile(`\[[^\]]*\]|<[0-9A-Fa-f]*>|\([^)]*\)|/[^\s/\[\]()<>]+|[^\s/\[\]()<>]+`)

func mul(a, b [6]float64) [6]float64 {
	return [6]float64{
		a[0]*b[0] + a[1]*b[2], a[0]*b[1] + a[1]*b[3], a[2]*b[0] + a[3]*b[2], a[2]*b[1] + a[3]*b[3],
		a[4]*b[0] + a[5]*b[2] + b[4], a[4]*b[1] + a[5]*b[3] + b[5],
	}
}

// BlankStrings replaces every string of a content stream by an empty one, so
// that the bytes of the strings are not mistaken for operators.
func BlankStrings(stream []byte) []byte {
	out := make([]byte, 0, len(stream))
	depth := 0
	for i := 0; i < len(stream); i++ {
		c := stream[i]
		switch {
		case depth > 0 && c == '\\':
			i++
		case c == '(':
			if depth++; depth == 1 {
				out = append(out, '(')
			}
		case c == ')' && depth > 0:
			if depth--; depth == 0 {
				out = append(out, ')')
			}
		case depth == 0:
			out = append(out, c)
		}
	}
	return out
}

// Run interprets one content stream.
func Run(stream []byte) []Text {
	texts, _ := interpret(stream)
	return texts
}

// interpret returns the texts and the bounding boxes of the images that are not clipped away.
func interpret(stream []byte) (texts []Text, images []Shape) {
	texts, images, _ = interpretAll(stream)
	return texts, images
}

// interpretAll also returns the bounding boxes of the visible painted paths,
// one for every subpath.
func interpretAll(stream []byte) (texts []Text, images, paths []Shape) {
	toks := tokRe.FindAll(BlankStrings(stream), -1)
	ctm := [6]float64{1, 0, 0, 1, 0, 0}
	tm := ctm
	var stack [][6]float64
	var st [][]byte
	var out []Text
	size := 0.0
	intext := false
	num := func(k int) float64 { // k-th token from the end
		if len(st) < k {
			return 0
		}
		f, _ := strconv.ParseFloat(string(st[len(st)-k]), 64)
		return f
	}
	six := func() [6]float64 {
		var a [6]float64
		for i := 0; i < 6; i++ {
			a[i] = num(6 - i)
		}
		return a
	}
	// the bounding box of the clip area, to leave out images nobody can see
	clip := Shape{-1e9, -1e9, 1e9, 1e9}
	var clips, path []Shape
	clipping := false
	var subs []int // start of the subpaths in path
	lw := 1.0
	var lws []float64
	point := func(x, y float64) {
		px, py := x*ctm[0]+y*ctm[2]+ctm[4], x*ctm[1]+y*ctm[3]+ctm[5]
		path = append(path, Shape{px, py, px, py})
	}
	bounds := func(ps []Shape) Shape {
		b := ps[0]
		for _, q := range ps[1:] {
			b = Shape{min(b[0], q[0]), min(b[1], q[1]), max(b[2], q[2]), max(b[3], q[3])}
		}
		return b
	}
	cut := func(b Shape) Shape {
		return Shape{max(b[0], clip[0]), max(b[1], clip[1]), min(b[2], clip[2]), min(b[3], clip[3])}
	}
	for _, t := range toks {
		switch string(t) {
		case "m", "l", "c", "v", "y":
			if string(t) == "m" {
				subs = append(subs, len(path))
			}
			point(num(2), num(1))
		case "re":
			subs = append(subs, len(path))
			point(num(4), num(3))
			point(num(4)+num(2), num(3)+num(1))
		case "W", "W*":
			clipping = true
		case "n", "f", "f*", "S", "s", "B", "b":
			if string(t) != "n" {
				for i, from := range subs {
					to := len(path)
					if i+1 < len(subs) {
						to = subs[i+1]
					}
					if from >= to {
						continue
					}
					b := bounds(path[from:to])
					if op := string(t); op == "S" || op == "s" { // a line covers its width
						if h := lw / 2 * math.Hypot(ctm[0], ctm[1]); b[3]-b[1] < b[2]-b[0] {
							b[1], b[3] = b[1]-h, b[3]+h
						} else {
							b[0], b[2] = b[0]-h, b[2]+h
						}
					}
					if b = cut(b); b[0] < b[2] && b[1] < b[3] {
						paths = append(paths, b)
					}
				}
			}
			if clipping && len(path) > 0 {
				clip = cut(bounds(path))
			}
			path, subs, clipping = nil, nil, false
		case "q":
			stack = append(stack, ctm)
			clips = append(clips, clip)
			lws = append(lws, lw)
		case "Q":
			if len(stack) > 0 {
				ctm = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				clip = clips[len(clips)-1]
				clips = clips[:len(clips)-1]
				lw = lws[len(lws)-1]
				lws = lws[:len(lws)-1]
			}
		case "w":
			lw = num(1)
		case "cm":
			ctm = mul(six(), ctm)
		case "BT":
			intext = true
			tm = [6]float64{1, 0, 0, 1, 0, 0}
		case "Tm":
			tm = six()
		case "Td":
			if intext {
				dx, dy := num(2), num(1)
				tm[4] += dx*tm[0] + dy*tm[2]
				tm[5] += dx*tm[1] + dy*tm[3]
			}
		case "Tf":
			size = num(1)
		case "Tj", "TJ":
			m := mul(tm, ctm)
			out = append(out, Text{m[4], m[5], size, m})
		case "Do":
			b := Shape{
				min(ctm[4], ctm[4]+ctm[0]), min(ctm[5], ctm[5]+ctm[3]),
				max(ctm[4], ctm[4]+ctm[0]), max(ctm[5], ctm[5]+ctm[3])}
			if b[0] < clip[2]-eps && b[2] > clip[0]+eps && b[1] < clip[3]-eps && b[3] > clip[1]+eps {
				images = append(images, b)
			}
		case "ET":
			intext = false
		}
		st = append(st, t)
		if len(st) > 12 {
			st = st[len(st)-12:]
		}
	}
	return out, images, paths
}

// Pages returns the text operations of every page content stream.
func Pages(pdf []byte) [][]Text {
	var pages [][]Text
	for _, s := range Streams(pdf) {
		pages = append(pages, Run(s))
	}
	return pages
}

// File reads a PDF and returns Pages.
func File(path string) ([][]Text, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Pages(b), nil
}

var (
	objRe      = regexp.MustCompile(`(?m)^(\d+) 0 obj\b`)
	kidsRe     = regexp.MustCompile(`/Kids\s*\[([^\]]*)\]`)
	refRe      = regexp.MustCompile(`(\d+) 0 R`)
	contentsRe = regexp.MustCompile(`/Contents\s+(\d+) 0 R`)
	typePageRe = regexp.MustCompile(`/Type\s*/Page\b`)
)

// pageContents returns the content stream of every page, in page order.
func pageContents(pdf []byte) [][]byte {
	objs := map[string][]byte{}
	ix := objRe.FindAllSubmatchIndex(pdf, -1)
	for i, m := range ix {
		end := len(pdf)
		if i+1 < len(ix) {
			end = ix[i+1][0]
		}
		objs[string(pdf[m[2]:m[3]])] = pdf[m[1]:end]
	}
	dict := func(b []byte) []byte {
		if i := bytes.Index(b, []byte("stream")); i >= 0 {
			return b[:i]
		}
		return b
	}
	var res [][]byte
	for _, o := range objs {
		k := kidsRe.FindSubmatch(dict(o))
		if k == nil {
			continue
		}
		for _, ref := range refRe.FindAllSubmatch(k[1], -1) {
			page := dict(objs[string(ref[1])])
			if !typePageRe.Match(page) {
				continue
			}
			var data []byte
			if c := contentsRe.FindSubmatch(page); c != nil {
				data = streamData(objs[string(c[1])])
			}
			res = append(res, data)
		}
	}
	return res
}

// streamData returns the decoded data of a stream object.
func streamData(obj []byte) []byte {
	i := bytes.Index(obj, []byte("stream"))
	j := bytes.LastIndex(obj, []byte("endstream"))
	if i < 0 || j < i {
		return nil
	}
	body := bytes.TrimPrefix(bytes.TrimPrefix(obj[i+6:j], []byte("\r")), []byte("\n"))
	if zr, err := zlib.NewReader(bytes.NewReader(body)); err == nil {
		if d, _ := io.ReadAll(zr); len(d) > 0 {
			return d
		}
	}
	return body
}
