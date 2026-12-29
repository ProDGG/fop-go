package fo

import (
	"math"
	"strings"

	"github.com/ProDGG/fop-go/internal/font"
	"github.com/ProDGG/fop-go/internal/pdf"
)

type pendingLink struct {
	page       *pdf.Page
	x, y, w, h float64
	target     *linkTarget
}

type marker struct {
	class string
	node  *Node
}

// renderCtx draws one page.
type renderCtx struct {
	e       *Engine
	doc     *pdf.Document
	pg      *pdf.Page
	pageIdx int
	pageNum string
	pageW   float64
	pageH   float64
	region  rect // containing region of the item being drawn (for absolute positioning)
	markers []marker
	links   *[]pendingLink
}

type border struct {
	w     float64
	style string
	c     Color
}

type rect struct{ x, y, w, h float64 }

func (r *renderCtx) py(y float64) float64 { return r.pageH - y }

func (r *renderCtx) fillRect(x, y, w, h float64, c Color) {
	if w <= 0 || h <= 0 || c.A == 0 {
		return
	}
	r.pg.FillRect(x, r.py(y+h), w, h, c.R, c.G, c.B)
}

func (r *renderCtx) registerID(id string, y float64) {
	if id == "" {
		return
	}
	if _, ok := r.e.ids[id]; !ok {
		r.e.ids[id] = idInfo{page: r.pageIdx, pageNum: r.pageNum, y: r.pageH - y + 2}
	}
	// page-number-citation-last refers to the last page the id appears on
	r.e.ids[id+"\x00last"] = idInfo{page: r.pageIdx, pageNum: r.pageNum}
}

func (r *renderCtx) addMarkers(ms []*markerDef) {
	for _, m := range ms {
		r.markers = append(r.markers, marker{m.class, m.node})
	}
}

func (r *renderCtx) addLink(t *linkTarget, x, y, w, h float64) {
	*r.links = append(*r.links, pendingLink{page: r.pg, x: x, y: r.py(y + h), w: w, h: h, target: t})
}

func (r *renderCtx) clipStart(x, y, w, h float64) {
	r.pg.Save()
	r.pg.Rect(x, r.py(y+h), w, h)
	r.pg.Clip()
}

func (r *renderCtx) clipEnd() { r.pg.Restore() }

func (r *renderCtx) drawGlyphs(st *textStyle, ft *font.Font, x, baseline float64, gl []pdf.Glyph) {
	if len(gl) == 0 || ft == nil {
		return
	}
	r.pg.FillRGB(st.color.R, st.color.G, st.color.B)
	r.pg.Text(r.doc.UseFont(ft), st.size, x, r.py(baseline), gl)
}

func (r *renderCtx) drawImage(ib *imageBox, x, y float64) {
	if ib.blk != nil {
		ib.blk.render(r, x, y)
		return
	}
	vw, vh := ib.w, ib.h
	if d := ib.deco; d != nil {
		r.drawDecor(d, d.b, x, y, vw, vh)
		x, y = x+d.deco(3), y+d.deco(0)
		vw, vh = vw-d.deco(3)-d.deco(1), vh-d.deco(0)-d.deco(2)
	}
	if ib.clip {
		r.clipStart(x, y, vw, vh)
		defer r.clipEnd()
	}
	x, y = x+ib.dx, y+ib.dy
	if ib.img.svg != nil {
		r.drawSVG(ib.img.svg, x, y, ib.cw, ib.ch)
		return
	}
	im := r.e.pdfImage(r.doc, ib.img)
	r.pg.DrawImage(im, x, r.py(y+ib.ch), ib.cw, ib.ch)
}

func (e *Engine) pdfImage(doc *pdf.Document, id *imageData) *pdf.Image {
	cp := *id.img
	return doc.AddImage(id.src, &cp)
}

// border modes (BorderProps.Mode)
const (
	brSeparate = iota
	brInner    // collapsed, inside the table: each side paints its half
	brOuter    // collapsed, at the edge of the table
)

