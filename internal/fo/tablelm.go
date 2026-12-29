package fo

import "math"

// Element generation and painting of tables, ported from Apache FOP's
// TableLayoutManager, TableContentLayoutManager, RowGroupLayoutManager,
// TableStepper, ActiveCell and RowPainter.

type table struct {
	lc                     *lctx
	par                    *block
	collapse               bool
	omitHeader, omitFooter bool
	hsep, vsep             int // half the border separation
	cols                   []*colDef
	colX                   []int
	header, body, footer   []*effRow

	headEls, footEls []*elem
	headNet, footNet int
	headFn, footFn   [][]*elem // footnotes of a repeated header or footer
	headPainted      bool
}

// effRow is a row of the grid (FOP: EffRow).
type effRow struct {
	node, part *Node
	index      int // within header, body or footer
	group      int // rows tied together by spanning cells have the same number
	units      []*gridUnit
	cells      []*cellInfo
	height     mom
	explicit   mom
}

// tablePos describes the cell parts added by one step.
type tablePos struct {
	parts           []cellPart
	row, newPage    *effRow
	firstIn, lastIn bool // of the row group
}

type tableHF struct {
	header bool
	els    []*elem
}

type tableHFBreak struct{ head, foot []*elem }

type cellPart struct {
	c                          *cellInfo
	start, end                 int
	last                       bool
	condBefore, length, condAf int
	bpBefore, bpBeforeFirst    int
	bpAfter, bpAfterLast       int
}

const maxLen = math.MaxInt32

func (c *cellInfo) pad(side int, rest bool) int {
	if rest && !c.blk.pRet[side] {
		return 0
	}
	return mpt(c.blk.p[side])
}

// edge is the width of the border before (side 0) or after (side 2) the cell,
// including its share of the border separation.
func (t *table) edge(c *cellInfo, side, row, which int) int {
	if !t.collapse {
		if which == bRest && !c.blk.bRet[side] {
			return 0
		}
		return mpt(c.blk.b[side].w) + t.vsep
	}
	w := 0
	for _, g := range c.rows[row] {
		if side == 0 {
			w = max(w, g.bb[which].width())
		} else {
			w = max(w, g.ba[which].width())
		}
	}
	return w / 2
}

func (t *table) before(c *cellInfo, row, which int) int { return t.edge(c, 0, row, which) }
func (t *table) after(c *cellInfo, row, which int) int  { return t.edge(c, 2, row, which) }
func (t *table) afterLast(c *cellInfo, which int) int   { return t.edge(c, 2, c.rs-1, which) }

// next generates the elements of a cell.
func (c *cellInfo) next() {
	b := c.blk
	ctx := &kctx{}
	var l []*elem
	started := false
	for b.cur < len(b.kids) {
		k := b.kids[b.cur]
		cc := &kctx{}
		ce := k.next(cc)
		if k.done() {
			b.cur++
		}
		if len(l) == 0 && !cc.kPrev.auto() {
			c.kPrev = cc.kPrev
			cc.kPrev = keepAuto
		}
		if started && !endsWithForced(l) {
			l = b.inBetween(l, ctx, cc)
		}
		l = append(l, ce...)
		if len(ce) == 0 {
			continue
		}
		ctx.addNext(cc.kNext)
		started = true
	}
	c.kNext = ctx.kNext
	if len(l) > 0 {
		l = b.wrap(l, false)
	} else {
		l = []*elem{b.auxBox()}
	}
	l = resolveElements(l)
	if len(l) > 1 && l[0].forced() {
		c.brkB = l[0].cls
		l = l[1:]
	}
	if e := l[len(l)-1]; e.forced() {
		c.brkA = e.cls
		e.pen = 0
	}
	c.els, c.contentLen = l, contentLength(l)
}

func rowKeep(n *Node, name string) keepv {
	if n == nil {
		return keepAuto
	}
	return keepOf(n, name)
}

func (r *effRow) keepPrev() keepv {
	k := rowKeep(r.node, "keep-with-previous")
	for _, c := range r.cells {
		k = k.cmp(c.kPrev)
	}
	return k
}

func (r *effRow) keepNext() keepv {
	k := rowKeep(r.node, "keep-with-next")
	for _, g := range r.units {
		if g.cell != nil && g.dc == 0 && g.lastRow() {
			k = k.cmp(g.cell.kNext)
		}
	}
	return k
}

func (r *effRow) breakBefore() int {
	k := clsAuto
	for _, c := range r.cells {
		k = compareBreaks(k, c.brkB)
	}
	return k
}

func (r *effRow) breakAfter() int {
	k := clsAuto
	for _, g := range r.units {
		if g.cell != nil && g.dc == 0 && g.lastRow() {
			k = compareBreaks(k, g.cell.brkA)
		}
	}
	return k
}

// ---------- elements ----------

