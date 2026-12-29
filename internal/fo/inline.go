package fo

import (
	"math"
	"strings"

	"github.com/ProDGG/fop-go/internal/font"
	"github.com/ProDGG/fop-go/internal/pdf"
)

type atomKind int

const (
	aWord atomKind = iota
	aGlue
	aBox
	aLeader
	aOpen
	aClose
	aAnchor
	aBreak
	aSoftHyphen
	aZW
)

type atom struct {
	kind       atomKind
	w          float64
	runs       []textRun
	style      *textStyle
	img        *imageBox
	leader     *leaderSpec
	decor      *inlineDecor
	id         string
	breakAfter bool
	fixed      bool // non-collapsible, non-stretchable space (preserved text)
	hyphen     []textRun
	hyphenW    float64
	stretch    int // adjustability in millipoints (spaces, leaders)
	shrink     int
	nb         bool          // non-breaking space
	gap        float64       // space-start or space-end; not part of the width while breaking lines
	pn         string        // the text is this page number
	text       string        // for words: the source text (used when splitting overlong words)
	fn         *footnoteBody // footnote anchored here (aAnchor)
}

type imageBox struct {
	img    *imageData
	w, h   float64 // viewport
	cw, ch float64 // content size
	dx, dy float64 // place of the content in the viewport
	deco   *block  // border, padding and background, or nil
	clip   bool
	blk    *frag   // inline-container content (img is nil)
	base   float64 // ... and its baseline
}

type leaderSpec struct {
	pattern   string // dots, rule, space, use-content
	minW      float64
	optW      float64
	maxW      float64
	thickness float64
	rstyle    string
	color     Color
	patRuns   []textRun // one pattern cell
	patW      float64
	style     *textStyle
}

type inlineDecor struct {
	bg    Color
	b     [4]border
	p     [4]float64
	style *textStyle
	space [2]float64 // space-start, space-end
}

type itemKind int

const (
	itText itemKind = iota
	itGlue
	itImage
	itLeader
)

type lineItem struct {
	kind  itemKind
	x, w  float64
	style *textStyle
	runs  []textRun
	img   *imageBox
	lead  *leaderSpec
	rise  float64 // of the text baseline or of the bottom of an image, above the line's
	text  string  // page number as laid out, replaced on the page it ends up on
}

type decorSeg struct {
	x0, x1 float64
	d      *inlineDecor
	first  bool // segment includes the start of the inline
	last   bool // segment includes the end of the inline
	rise   float64
}

type lineBox struct {
	h, base float64
	w       float64
	align   string
	items   []lineItem
	decors  []decorSeg
	ids     []string
	fns     []*footnoteBody
	paraID  int
	idx     int
	nlines  int

	// source paragraph, kept so that a continuation can be re-broken when the
	// next page is narrower or wider (FOP restarts layout when the IPD changes)
	src       *paraSrc
	atomStart int
	act       []*inlineDecor // inline decorations open at the start of the line
	grown     [2]int         // ascent and descent of the whole line (see place)
}

type paraSrc struct {
	lc    *lctx
	atoms []atom
	po    paraOpts
	first bool // the paragraph's first line takes text-indent
}

// ---------- building atoms from text ----------

type inlineBuilder struct {
	lc        *lctx
	atoms     []atom
	pending   bool // collapsed whitespace waiting to be emitted
	pendStyle *textStyle
	pendNB    bool // no line break allowed at it
	pendN     int  // number of spaces in it
	pendLF    int  // ... and of line feeds, next to which spaces do not count
	atStart   bool // no content yet on the current line/paragraph

	foTexts [][]rune // raw text nodes of this block so far (FOText.prevFOTextThisBlock chain)
}

func newInlineBuilder(lc *lctx) *inlineBuilder {
	return &inlineBuilder{lc: lc, atStart: true}
}

func (ib *inlineBuilder) reset() {
	ib.atoms = ib.atoms[:0]
	ib.pending, ib.pendNB = false, false
	ib.atStart = true
}

// spaceAtom builds a space glue the way FOP's TextLayoutManager does: with
// word-spacing "normal" a space may shrink by a third and stretch by a half of its
// width (SpaceVal.makeWordSpacing); an explicit word-spacing makes it rigid.
func (e *Engine) spaceAtom(st *textStyle) atom {
	s := e.spaceMpt(st)
	a := atom{kind: aGlue, style: st}
	if st.wsExplicit {
		a.w = float64(s+mpt(st.ws)) / 1000
	} else {
		a.w = float64(s+2*mpt(st.ls)) / 1000
		a.stretch = s / 2
		a.shrink = s / 3
	}
	return a
}