// drawBorders paints the four sides of the border box x, y, w, h the way Apache
// FOP's BorderPainter does: every side is a line clipped to a trapezoid.
func (r *renderCtx) drawBorders(x, y, w, h float64, b [4]border, mode [4]int) {
	var bw, cl [4]float64 // top, right, bottom, left
	any := false
	for i := range b {
		if b[i].w > 0 && b[i].style != "none" && b[i].style != "hidden" && b[i].style != "" {
			bw[i] = b[i].w
			any = true
			if mode[i] != brSeparate {
				cl[i] = pt(mpt(bw[i]) / 2)
			}
		}
	}
	if !any {
		return
	}
	x0, y0 := x+cl[3], y+cl[0]
	x1, y1 := x+w-cl[1], y+h-cl[2]
	for i := range b {
		if bw[i] <= 0 {
			continue
		}
		prev, next := (i+3)%4, (i+1)%4 // the sides met at the start and at the end of this one
		if i >= 2 {
			prev, next = next, prev
		}
		horz := i%2 == 0
		s0, s1 := x0, x1 // along the side, at the clip edge
		if !horz {
			s0, s1 = y0, y1
		}
		i0, i1 := s0, s1 // ... at the inner edge
		if bw[prev] > 0 {
			i0 += bw[prev] - cl[prev]
		}
		if bw[next] > 0 {
			i1 -= bw[next] - cl[next]
		}
		sign := 1.0 // direction from the outer to the inner edge
		clip := map[int]float64{0: y0, 1: x1, 2: y1, 3: x0}[i]
		if i == 1 || i == 2 {
			sign = -1
		}
		outer := clip - sign*cl[i]
		inner := outer + sign*bw[i]
		a0, a1 := s0, s1
		r.pg.Save()
		pts := [][2]float64{{s0, clip}}
		if mode[i] == brOuter {
			if mode[prev] == brOuter {
				a0 -= cl[prev]
			}
			if mode[next] == brOuter {
				a1 += cl[next]
			}
			pts = append(pts, [2]float64{a0, outer}, [2]float64{a1, outer})
		}
		pts = append(pts, [2]float64{s1, clip}, [2]float64{i1, inner}, [2]float64{i0, inner})
		for k, q := range pts {
			if !horz {
				q[0], q[1] = q[1], q[0]
			}
			if k == 0 {
				r.pg.MoveTo(q[0], r.py(q[1]))
			} else {
				r.pg.LineTo(q[0], r.py(q[1]))
			}
		}
		r.pg.ClosePath()
		r.pg.Clip()
		lo, hi := math.Min(outer, inner), math.Max(outer, inner)
		if horz {
			r.styledLine(a0, lo, a1, hi, true, b[i].style, b[i].c)
		} else {
			r.styledLine(lo, a0, hi, a1, false, b[i].style, b[i].c)
		}
		r.pg.Restore()
	}
}

// drawDecor paints the background of a block and its borders bd.
func (r *renderCtx) drawDecor(b *block, bd [4]border, x, y, w, h float64) {
	for i := range bd {
		if bd[i].style == "none" || bd[i].style == "hidden" {
			bd[i].w = 0
		}
	}
	// the background fills the padding box
	px, py := x+bd[3].w, y+bd[0].w
	pw, ph := w-bd[3].w-bd[1].w, h-bd[0].w-bd[2].w
	if b.bg.A > 0 {
		r.fillRect(px, py, pw, ph, b.bg)
	}
	if b.bgImg != nil {
		r.drawBackgroundImage(b, px, py, pw, ph)
	}
	r.drawBorders(x, y, w, h, bd, [4]int{})
}

func (r *renderCtx) drawBackgroundImage(b *block, x, y, w, h float64) {
	im := b.bgImg
	iw, ih := im.wPt, im.hPt
	if iw <= 0 || ih <= 0 {
		return
	}
	r.clipStart(x, y, w, h)
	defer r.clipEnd()
	rep := b.bgRepeat
	nx, ny := 1, 1
	if rep == "" || rep == "repeat" || rep == "repeat-x" {
		nx = int(math.Ceil(w / iw))
	}
	if rep == "" || rep == "repeat" || rep == "repeat-y" {
		ny = int(math.Ceil(h / ih))
	}
	if nx*ny > 2000 {
		nx, ny = 1, 1
	}
	pimg := r.e.pdfImage(r.doc, im)
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			r.pg.DrawImage(pimg, x+float64(i)*iw, r.py(y+float64(j+1)*ih), iw, ih)
		}
	}
}