func (b *block) tableNext(c *kctx) []*elem {
	t := b.tbl
	b.resetSpaces()
	var els []*elem
	if !b.fvStart {
		els = b.spaceEl(b.spB, false)
	}
	if !t.collapse {
		els = append(els, b.decoEls(false, !b.fvStart, false)...)
		b.fvStart = true
		b.pendingMarks(c)
	}
	cc := &kctx{bm: c.bm, am: c.am}
	content := t.elements(cc)
	for _, e := range content {
		if e.pos != nil && e.pos.idx == 0 && e.pos.lm == child(b) {
			b.npos++
			e.pos.idx = b.npos
		}
	}
	els = append(els, b.wrap(content, false)...)
	c.addPrev(b.kp)
	c.addPrev(cc.kPrev)
	c.addNext(b.kn)
	c.addNext(cc.kNext)
	if !t.collapse {
		els = append(els, b.decoEls(true, false, true)...)
	}
	els = append(els, b.spaceEl(b.spA, true)...)
	outer := func(cls int) *elem {
		return &elem{kind: eBreak, pen: -kInfinite, cls: cls, pos: &pos{lm: b.par}, bm: c.bm, am: c.am}
	}
	if !c.suppressBreak {
		if k := compareBreaks(b.bBefore, cc.brkB); k != clsAuto {
			els = append([]*elem{outer(k)}, els...)
		}
	}
	if k := compareBreaks(b.bAfter, cc.brkA); k != clsAuto {
		els = append(els, outer(k))
	}
	b.fin = true
	b.resetSpaces()
	return els
}

func footnotesOf(l []*elem) []*footnoteBody {
	var res []*footnoteBody
	for _, e := range l {
		res = append(res, e.fns...)
	}
	return res
}

func (t *table) elements(c *kctx) []*elem {
	b := t.par
	var out []*elem
	var headFirst, headLate, foot *elem
	headFnH := 0
	notesHeight := func(ls [][]*elem) int {
		n := 0
		for _, l := range ls {
			n += contentLength(l)
		}
		return n
	}
	if len(t.header) > 0 {
		t.headEls = t.rowElements(t.header, false, c)
		t.headNet = contentLength(t.headEls)
		fns := footnotesOf(t.headEls)
		box := &elem{kind: eBox, w: t.headNet, pos: &pos{lm: b, hf: &tableHF{true, t.headEls}}}
		if t.omitHeader {
			box.fns = fns
			headFirst = box
		} else {
			if len(fns) > 0 {
				for _, f := range fns {
					t.headFn = append(t.headFn, f.elements(&kctx{}))
				}
				headFnH = notesHeight(t.headFn)
				out = append(out, &elem{kind: eBox, w: -headFnH, fns: fns, pos: &pos{lm: b}, aux: true})
				t.headNet += headFnH
			}
			headLate = box
		}
	}
	if len(t.footer) > 0 {
		t.footEls = t.rowElements(t.footer, false, c)
		t.footNet = contentLength(t.footEls)
		fns := footnotesOf(t.footEls)
		foot = &elem{kind: eBox, w: t.footNet, fns: fns, pos: &pos{lm: b, hf: &tableHF{false, t.footEls}}}
		if !t.omitFooter && len(fns) > 0 {
			for _, f := range fns {
				t.footFn = append(t.footFn, f.elements(&kctx{}))
			}
			t.footNet += notesHeight(t.footFn)
		}
	}
	out = append(out, t.rowElements(t.body, true, c)...)
	late := func(e *elem) {
		if n := len(out); n > 0 && out[n-1].forced() {
			out = append(out[:n-1:n-1], e, out[n-1])
		} else {
			out = append(out, e)
		}
	}
	if headFirst != nil {
		if len(out) > 0 && out[0].forced() {
			out = append([]*elem{out[0], headFirst}, out[1:]...)
		} else {
			out = append([]*elem{headFirst}, out...)
		}
	} else if headLate != nil {
		late(headLate)
	}
	if foot != nil {
		late(foot)
	}
	if headFnH != 0 {
		out = append(out, &elem{kind: eBox, w: headFnH, pos: &pos{lm: b}, aux: true})
	}
	return out
}

// rowElements is getKnuthElementsForRowIterator.
func (t *table) rowElements(rows []*effRow, body bool, c *kctx) []*elem {
	c.kNext, c.kPrev = keepAuto, keepAuto
	c.brkB, c.brkA = clsAuto, clsAuto
	var out []*elem
	kPrev, brkB, between := keepAuto, clsAuto, clsAuto
	lastBreak := func() *elem {
		i := len(out) - 1
		if out[i].isGlue() {
			i--
		}
		return out[i]
	}
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && rows[j].group == rows[i].group {
			j++
		}
		g := rows[i:j]
		prevNext := c.kNext
		c.kNext = keepAuto
		els := t.groupElements(g, body, c)
		c.addPrev(g[0].keepPrev())
		c.addNext(g[len(g)-1].keepNext())
		before, after := g[0].breakBefore(), g[len(g)-1].breakAfter()
		if n := g[0].node; n != nil {
			before = compareBreaks(parseBrk(n.Props["break-before"]), before)
		}
		if n := g[len(g)-1].node; n != nil {
			after = compareBreaks(parseBrk(n.Props["break-after"]), after)
		}
		if i == 0 {
			kPrev = kPrev.cmp(c.kPrev)
			brkB = before
		} else {
			k := prevNext.cmp(c.kPrev)
			c.kPrev = keepAuto
			k = k.cmp(t.par.keepTogether())
			e := lastBreak()
			e.pen, e.cls = k.penalty(), k.cls
			if between = compareBreaks(between, before); between != clsAuto {
				e.pen, e.cls = -kInfinite, between
			}
		}
		out = append(out, els...)
		between = after
		i = j
	}
	c.brkA = between
	if n := len(out); n > 0 {
		if out[n-1].isGlue() {
			out[n-2].pen = kInfinite
		} else {
			out = out[:n-1]
		}
	}
	c.addPrev(kPrev)
	c.brkB = brkB
	return out
}