func (ib *inlineBuilder) emitGlue(st *textStyle) {
	a := ib.lc.e.spaceAtom(st)
	if st.noCollapse {
		n := ib.pendN
		if ib.pendLF > 0 {
			n = ib.pendLF
		}
		a.w, a.stretch, a.shrink = a.w*float64(n), a.stretch*n, a.shrink*n
	}
	ib.atoms = append(ib.atoms, a)
}

// addFOText adds a character data node; text-transform follows FOText.textTransform,
// including its look-behind into the previous text nodes of the block.
func (ib *inlineBuilder) addFOText(n *Node, text string) {
	st := ib.lc.e.styleFor(n)
	raw := []rune(text)
	t := text
	if st.ft != nil {
		t = fopTransform(raw, st.upper, ib.foTexts)
	}
	ib.foTexts = append(ib.foTexts, raw)
	ib.addTextRaw(n, t)
}

func (ib *inlineBuilder) addText(n *Node, text string) {
	ib.addTextRaw(n, applyTransform(text, ib.lc.e.styleFor(n).upper))
}

func (ib *inlineBuilder) addTextRaw(n *Node, text string) {
	e := ib.lc.e
	st := e.styleFor(n)
	if st.ft == nil {
		return
	}
	var word strings.Builder
	flush := func(breakAfter bool) {
		if word.Len() == 0 {
			return
		}
		s := word.String()
		word.Reset()
		runs := e.measure(st, s)
		ib.atoms = append(ib.atoms, atom{kind: aWord, w: runsWidth(runs), runs: runs, style: st, breakAfter: breakAfter, text: s})
		ib.atStart = false
	}
	content := func() {
		if ib.pending && !ib.atStart {
			ps := ib.pendStyle
			if ps == nil {
				ps = st
			}
			ib.emitGlue(ps)
			ib.atoms[len(ib.atoms)-1].nb = ib.pendNB
		}
		ib.pending = false
	}
	rs := []rune(text)
	mayBreak := make([]bool, len(rs)+1) // before character i
	mayBreak[len(rs)] = !st.keepLine
	var lb lineBreaker
	for i, r := range rs {
		if r == '\t' || r == '\r' || (r == '\n' && !st.lfPreserve) {
			r = ' '
		}
		mayBreak[i] = lb.next(r) && !st.keepLine
	}
	isSpace := func(i int) bool { return i == len(rs) || rs[i] == ' ' || rs[i] == '\t' || rs[i] == '\n' }
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case st.preserve:
			switch r {
			case '\n':
				flush(false)
				if st.lfPreserve {
					ib.atoms = append(ib.atoms, atom{kind: aBreak, style: st})
					ib.atStart = true
				} else {
					sp := e.spaceAtom(st)
					sp.fixed = true
					ib.atoms = append(ib.atoms, sp)
				}
			case '\r':
			case ' ', '\t':
				flush(false)
				n := 1
				if r == '\t' {
					n = 1 // FOP treats a tab like a single space
				}
				for k := 0; k < n; k++ {
					sp := e.spaceAtom(st)
					sp.fixed = true
					sp.nb = st.keepLine || (!mayBreak[i+1] && !isSpace(i+1))
					ib.atoms = append(ib.atoms, sp)
				}
				ib.atStart = false
			default:
				if mayBreak[i] {
					flush(true)
				}
				ib.addRune(&word, r, st, flush)
			}
		case r == '\n' && st.lfPreserve:
			// linefeed-treatment="preserve" with collapsing spaces: the linefeed ends the line
			flush(false)
			ib.pending = false
			ib.atoms = append(ib.atoms, atom{kind: aBreak, style: st})
			ib.atStart = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush(false)
			if !ib.pending {
				ib.pending = true
				ib.pendN, ib.pendLF = 0, 0
				ib.pendStyle = st
				ib.pendNB = st.keepLine
			}
			if r == '\n' {
				ib.pendLF++
			} else {
				ib.pendN++
			}
			if !isSpace(i + 1) {
				ib.pendNB = !mayBreak[i+1]
			}
		default:
			if !(r == 0xAD || r == 0x200B) {
				content()
			}
			if mayBreak[i] {
				flush(true)
			}
			ib.addRune(&word, r, st, flush)
		}
	}
	flush(false)
}