// styledLine ports PDFGraphicsPainter.drawBorderLine2 for the dashed, dotted
// and double styles; (x1,y1)-(x2,y2) is the line's box in top-down page units.
func (r *renderCtx) styledLine(x1, y1, x2, y2 float64, horz bool, style string, c Color) {
	w, h := x2-x1, y2-y1
	stroke := func(ax, ay, bx, by float64) {
		r.pg.MoveTo(ax, r.py(ay))
		r.pg.LineTo(bx, r.py(by))
		r.pg.Stroke()
	}
	r.pg.Save()
	defer r.pg.Restore()
	r.pg.StrokeRGB(c.R, c.G, c.B)
	// along/across: length of the line and its thickness
	along, across := w, h
	if !horz {
		along, across = h, w
	}
	line := func(off float64, wd float64) {
		r.pg.LineWidth(wd)
		if horz {
			stroke(x1, y1+off, x2, y1+off)
		} else {
			stroke(x1+off, y1, x1+off, y2)
		}
	}
	switch style {
	case "dashed":
		dash := 2 * across
		if across < 3 {
			dash = 6 * across
		}
		period := int((along - dash) / dash / 1.5)
		if period < 0 {
			period = 0
		}
		dw := along / (float64(period)*1.5 + 1)
		if dw == 0 {
			return
		}
		r.pg.Dash(dw, 0.5*dw)
		line(across/2, across)
	case "dotted", "square":
		unit := math.Abs(2 * across)
		rep := int(along / unit)
		if rep%2 == 0 {
			rep++
		}
		unit = along / float64(rep)
		if style == "dotted" {
			r.pg.LineCap(1)
		} else {
			r.pg.LineCap(2)
		}
		r.pg.Dash(0, unit)
		line(across/2, across)
	case "double":
		t := across / 3
		line(t/2, t)
		line(t/2+2*t, t)
	default:
		line(across/2, across)
	}
}

func (r *renderCtx) drawLeader(ld *leaderSpec, x, baseline, w float64) {
	switch ld.pattern {
	case "rule":
		th := ld.thickness
		c := ld.color
		// PDFGraphicsPainter.drawLine: the line box is [baseline-th, baseline]
		switch ld.rstyle {
		case "none":
		case "dotted", "square":
			half := th / 2
			r.styledLine(x+th+half, baseline-th, x+w-th-half, baseline, true, ld.rstyle, c)
		case "dashed", "double":
			r.styledLine(x, baseline-th, x+w, baseline, true, ld.rstyle, c)
		default:
			r.fillRect(x, baseline-th, w, th, c)
		}
	case "dots", "use-content":
		if len(ld.patRuns) == 0 || ld.patW <= 0 {
			return
		}
		n := int(w / ld.patW)
		if n <= 0 {
			return
		}
		cellW := runsWidth(ld.patRuns)
		cx := x // FilledArea draws whole units from the start of the area
		for i := 0; i < n; i++ {
			for k, rr := range ld.patRuns {
				gl := append([]pdf.Glyph(nil), rr.glyphs...)
				if k == len(ld.patRuns)-1 && len(gl) > 0 {
					gl[len(gl)-1].Extra += ld.patW - cellW // pad the cell to the pattern pitch
				}
				r.drawGlyphs(ld.style, rr.ft, cx, baseline, gl)
				cx += rr.width
			}
			cx += ld.patW - cellW
		}
	}
}

func fmtPage(n int, format string) string {
	format = strings.TrimSpace(format)
	if format == "" {
		format = "1"
	}
	switch format {
	case "i":
		return strings.ToLower(romanNum(n))
	case "I":
		return romanNum(n)
	case "a":
		return alphaNum(n, false)
	case "A":
		return alphaNum(n, true)
	}
	s := itoa(n)
	if len(format) > 1 && format[len(format)-1] == '1' {
		for len(s) < len(format) {
			s = "0" + s
		}
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

func alphaNum(n int, upper bool) string {
	if n <= 0 {
		return itoa(n)
	}
	base := byte('a')
	if upper {
		base = 'A'
	}
	var out []byte
	for n > 0 {
		n--
		out = append([]byte{base + byte(n%26)}, out...)
		n /= 26
	}
	return string(out)
}

func romanNum(n int) string {
	if n <= 0 || n >= 5000 {
		return itoa(n)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var sb strings.Builder
	for i, v := range vals {
		for n >= v {
			sb.WriteString(syms[i])
			n -= v
		}
	}
	return sb.String()
}