func (r *effRow) heightProps(t *table, n *Node) (mom, bool) {
	if n == nil {
		return mom{0, 0, maxLen}, false
	}
	lc := t.lc
	get := func(names ...string) (int, bool) {
		for _, s := range names {
			if v, ok := lc.length(n, s, 0); ok {
				return mpt(v), true
			}
		}
		return 0, false
	}
	m := mom{0, 0, maxLen}
	v, ok := get("height", "block-progression-dimension")
	if ok {
		m = fixedMom(v)
	}
	lo, okMin := get("block-progression-dimension.minimum", "min-height")
	if okMin {
		m.min = lo
		m.opt = max(m.opt, lo)
		m.max = max(m.max, lo)
	}
	if o, k := get("block-progression-dimension.optimum"); k {
		m.opt, ok = o, true
		m.max = max(m.max, o)
	}
	if hi, k := get("block-progression-dimension.maximum", "max-height"); k {
		m.max = hi
		m.opt = min(m.opt, hi)
	}
	return m, ok || okMin
}

// groupElements lays out the cells of a group of rows and combines them.
func (t *table) groupElements(rows []*effRow, body bool, c *kctx) []*elem {
	for _, r := range rows {
		for _, cell := range r.cells {
			cell.next()
		}
	}
	for i, r := range rows {
		m, _ := r.heightProps(t, r.node)
		r.explicit, r.height = m, m
		for _, g := range r.units {
			if g.cell == nil || g.dc != 0 || !g.lastRow() {
				continue
			}
			cell := g.cell
			h := 0
			if cm, ok := r.heightProps(t, cell.node); ok {
				h = cm.opt
			}
			if g.dr == 0 {
				h = max(h, r.explicit.opt)
			}
			h = max(h, cell.contentLen)
			h += t.before(cell, 0, bNormal) + t.afterLast(cell, bNormal) + cell.pad(0, false) + cell.pad(2, false)
			for p := i - 1; p >= i-g.dr; p-- {
				h -= rows[p].height.opt
			}
			if h > r.height.min {
				r.height = mom{h, max(h, r.height.opt), max(h, r.height.max)}
			}
		}
	}
	s := &stepper{t: t, rows: rows}
	return s.combine(body, c)
}

// ---------- stepper ----------

type cellStep struct {
	start, end      int
	content, total  int
	penLen, penVal  int
	fns             []*footnoteBody
	cls, condBefore int
}

// activeCell is a cell taking part in the current step.
type activeCell struct {
	t                          *table
	c                          *cellInfo
	els                        []*elem
	it                         int
	endRow                     int
	remaining, total, included int
	padBeforeLead, padAfter    int
	padAfterTrail              int
	bpBefore, bpBeforeLead     int
	bpAfter, bpAfterTrail      int
	lastPart                   bool
	kNext                      keepv
	span                       int
	prev, next, after          cellStep
}

func (t *table) activate(c *cellInfo, row *effRow, rowIndex, previous int) *activeCell {
	a := &activeCell{t: t, c: c, included: -1, endRow: rowIndex + c.rs - 1}
	a.padBeforeLead, a.padAfter, a.padAfterTrail = c.pad(0, true), c.pad(2, false), c.pad(2, true)
	a.bpBefore = c.pad(0, false) + t.before(c, 0, bNormal)
	a.bpBeforeLead = a.padBeforeLead + t.before(c, 0, bRest)
	a.bpAfter = a.padAfter + t.afterLast(c, bNormal)
	a.bpAfterTrail = a.padAfterTrail + t.after(c, 0, bRest)
	cm, _ := row.heightProps(t, c.node)
	a.explicitHeight(cm, row.explicit)
	a.els = c.els
	a.total = previous + contentLength(a.els)
	a.remaining = a.total - previous
	a.after = cellStep{content: previous, end: -1}
	a.prev = a.after
	a.nextBreak()
	a.next = a.after.copy()
	if a.after.end < len(a.els)-1 {
		a.nextBreak()
	}
	return a
}

func (s cellStep) copy() cellStep {
	s.fns = append([]*footnoteBody(nil), s.fns...)
	return s
}