func (ib *inlineBuilder) addRune(word *strings.Builder, r rune, st *textStyle, flush func(bool)) {
	e := ib.lc.e
	switch {
	case r == 0xAD:
		flush(false)
		hy := e.measure(st, "-")
		ib.atoms = append(ib.atoms, atom{kind: aSoftHyphen, hyphen: hy, hyphenW: runsWidth(hy), style: st})
	case r == 0x200B:
		flush(false)
		ib.atoms = append(ib.atoms, atom{kind: aZW, style: st})
	case r == 0xA0:
		flush(false)
		sp := e.spaceAtom(st)
		sp.nb = true
		ib.atoms = append(ib.atoms, sp)
	default:
		word.WriteRune(r)
	}
}

// flushSpace emits a collapsed space that belongs before what follows.
func (ib *inlineBuilder) flushSpace(st *textStyle) {
	if ib.pending && !ib.atStart {
		if ib.pendStyle != nil {
			st = ib.pendStyle
		}
		ib.emitGlue(st)
		ib.atoms[len(ib.atoms)-1].nb = ib.pendNB
	}
	ib.pending = false
}

// addBox appends an inline box (image, etc.).
func (ib *inlineBuilder) addBox(a atom) {
	ib.flushSpace(a.style)
	ib.atStart = false
	ib.atoms = append(ib.atoms, a)
}

// ---------- line assembly ----------

type paraOpts struct {
	width     float64 // available width for lines
	indent    float64 // text-indent for the first line
	align     string
	alignLast string
	strut     *textStyle
	nowrap    bool
	grown     [2]int // see place
}

func hasContent(as []atom) bool {
	for _, a := range as {
		switch a.kind {
		case aWord, aBox, aLeader:
			return true
		}
	}
	return false
}

// buildLine positions the atoms of one line starting at x0 (widths are already
// adjusted by the breaking algorithm's ratio) and computes the line metrics.
func (lc *lctx) buildLine(atoms []atom, po paraOpts, x0 float64, showHyphen bool, hy *atom, align string, active *[]*inlineDecor) *lineBox {
	lb := &lineBox{w: po.width, align: align}
	x := x0
	type openRec struct {
		d  *inlineDecor
		x0 float64
		f  bool
	}
	var open []openRec
	for _, d := range *active {
		open = append(open, openRec{d: d, x0: x})
	}
	push := func(it lineItem) {
		it.x = x
		lb.items = append(lb.items, it)
		x += it.w
	}
	for _, a := range atoms {
		switch a.kind {
		case aWord:
			push(lineItem{kind: itText, w: a.w, style: a.style, runs: a.runs, text: a.pn})
		case aGlue:
			push(lineItem{kind: itGlue, w: a.w, style: a.style})
		case aBox:
			push(lineItem{kind: itImage, w: a.w, img: a.img, style: a.style})
		case aLeader:
			push(lineItem{kind: itLeader, w: a.w, lead: a.leader, style: a.style})
		case aOpen:
			open = append(open, openRec{d: a.decor, x0: x, f: true})
			*active = append(*active, a.decor)
			if len(lb.items) > 0 {
				x += a.gap
				open[len(open)-1].x0 = x
			}
			push(lineItem{kind: itGlue, w: a.w, style: a.style})
		case aClose:
			push(lineItem{kind: itGlue, w: a.w, style: a.style})
			for k := len(open) - 1; k >= 0; k-- {
				if open[k].d == a.decor {
					lb.decors = append(lb.decors, decorSeg{x0: open[k].x0, x1: x, d: a.decor, first: open[k].f, last: true})
					open = append(open[:k], open[k+1:]...)
					break
				}
			}
			x += a.gap
			for k, d := range *active {
				if d == a.decor {
					*active = append((*active)[:k], (*active)[k+1:]...)
					break
				}
			}
		case aAnchor:
			if a.fn != nil {
				lb.fns = append(lb.fns, a.fn)
			} else {
				lb.ids = append(lb.ids, a.id)
			}
		}
	}
	if showHyphen && hy != nil {
		push(lineItem{kind: itText, w: hy.hyphenW, style: hy.style, runs: hy.hyphen})
	}
	lb.spaceLetters()
	for _, o := range open { // still open at the end of the line
		lb.decors = append(lb.decors, decorSeg{x0: o.x0, x1: x, d: o.d, first: o.f})
	}
	lc.place(lb, po.strut, po.grown)
	return lb
}