// explicitHeight adds fillers so that no break leaves less than the height
// asked for.
func (a *activeCell) explicitHeight(cell, row mom) {
	c := a.c
	lo := max(cell.min, row.min)
	if lo > 0 {
		n, prevBox := 0, false
		for i := 0; i < len(c.els) && n < lo; i++ {
			e := c.els[i]
			switch e.kind {
			case eBox:
				prevBox = true
				n += e.w
			case eGlue:
				if prevBox {
					f := &elem{kind: ePen, w: lo - n, aux: true, filler: true}
					c.els = append(c.els[:i:i], append([]*elem{f}, c.els[i:]...)...)
				}
				prevBox = false
				if !c.els[i].filler {
					n += e.w
				}
				if c.els[i].filler {
					// the glue follows the filler and is looked at again
					i++
					n += e.w
				}
			default:
				prevBox = false
				if n+e.w < lo {
					f := *e
					f.w, f.filler, f.contentLen = lo-n, true, e.w
					c.els[i] = &f
				}
			}
		}
	}
	if opt := max(lo, cell.opt, row.opt); c.contentLen < opt {
		c.els = append(c.els[:len(c.els):len(c.els)], &elem{kind: eBox, w: opt - c.contentLen, aux: true, filler: true})
	}
}

func (a *activeCell) atEnd(s *cellStep) bool { return s.end >= len(a.els)-1 }

func (a *activeCell) nextBreak() {
	s := &a.after
	s.penLen, s.penVal, s.condBefore, s.cls, s.fns = 0, 0, 0, clsAuto, nil
	found, prevBox, box := false, false, false
	for !found && a.it < len(a.els) {
		e := a.els[a.it]
		a.it++
		switch e.kind {
		case ePen:
			prevBox = false
			if e.pen < kInfinite || e.cls == clsPage {
				found = true
				s.penLen, s.penVal = e.w, e.pen
				if e.forced() {
					s.cls = e.cls
				}
			}
		case eGlue:
			if prevBox {
				found = true
			} else {
				s.content += e.w
				if !box {
					s.condBefore += e.w
				}
			}
			prevBox = false
		default:
			s.fns = append(s.fns, e.fns...)
			prevBox, box = true, true
			s.content += e.w
		}
	}
	s.end = a.it - 1
	s.total = a.bpBefore + s.content + s.penLen + a.bpAfterTrail
}

func (a *activeCell) includedLast() bool { return a.included == a.next.content }

func (a *activeCell) remainingLength() int {
	if a.includedLast() && a.atEnd(&a.next) {
		return 0
	}
	return a.bpBeforeLead + a.remaining + a.bpAfter
}

func (a *activeCell) lastStep() int {
	return a.bpBefore + a.total + a.padAfter + a.t.afterLast(a.c, bLeading)
}

func (a *activeCell) increase(limit int) {
	if a.atEnd(&a.next) {
		return
	}
	for a.after.total <= limit && a.next.cls == clsAuto {
		cond, fns := a.next.condBefore, a.next.fns
		a.next = a.after.copy()
		a.next.condBefore = cond
		a.next.fns = append(fns, a.next.fns...)
		if a.atEnd(&a.after) {
			break
		}
		a.nextBreak()
	}
}

func (a *activeCell) nextStep() int {
	if a.includedLast() {
		a.prev = a.next.copy()
		if a.atEnd(&a.next) {
			a.next.start = len(a.els)
			return -1
		}
		fns := a.next.fns
		a.next = a.after.copy()
		a.next.fns = append(fns, a.next.fns...)
		a.next.start = a.prev.end + 1
		a.after.start = a.next.start
		if !a.atEnd(&a.after) {
			a.nextBreak()
		}
	}
	return a.next.total
}

func (a *activeCell) signal(step int) int {
	if a.next.total <= step {
		a.included = a.next.content
		a.remaining = a.total - a.included - a.after.condBefore
		return a.next.cls
	}
	return clsAuto
}

func (a *activeCell) nextRowStarts() {
	a.span++
	n := a.padAfterTrail + a.t.after(a.c, min(a.span, a.c.rs-1), bRest)
	a.next.total += n - a.bpAfterTrail
	a.after.total += n - a.bpAfterTrail
	a.bpAfterTrail = n
}

func (a *activeCell) rowEnds(row int) {
	if row == a.endRow {
		n := a.padAfter + a.t.afterLast(a.c, bLeading)
		a.next.total += n - a.bpAfterTrail
		a.bpAfterTrail = n
		a.lastPart = true
	} else {
		a.bpBeforeLead = a.padBeforeLead + a.t.before(a.c, a.span+1, bRest)
	}
}

func (a *activeCell) part() cellPart {
	if a.next.end+1 == len(a.els) {
		a.kNext = a.c.kNext
	}
	first := a.bpBeforeLead
	if a.next.start == 0 {
		first = a.t.before(a.c, 0, bLeading) + a.c.pad(0, false)
	}
	p := cellPart{c: a.c, start: a.next.start, end: a.prev.end, last: a.lastPart, condAf: a.prev.penLen,
		bpBefore: a.bpBefore, bpBeforeFirst: first, bpAfter: a.bpAfter, bpAfterLast: a.bpAfterTrail}
	if a.includedLast() && a.next.start != len(a.els) {
		p.end = a.next.end
		p.condBefore = a.next.condBefore
		p.length = a.next.content - a.next.condBefore - a.prev.content
		p.condAf = a.next.penLen
	}
	return p
}

type stepper struct {
	t            *table
	rows         []*effRow
	prevRows     int
	row          int
	rowDone      bool
	active, soon []*activeCell
	delaying     bool
	firstStep    int
	smallRow     bool // the row is lower than its first step
	cls          int
}

func (s *stepper) maxRemaining() int {
	n := 0
	for _, a := range s.active {
		r := a.remainingLength()
		for i := s.row + 1; i <= a.endRow; i++ {
			r -= s.rows[i].height.opt
		}
		n = max(n, r)
	}
	for _, r := range s.rows[s.row+1:] {
		n += r.height.opt
	}
	return n
}

func (s *stepper) combine(body bool, c *kctx) []*elem {
	t := s.t
	b := t.par
	total := 0
	for _, r := range s.rows {
		total += r.height.opt
	}
	for _, cell := range s.rows[0].cells {
		s.active = append(s.active, t.activate(cell, s.rows[0], 0, 0))
	}
	s.rowFirstStep(s.active)
	for _, a := range s.active {
		a.increase(s.firstStep)
	}
	step := s.lastStepOfRow(s.firstStep)
	s.signal(step)

	var out []*elem
	var lastPos *tablePos
	added := 0
	for step >= 0 {
		pen := step + s.maxRemaining() - total
		box := step - added - max(0, pen)
		added += box + max(0, -pen)
		tp := &tablePos{row: s.rows[s.row], firstIn: len(out) == 0}
		var fns []*footnoteBody
		for _, a := range s.active {
			tp.parts = append(tp.parts, a.part())
			if a.includedLast() {
				fns = append(fns, a.next.fns...)
				a.next.fns = nil
			}
		}
		if s.delaying {
			tp.newPage = s.rows[s.row+1]
		}
		lastPos = tp
		out = append(out, &elem{kind: eBox, w: box, fns: fns, pos: &pos{lm: b, tc: tp}})
		w := max(0, pen)
		hfp := &tableHFBreak{}
		if body {
			if !t.omitHeader {
				w += t.headNet
				hfp.head = t.headEls
			}
			if !t.omitFooter {
				w += t.footNet
				hfp.foot = t.footEls
			}
		}
		k := b.keepTogether()
		stepPen := 0
		for _, a := range s.active {
			k = k.cmp(a.kNext)
			if a.includedLast() {
				stepPen = max(stepPen, a.next.penVal)
			} else {
				stepPen = max(stepPen, a.prev.penVal)
			}
		}
		if !s.rowDone {
			k = k.cmp(rowKeep(s.rows[s.row].node, "keep-together"))
		} else if s.row < len(s.rows)-1 {
			k = k.cmp(s.rows[s.row].keepNext())
			k = k.cmp(s.rows[s.row+1].keepPrev())
			s.cls = compareBreaks(s.cls, s.rows[s.row].breakAfter())
			s.cls = compareBreaks(s.cls, s.rows[s.row+1].breakBefore())
		}
		p := k.penalty()
		if s.smallRow {
			s.smallRow = false
			p = kInfinite
		}
		p = max(p, stepPen)
		cls := k.cls
		if s.cls != clsAuto {
			p, cls = -kInfinite, s.cls
		}
		out = append(out, &elem{kind: eBreak, w: w, pen: p, cls: cls, pos: &pos{lm: b, hfp: hfp}, bm: c.bm, am: c.am})
		step = s.nextStep()
		if pen < 0 {
			out = append(out, &elem{kind: eGlue, w: -pen, aux: true})
		}
	}
	lastPos.lastIn = true
	return out
}

func (s *stepper) rowFirstStep(cells []*activeCell) {
	for _, a := range cells {
		s.firstStep = max(s.firstStep, a.next.total)
	}
}

func (s *stepper) signal(step int) {
	s.cls = clsAuto
	for _, a := range s.active {
		s.cls = compareBreaks(s.cls, a.signal(step))
	}
}

func (s *stepper) minStep() int {
	m := -1
	for _, a := range s.active {
		if n := a.nextStep(); n >= 0 && (m < 0 || n < m) {
			m = n
		}
	}
	return m
}

func (s *stepper) nextStep() int {
	if s.rowDone {
		if s.row == len(s.rows)-1 {
			return -1
		}
		s.rowDone = false
		var keep []*activeCell
		for _, a := range s.active {
			if a.endRow != s.row {
				keep = append(keep, a)
			}
		}
		s.active = keep
		s.delaying = true
	}
	step := s.minStep()
	if !s.delaying {
		step = s.lastStepOfRow(step)
	} else if step < 0 || step >= s.firstStep || step > s.rows[s.row].explicit.max {
		s.delaying = false
		s.row++
		for _, a := range s.active {
			a.nextRowStarts()
		}
		s.active = append(s.active, s.soon...)
		s.soon = nil
		for _, a := range s.active {
			a.increase(s.firstStep)
		}
		step = s.lastStepOfRow(s.firstStep)
	}
	s.signal(step)
	return step
}