// spaced reports whether the word is set by FOP's typographic layout with
// letter spacing, which it leaves out of the widths ("TBD - handle letter
// spacing" in GlyphMapping.processWordMapping) but not of the drawing.
func (a *atom) spaced() bool {
	return a.kind == aWord && mpt(a.style.ls) != 0 && a.style.ft != nil && a.style.ft.Advanced()
}

func (a *atom) glyphs() int {
	n := 0
	for _, r := range a.runs {
		n += len(r.glyphs)
	}
	return n
}

// spaceLetters puts the letters of such words where FOP draws them: every
// letter is followed by the letter spacing, but there is none in a piece of
// text with kerning (PDFPainter.drawTextWithDP).
func (l *lineBox) spaceLetters() {
	for i := 0; i < len(l.items); i++ {
		st := l.items[i].style
		if l.items[i].kind != itText || st == nil || st.ls == 0 || st.ft == nil || !st.ft.Advanced() {
			continue
		}
		j, kerned := i, false
		for ; j < len(l.items) && l.items[j].style == st && l.items[j].text == "" &&
			(l.items[j].kind == itText || (l.items[j].kind == itGlue && l.items[j].w > 0)); j++ {
			for _, r := range l.items[j].runs {
				for _, g := range r.glyphs {
					kerned = kerned || g.Extra < st.ls-1e-6 || (g.Extra > st.ls+1e-6 && g.Rune != 0xA0)
				}
			}
		}
		x := l.items[i].x
		for k := i; k < j; k++ {
			it := &l.items[k]
			it.x = x
			switch {
			case it.kind == itGlue && kerned:
				it.w -= 2 * st.ls
			case it.kind == itGlue:
				it.w -= st.ls
			case kerned:
				runs := append([]textRun(nil), it.runs...)
				for m := range runs {
					r := &runs[m]
					r.glyphs = append([]pdf.Glyph(nil), r.glyphs...)
					for n := range r.glyphs {
						r.glyphs[n].Extra -= st.ls
					}
					r.wm -= len(r.glyphs) * mpt(st.ls)
					r.width = pt(r.wm)
				}
				it.runs = runs
				it.w = runsWidth(runs)
			default:
				it.w = runsWidth(it.runs)
			}
			x += it.w
		}
		i = max(i, j-1)
	}
}

// ---------- rendering of lines ----------

func (l *lineBox) height() float64 { return l.h }

func (l *lineBox) render(r *renderCtx, x, y float64) {
	for _, id := range l.ids {
		r.registerID(id, y)
	}
	// inline backgrounds and borders first
	for _, d := range l.decors {
		st := d.d.style
		asc, desc := st.ascDesc()
		top := y + l.base - asc - d.rise - d.d.p[0] - d.d.b[0].w
		h := asc + desc + d.d.p[0] + d.d.p[2] + d.d.b[0].w + d.d.b[2].w
		w := d.x1 - d.x0
		bx := x + d.x0
		bd := d.d.b
		if !d.first {
			bd[3].w = 0
		}
		if !d.last {
			bd[1].w = 0
		}
		if d.d.bg.A > 0 { // the padding box
			r.fillRect(bx+bd[3].w, top+bd[0].w, w-bd[3].w-bd[1].w, h-bd[0].w-bd[2].w, d.d.bg)
		}
		r.drawBorders(bx, top, w, h, bd, [4]int{})
	}
	r.drawLineText(r.withPageNumbers(l), x, y)
}

// withPageNumbers puts the number of the page being painted into l when it was
// laid out for another one.
func (r *renderCtx) withPageNumbers(l *lineBox) *lineBox {
	res := l
	shift := 0.0
	for i := range l.items {
		if t := l.items[i].text; t != "" && t != r.pageNum {
			if res == l {
				cp := *l
				cp.items = append([]lineItem(nil), l.items...)
				res = &cp
			}
			it := &res.items[i]
			it.runs, it.text = r.e.measureNumber(it.style, r.pageNum), r.pageNum
			w := runsWidth(it.runs)
			d := w - it.w
			it.w = w
			for k := i + 1; k < len(res.items); k++ {
				res.items[k].x += d
			}
			shift += d
		}
	}
	if shift != 0 && (l.align == "end" || l.align == "center") {
		if l.align == "center" {
			shift /= 2
		}
		for i := range res.items {
			res.items[i].x -= shift
		}
	}
	return res
}