// lastStepOfRow finishes the row when all cells ending on it fit into step.
func (s *stepper) lastStepOfRow(step int) int {
	s.rowDone = true
	for _, a := range s.active {
		if a.endRow == s.row && !(a.next.total <= step && a.next.end == len(a.els)-1) {
			s.rowDone = false
		}
	}
	if !s.rowDone {
		return step
	}
	last := 0
	for _, a := range s.active {
		if a.endRow == s.row {
			last = max(last, a.lastStep())
		}
	}
	for _, a := range s.active {
		a.rowEnds(s.row)
		if a.endRow != s.row {
			a.increase(last)
		}
	}
	if last < step {
		s.smallRow = true
	}
	if s.row < len(s.rows)-1 {
		s.prevRows += s.rows[s.row].height.opt
		for _, c := range s.rows[s.row+1].cells {
			s.soon = append(s.soon, s.t.activate(c, s.rows[s.row+1], s.row+1, s.prevRows))
		}
		s.rowFirstStep(s.soon)
	}
	return last
}

// ---------- painting ----------

// tableFrag is the part of a table on one page.
type tableFrag struct {
	frag
	ops []func(r *renderCtx, x, y float64)
	in  []*frag // the cells
}

func (f *tableFrag) render(r *renderCtx, ox, y float64) {
	f.frag.render(r, ox, y)
	x := ox + f.x + f.b[3].w + f.p[3]
	y += f.b[0].w + f.p[0]
	for _, op := range f.ops {
		op(r, x, y)
	}
}

func (b *block) tableAreas(ps []*pos, adj float64) []area {
	t := b.tbl
	p := &rowPainter{t: t, f: &tableFrag{frag: *b.newFrag(ps)}, adj: adj, firstOnPage: -1,
		cellFirst: make([]bool, len(t.cols)), first: make([]*cellPart, len(t.cols)), last: make([]*cellPart, len(t.cols)),
		heights: make([]int, len(t.cols)), firstRow: -1}
	var head, foot []*elem
	var body []*tablePos
	var last *pos
	for _, q := range ps {
		if q.brk && q.inner != nil {
			q = q.inner
		}
		if q.lm != child(b) {
			continue
		}
		last = q
		switch {
		case q.hf != nil && q.hf.header:
			head = q.hf.els
		case q.hf != nil:
			foot = q.hf.els
		case q.tc != nil:
			body = append(body, q.tc)
		}
	}
	if last != nil && last.hfp != nil {
		if last.hfp.head != nil {
			head = last.hfp.head
		}
		if last.hfp.foot != nil {
			foot = last.hfp.foot
		}
		p.brokenFoot = last.hfp.foot != nil
	}
	part := func(els []*elem) []*tablePos {
		var l []*tablePos
		for _, e := range els {
			if e.pos != nil && e.pos.tc != nil {
				l = append(l, e.pos.tc)
			}
		}
		return l
	}
	if head != nil {
		if t.headPainted {
			p.f.notes = append(p.f.notes, t.headFn...)
		}
		t.headPainted = true
		p.part(part(head), true, false)
	}
	if len(body) > 0 {
		for i := range p.cellFirst {
			p.cellFirst[i] = true
		}
		for i := 0; i < len(body); {
			j := i
			for j < len(body) && body[j].row.part == body[i].row.part {
				j++
			}
			p.part(body[i:j], j == len(body), j == len(body) && foot == nil)
			i = j
		}
		for i := range p.cellFirst {
			p.cellFirst[i] = false
		}
	}
	if foot != nil {
		p.part(part(foot), true, true)
		if p.brokenFoot {
			p.f.late = append(p.f.late, t.footFn...)
		}
	}
	h := p.offset + p.f.decoB()
	p.f.h = pt(h)
	a := area{it: p.f, h: h, sb: b.effB.eff(adj), sa: b.effA.eff(adj)}
	b.resetSpaces()
	return []area{a}
}

type rowPainter struct {
	t           *table
	f           *tableFrag
	adj         float64
	brokenFoot  bool
	offset      int // top of the current row
	cur         *effRow
	firstRow    int
	firstOnPage int
	lastOnPage  bool
	offsets     []int
	heights     []int
	cellFirst   []bool
	first, last []*cellPart
	partTop     int
}

func (p *rowPainter) op(f func(r *renderCtx, x, y float64)) { p.f.ops = append(p.f.ops, f) }

func (p *rowPainter) part(ps []*tablePos, lastInPart, lastOnPage bool) {
	if len(ps) == 0 {
		return
	}
	p.partTop = p.offset
	for _, tp := range ps {
		if p.cur == nil {
			p.cur = tp.newPage
			if p.cur == nil {
				p.cur = tp.row
			}
		} else if tp.row.index > p.cur.index {
			p.flush(false, false)
			p.cur = tp.row
		}
		if p.firstRow < 0 {
			p.firstRow = p.cur.index
			if p.firstOnPage < 0 {
				p.firstOnPage = p.firstRow
			}
		}
		for i := range tp.parts {
			cp := &tp.parts[i]
			c := cp.c.col
			if p.first[c] == nil {
				p.first[c] = cp
				p.heights[c] = cp.bpBefore
				if p.cellFirst[c] {
					p.heights[c] = cp.bpBeforeFirst
				}
			} else {
				p.heights[c] += cp.condBefore
			}
			p.heights[c] += cp.length
			p.last[c] = cp
		}
	}
	p.flush(lastInPart, lastOnPage)
}

func (p *rowPainter) rowTop(i int) int { return p.offsets[i-p.firstRow] }

func (p *rowPainter) flush(lastInPart, lastOnPage bool) {
	if p.cur == nil {
		return
	}
	t := p.t
	for i := len(p.offsets); i <= p.cur.index-p.firstRow; i++ {
		p.offsets = append(p.offsets, p.offset)
	}
	firstPart, lastPart := true, true
	h := 0
	p.lastOnPage = lastOnPage
	for i, g := range p.cur.units {
		if g.cell == nil {
			continue
		}
		if g.dc == 0 && (lastInPart || g.lastRow()) && p.first[i] != nil {
			l := p.last[i]
			ch := p.heights[i] + l.condAf
			if lastInPart {
				ch += l.bpAfterLast
			} else {
				ch += l.bpAfter
			}
			h = max(h, p.rowTop(max(p.first[i].c.row, p.firstRow))+ch-p.offset)
		}
		if p.first[i] != nil && p.first[i].start != 0 {
			firstPart = false
		}
		if p.last[i] != nil && !p.last[i].last {
			lastPart = false
		}
	}
	side := func(whole, edge bool) int {
		if !whole {
			return bRest
		}
		if edge {
			return bLeading
		}
		return bNormal
	}
	for i, g := range p.cur.units {
		if g.cell == nil {
			if t.collapse {
				p.emptyUnit(g, i, h, side(firstPart, p.cellFirst[i]), side(lastPart, lastInPart))
				p.cellFirst[i] = false
			}
			continue
		}
		if g.dc == 0 && (lastInPart || g.lastRow()) && p.first[i] != nil {
			f, l := p.first[i], p.last[i]
			p.cell(f.c, f.start, l.end, h, side(f.start == 0, p.cellFirst[i]), side(l.last, lastInPart))
			p.first[i] = nil
			for k := i; k < i+g.cell.cs; k++ {
				p.cellFirst[k] = false
			}
		}
	}
	p.offset += h
	if lastInPart {
		p.cur = nil
		p.firstRow = -1
		p.offsets = nil
		p.firstOnPage = math.MaxInt
	}
}

// contentBetween is the height of the elements start..end of a cell.
func contentBetween(els []*elem, start, end int) int {
	i := start
	for i <= end && !els[i].isBox() {
		i++
	}
	if i > end {
		return 0
	}
	n := 0
	for ; i < end; i++ {
		if els[i].isBox() || els[i].isGlue() {
			n += els[i].w
		}
	}
	e := els[end]
	switch {
	case e.filler && e.isPenalty():
		n += e.contentLen
	case !e.filler:
		n += e.w
	}
	return n
}

func (p *rowPainter) cell(c *cellInfo, start, end, rowH, before, after int) {
	t := p.t
	startRow := max(c.row, p.firstRow)
	top := p.rowTop(startRow)
	total := rowH + p.offset - top
	r0, r1 := startRow-c.row, p.cur.index-c.row
	bw, aw := t.before(c, r0, before), t.after(c, r1, after)
	padB, padA := c.pad(0, before == bRest), c.pad(2, after == bRest)
	padRect := total - bw - aw
	inner := padRect - padB - padA

	cb := c.blk
	f := &frag{src: cb, first: start == 0}
	f.x = pt(c.x) + cb.left - cb.p[3]
	f.w = cb.p[3] + cb.width + cb.p[1]
	f.p = [4]float64{pt(padB), cb.p[1], pt(padA), cb.p[3]}
	f.h = pt(padRect)
	y := top + bw
	// backgrounds of the column, the part and the row show through
	x, w, h := f.x, f.w, f.h
	for _, n := range []*Node{t.cols[c.col].node, p.cur.part, c.from.node} {
		if n == nil {
			continue
		}
		if col, ok := ParseColor(n.Props["background-color"]); ok && col.A > 0 {
			p.op(func(r *renderCtx, tx, ty float64) { r.fillRect(tx+x, ty+pt(y), w, h, col) })
		}
	}
	used := 0
	if start <= end {
		used = contentBetween(c.els, start, end)
	}
	var as []area
	if used < inner {
		switch cb.displayAlign {
		case "center":
			as = append(as, area{h: (inner - used) / 2})
		case "after":
			as = append(as, area{h: inner - used})
		}
	}
	if start <= end {
		notifyConditionals(c.els, start, end, previousBreak(c.els, start))
		var ps []*pos
		for _, e := range c.els[start : end+1] {
			if e.pos != nil && (e.pos.lm != nil || (e.pos.brk && len(ps) > 0)) {
				ps = append(ps, e.pos)
			}
		}
		as = append(as, childAreas(cb, ps, p.adj)...)
	}
	f.kids, _ = stack(as, 0)
	p.f.in = append(p.f.in, f)
	p.paint(c, f, y, top, r0, r1, rowH, before, after)
}