func (r *renderCtx) drawLineText(l *lineBox, x, y float64) {
	baseY := y + l.base
	var glyphs []pdf.Glyph
	var curFont *font.Font
	var curStyle *textStyle
	var startX, curRise, end float64
	flush := func() {
		if len(glyphs) > 0 {
			r.drawGlyphs(curStyle, curFont, startX, baseY-curRise, glyphs)
		}
		glyphs, curFont, curStyle = nil, nil, nil
	}
	for _, it := range l.items {
		switch it.kind {
		case itText:
			off := 0.0
			for _, run := range it.runs {
				if curFont != run.ft || curStyle != it.style || len(glyphs) == 0 || math.Abs(it.x+off-end) > 0.002 {
					flush()
					curFont, curStyle, startX, curRise = run.ft, it.style, x+it.x+off, it.rise
				}
				glyphs = append(glyphs, run.glyphs...)
				off += run.width
				end = it.x + off
			}
		case itGlue:
			if len(glyphs) > 0 && curFont != nil && curStyle != nil {
				// keep a real space glyph in the text run (also across style changes) so
				// the text stays searchable; the glue width is made up with an adjustment
				gid := curFont.GlyphIndex(' ')
				adv := float64(curFont.Advance(gid)) * curStyle.size / float64(curFont.UnitsPerEm)
				glyphs = append(glyphs, pdf.Glyph{GID: gid, Rune: ' ', Extra: it.w - adv})
				end = it.x + it.w
			} else {
				flush()
			}
		case itImage:
			flush()
			r.drawImage(it.img, x+it.x, baseY-it.rise-it.img.h)
		case itLeader:
			flush()
			r.drawLeader(it.lead, x+it.x, baseY, it.w)
		}
	}
	flush()
	// text decorations: merge adjacent items with identical style
	for idx := 0; idx < len(l.items); {
		it := l.items[idx]
		if it.style == nil || !(it.style.underline || it.style.overline || it.style.strike) || it.kind == itImage || it.kind == itLeader {
			idx++
			continue
		}
		j := idx
		end := it.x + it.w
		for j+1 < len(l.items) && l.items[j+1].style == it.style && l.items[j+1].kind != itImage && l.items[j+1].kind != itLeader {
			j++
			end = l.items[j].x + l.items[j].w
		}
		st := it.style
		// AbstractPathOrientedRenderer.renderTextDecoration
		desc := float64(st.size * float64(st.ft.Desc1000) / 1000) // negative
		capH := st.size * float64(st.ft.Cap1000) / 1000
		th := -desc / 8
		by := baseY - it.rise
		bar := func(center float64) {
			r.fillRect(x+it.x, center-th/2, end-it.x, th, st.color)
		}
		if st.underline {
			bar(by - desc/2)
		}
		if st.overline {
			bar(by - 1.1*capH)
		}
		if st.strike {
			bar(by - 0.45*capH)
		}
		idx = j + 1
	}
	// link annotations
	for idx := 0; idx < len(l.items); {
		it := l.items[idx]
		if it.style == nil || it.style.link == nil {
			idx++
			continue
		}
		j := idx
		end := it.x + it.w
		for j+1 < len(l.items) && l.items[j+1].style != nil && l.items[j+1].style.link == it.style.link {
			j++
			end = l.items[j].x + l.items[j].w
		}
		r.addLink(it.style.link, x+it.x, y, end-it.x, l.h)
		idx = j + 1
	}
}

// addNumber appends a page number or a reference to one.
func (ib *inlineBuilder) addNumber(n *Node, text string, current bool) {
	st := ib.lc.e.styleFor(n)
	if st.ft == nil || text == "" {
		return
	}
	ib.flushSpace(st)
	runs := ib.lc.e.measureNumber(st, text)
	a := atom{kind: aWord, w: runsWidth(runs), runs: runs, style: st, text: text}
	if current {
		a.pn = text
	}
	ib.atoms = append(ib.atoms, a)
	ib.atStart = false
}