// paint draws the borders and the content of a cell whose padding box is f.
func (p *rowPainter) paint(c *cellInfo, f *frag, y, top, r0, r1, rowH, before, after int) {
	t := p.t
	cb := c.blk
	if id := rowID(c); id != "" && f.first {
		p.op(func(r *renderCtx, _, ty float64) { r.registerID(id, ty+pt(top)) })
	}
	if !t.collapse {
		if c.node.Get("empty-cells") == "hide" {
			// FOP takes every cell for an empty one here: neither border nor background,
			// and the content is not moved down by them
			hidden := *cb
			hidden.bg, hidden.bgImg = Color{}, nil
			f.src = &hidden
			y = top
		} else {
			f.b = cb.b
			if t.before(c, r0, before) == 0 {
				f.b[0].w = 0
			}
			if t.after(c, r1, after) == 0 {
				f.b[2].w = 0
			}
			f.x -= f.b[3].w
			f.w += f.b[3].w + f.b[1].w
			f.h += f.b[0].w + f.b[2].w
			y -= mpt(f.b[0].w)
		}
		p.op(func(r *renderCtx, tx, ty float64) { f.render(r, tx, ty+pt(y)) })
		return
	}
	outer := [4]bool{p.firstOnPage == c.row+r0, c.col+c.cs == len(t.cols), p.lastOnPage, c.col == 0}
	edges := func(x, ey, w, h int, b [4]*bspec) func(r *renderCtx, tx, ty float64) {
		return collapsedBorders(x, ey, w, h, b, outer)
	}
	if c.rs == 1 && c.cs == 1 {
		g := c.rows[0][0]
		draw := edges(c.x, top, c.w, rowH+p.offset-top, [4]*bspec{g.bb[before], g.be, g.ba[after], g.bs})
		p.op(func(r *renderCtx, tx, ty float64) {
			f.pre = func(r *renderCtx) { draw(r, tx, ty) }
			f.render(r, tx, ty+pt(y))
		})
		return
	}
	for row := r0; row <= r1; row++ {
		ry := p.rowTop(c.row + row)
		h := rowH
		if row < r1 {
			h = p.rowTop(c.row+row+1) - ry
		}
		for k, g := range c.rows[row] {
			var b [4]*bspec
			if row == r0 {
				b[0] = g.bb[before]
			}
			if row == r1 {
				b[2] = g.ba[after]
			}
			if k == 0 {
				b[3] = g.bs
			}
			if k == c.cs-1 {
				b[1] = g.be
			}
			p.op(edges(t.colX[c.col+k], ry, t.colX[c.col+k+1]-t.colX[c.col+k], h, b))
		}
	}
	p.op(func(r *renderCtx, tx, ty float64) { f.render(r, tx, ty+pt(y)) })
}

func rowID(c *cellInfo) string {
	if c.from.node == nil || c.from.cells[0] != c {
		return ""
	}
	return c.from.node.Props["id"]
}

// emptyUnit draws the borders where the grid has no cell.
func (p *rowPainter) emptyUnit(g *gridUnit, col, h, before, after int) {
	t := p.t
	p.op(collapsedBorders(t.colX[col], p.offset, t.colX[col+1]-t.colX[col], h, [4]*bspec{g.bb[before], g.be, g.ba[after], g.bs},
		[4]bool{p.firstOnPage == p.cur.index, col == len(t.cols)-1, p.lastOnPage, col == 0}))
}

// collapsedBorders paints collapsed borders centred on the edges of a grid box.
func collapsedBorders(x, y, w, h int, b [4]*bspec, outer [4]bool) func(r *renderCtx, tx, ty float64) {
	var bd [4]border
	var mode [4]int
	var half [4]int
	any := false
	for i, s := range b {
		bd[i] = border{style: "none"}
		if s != nil && s.width() > 0 {
			bd[i] = s.border
			any = true
			half[i] = s.width() / 2
		}
		mode[i] = brInner
		if outer[i] {
			mode[i] = brOuter
		}
	}
	x, y, w, h = x-half[3], y-half[0], w+half[3]+half[1], h+half[0]+half[2]
	return func(r *renderCtx, tx, ty float64) {
		if any {
			r.drawBorders(tx+pt(x), ty+pt(y), pt(w), pt(h), bd, mode)
		}
	}
}
