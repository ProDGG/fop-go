package fo

import "math"

// Layout managers: every block-level object generates an element list (next),
// and after the page breaks are chosen turns the elements between two breaks
// into a fragment (areas). Ported from Apache FOP's BlockStackingLayoutManager,
// BlockLayoutManager, BlockContainerLayoutManager, ListItemLayoutManager.

// vitem is something that can be painted at a position.
type vitem interface {
	height() float64
	render(r *renderCtx, x, y float64)
}

// kctx is FOP's LayoutContext as far as element generation needs it.
type kctx struct {
	bm, am        []*elem // borders and padding of the ancestors, repeated at breaks
	kNext, kPrev  keepv
	brkB, brkA    int
	suppressBreak bool
}

func (c *kctx) addNext(k keepv) { c.kNext = c.kNext.cmp(k) }
func (c *kctx) addPrev(k keepv) { c.kPrev = c.kPrev.cmp(k) }

// child is a layout object that stacks in the block-progression direction.
type child interface {
	next(c *kctx) []*elem // the elements up to the next forced break
	done() bool
	areas(ps []*pos, adj float64) []area
}

// area is a painted piece with the spaces around it.
type area struct {
	it     vitem
	h      int
	sb, sa int
	dx     float64
}

type lmKind uint8

const (
	lkBlock     lmKind = iota
	lkPlain            // no borders, spaces or keeps: flow, static content, footnote body
	lkPart             // list-item-label, list-item-body
	lkContainer        // block-container
	lkItem             // list-item
	lkCell             // table-cell
	lkTable
)

type spacev struct {
	len   mom
	cond  bool // discarded at a break
	force bool
	prec  int
}

// block is a block-level formatting object prepared for one reference width.
type block struct {
	kind        lmKind
	node        *Node
	par         *block
	left, width float64 // border box, relative to the parent's content box
	b           [4]border
	p           [4]float64
	bRet, pRet  [4]bool // conditionality="retain"
	bg          Color
	bgImg       *imageData
	bgRepeat    string
	kids        []child
	spB, spA    *spacev
	kt, kn, kp  keepv
	bBefore     int
	bAfter      int
	orphans     int
	widows      int
	span        bool

	// block-container
	fixedH       bool
	bpd          int  // content height when fixedH
	clipH        bool // content overflowing it is clipped
	noInset      bool // the content, not the border box, is at the given position
	displayAlign string

	ids     []string
	markers []*markerDef

	label, body *block // list-item
	labelEls    []*elem
	bodyEls     []*elem
	tbl         *table

	// state of the element generation
	cur               int
	fin               bool
	bbServed, fvStart bool
	npos              int
	skipped           int  // children laid out on pages of another width
	resumed           bool // continues content begun there
	box               *contained

	// what is in effect in the current fragment
	noBB, noBA, noPB, noPA bool
	effB, effA             *mom
}

type markerDef struct {
	class string
	node  *Node
}

func newBlock() *block { return &block{orphans: 2, widows: 2} }

// setKids adopts items; adjacent lines form one child.
func (b *block) setKids(items []vitem) {
	b.kids = nil
	for _, it := range items {
		switch t := it.(type) {
		case *lineBox:
			if n := len(b.kids); n > 0 {
				if lr, ok := b.kids[n-1].(*lineRun); ok {
					lr.lines = append(lr.lines, t)
					continue
				}
			}
			b.kids = append(b.kids, &lineRun{par: b, lines: []*lineBox{t}})
		case *block:
			t.par = b
			b.kids = append(b.kids, t)
		case child:
			b.kids = append(b.kids, t)
		}
	}
}

func (b *block) height() float64                     { return 0 }
func (b *block) render(*renderCtx, float64, float64) {}

func (b *block) deco(side int) float64 { return b.b[side].w + b.p[side] }

func (b *block) done() bool { return b.fin }

func (b *block) pos(inner *pos) *pos {
	b.npos++
	return &pos{lm: b, inner: inner, idx: b.npos}
}

// wrap makes the elements of a child belong to b.
func (b *block) wrap(els []*elem, force bool) []*elem {
	for _, e := range els {
		if force || e.lm() != child(b) {
			e.pos = b.pos(e.pos)
		}
	}
	return els
}

func (b *block) keepTogether() keepv {
	switch b.kind {
	case lkPlain, lkCell:
		return keepAuto
	}
	k := b.kt
	if b.par != nil {
		k = k.cmp(b.par.keepTogether())
	}
	return k
}

func (b *block) breakBefore() int {
	k := b.bBefore
	if b.kind == lkItem {
		for _, p := range []*block{b.label, b.body} {
			if p != nil {
				k = compareBreaks(k, p.breakBefore())
			}
		}
		return k
	}
	if b.cur < len(b.kids) {
		// FOP does not look into a list-block (it is no BreakOpportunity)
		if c, ok := b.kids[b.cur].(*block); ok && !(c.kind == lkBlock && c.node != nil && c.node.Name == "list-block") {
			k = compareBreaks(k, c.breakBefore())
		}
	}
	return k
}

func forcedBreak(b *block, cls int, c *kctx) *elem {
	return &elem{kind: eBreak, pen: -kInfinite, cls: cls, pos: &pos{lm: b}, bm: c.bm, am: c.am}
}

// serveBreakBefore emits the break before the object once.
func (b *block) serveBreakBefore(c *kctx) *elem {
	if b.bbServed {
		return nil
	}
	b.bbServed = true
	if c.suppressBreak {
		return nil
	}
	if k := b.breakBefore(); k != clsAuto {
		return forcedBreak(b, k, c)
	}
	return nil
}

func (b *block) spaceEl(s *spacev, after bool) []*elem {
	if s == nil || (s.len.min == 0 && s.len.max == 0) {
		return nil
	}
	return []*elem{{kind: eSpace, len: s.len, cond: s.cond, force: s.force, prec: s.prec, after: after, own: b, pos: &pos{lm: b}}}
}

// decoEls are the border and padding elements of one edge.
func (b *block) decoEls(after, first, last bool) []*elem {
	side := 0
	if after {
		side = 2
	}
	var l []*elem
	mk := func(k ekind, w float64, retain bool) {
		if w := mpt(w); w > 0 {
			l = append(l, &elem{kind: k, len: fixedMom(w), cond: !retain, first: first, last: last, after: after, own: b, pos: &pos{lm: b}})
		}
	}
	if after {
		mk(ePadding, b.p[side], b.pRet[side])
		mk(eBorder, b.b[side].w, b.bRet[side])
	} else {
		mk(eBorder, b.b[side].w, b.bRet[side])
		mk(ePadding, b.p[side], b.pRet[side])
	}
	return l
}

func (b *block) firstMarks(c *kctx) []*elem {
	var l []*elem
	if !b.fvStart || b.kind == lkItem {
		l = b.spaceEl(b.spB, false)
		if b.kind != lkItem {
			c.addPrev(b.kp)
		}
	}
	l = append(l, b.decoEls(false, !b.fvStart, false)...)
	b.fvStart = true
	b.pendingMarks(c)
	return l
}

func (b *block) pendingMarks(c *kctx) {
	c.bm = append(append([]*elem{}, c.bm...), b.decoEls(false, false, false)...)
	c.am = append(append([]*elem{}, c.am...), b.decoEls(true, false, false)...)
}

func (b *block) lastMarks(c *kctx) []*elem {
	l := append(b.decoEls(true, false, true), b.spaceEl(b.spA, true)...)
	c.bm, c.am = nil, nil
	return l
}

func (b *block) auxBox() *elem { return &elem{kind: eBox, pos: b.pos(nil), aux: true} }

// inBetween adds the break opportunity between two children.
func (b *block) inBetween(l []*elem, parent, cc *kctx) []*elem {
	kt := b.keepTogether()
	if !kt.auto() || !parent.kNext.auto() || !cc.kPrev.auto() {
		k := kt.cmp(parent.kNext)
		parent.kNext = keepAuto
		k = k.cmp(cc.kPrev)
		cc.kPrev = keepAuto
		return append(l, &elem{kind: eBreak, pen: k.penalty(), cls: k.cls, pos: &pos{lm: b}, bm: parent.bm, am: parent.am})
	}
	if len(l) == 0 {
		return l
	}
	last := l[len(l)-1]
	if last.isGlue() || ((last.kind == ePen || last.kind == eBreak) && last.pen < kInfinite) {
		return l
	}
	return append(l, &elem{kind: eBreak, pos: &pos{lm: b}, bm: parent.bm, am: parent.am})
}

func (b *block) next(c *kctx) []*elem {
	switch b.kind {
	case lkItem:
		return b.itemNext(c)
	case lkContainer:
		return b.containerNext(c)
	case lkTable:
		return b.tableNext(c)
	case lkPart:
		var l []*elem
		for {
			l = append(l, b.stackNext(c)...)
			if b.fin {
				return l
			}
		}
	}
	return b.stackNext(c)
}

func (b *block) stackNext(c *kctx) []*elem {
	b.resetSpaces()
	if e := b.serveBreakBefore(c); e != nil {
		return []*elem{e}
	}
	els := b.firstMarks(c)
	var content []*elem
	var forced *elem
	for b.cur < len(b.kids) {
		k := b.kids[b.cur]
		cc := &kctx{bm: c.bm, am: c.am, suppressBreak: b.cur == 0}
		ce := k.next(cc)
		if k.done() {
			b.cur++
		}
		if len(content) == 0 {
			c.addPrev(cc.kPrev)
		}
		if len(ce) == 0 {
			continue
		}
		if len(content) > 0 && !startsWithForced(ce) {
			content = b.inBetween(content, c, cc)
		}
		atEnd := b.cur == len(b.kids) // nothing follows
		if len(ce) == 1 && startsWithForced(ce) {
			if atEnd {
				forced = ce[0]
				c.bm, c.am = nil, nil
				break
			}
			if len(content) == 0 {
				els = append(els, b.auxBox())
			}
			return append(els, b.wrap(append(content, ce...), false)...)
		}
		content = append(content, ce...)
		if endsWithForced(ce) {
			if atEnd {
				forced = content[len(content)-1]
				content = content[:len(content)-1]
				c.bm, c.am = nil, nil
				break
			}
			return append(els, b.wrap(content, false)...)
		}
		c.addNext(cc.kNext)
	}
	if len(content) > 0 {
		els = append(els, b.wrap(content, false)...)
	} else if forced == nil {
		els = append(els, b.auxBox())
	}
	els = append(els, b.lastMarks(c)...)
	if forced == nil {
		if b.bAfter != clsAuto {
			els = append(els, forcedBreak(b, b.bAfter, c))
		}
	} else {
		forced.bm, forced.am = nil, nil
		els = append(els, forced)
	}
	c.addNext(b.kn)
	b.fin = true
	return els
}

func (b *block) resetSpaces() {
	b.noBB, b.noBA, b.noPB, b.noPA = false, false, false, false
	b.effB, b.effA = nil, nil
}

// notifyLen records the resolved length of one of the object's own elements.
func (b *block) notifyLen(e *elem, l *mom) {
	switch e.kind {
	case eSpace:
		if e.after {
			b.effA = l
		} else {
			b.effB = l
		}
	case eBorder:
		if l == nil {
			if e.after {
				b.noBA = true
			} else {
				b.noBB = true
			}
		}
	case ePadding:
		if l == nil {
			if e.after {
				b.noPA = true
			} else {
				b.noPB = true
			}
		}
	}
}

// ---------- fragments ----------

type fkid struct {
	it     vitem
	dx, dy float64
}

// frag is the part of a block between two breaks.
type frag struct {
	src   *block
	x, w  float64 // border box, relative to the parent's content box
	h     float64 // height of the border box
	b     [4]border
	p     [4]float64
	kids  []fkid
	first bool
	pre   func(r *renderCtx) // painted between background and content

	// footnotes of a repeated table header or footer (outermost fragments pass them up)
	notes, late [][]*elem
}

func (f *frag) height() float64 { return f.h }

func (f *frag) render(r *renderCtx, ox, y float64) {
	b := f.src
	x := ox + f.x
	for _, id := range b.ids {
		r.registerID(id, y)
	}
	if f.first && len(b.markers) > 0 {
		r.addMarkers(b.markers)
	}
	cx, cy := x+f.b[3].w+f.p[3], y+f.b[0].w+f.p[0]
	if b.kind == lkContainer {
		// FOP places the content of a container below its border and padding
		// even on a page where these are left out
		cy = y + b.b[0].w + b.p[0]
	}
	if b.noInset {
		// the content origin is the given position; border and padding extend outwards
		cx, cy = x, y
		x, y = x-f.b[3].w-f.p[3], y-f.b[0].w-f.p[0]
	}
	r.drawDecor(b, f.b, x, y, f.w, f.h)
	if f.pre != nil {
		f.pre(r)
	}
	if b.clipH {
		r.clipStart(cx, cy, f.w-f.b[3].w-f.p[3]-f.b[1].w-f.p[1], f.h-pt(f.decoB()))
		defer r.clipEnd()
	}
	for _, k := range f.kids {
		k.it.render(r, cx+k.dx, cy+k.dy)
	}
}

func pt(m int) float64 { return float64(m) / 1000 }

// stack places areas below each other and returns the height they take.
func stack(as []area, y int) ([]fkid, int) {
	var l []fkid
	for _, a := range as {
		y += a.sb
		if a.it != nil {
			l = append(l, fkid{a.it, a.dx, pt(y)})
		}
		y += a.h + a.sa
	}
	return l, y
}

// childAreas lets the children add the areas for the positions of b.
func childAreas(b child, ps []*pos, adj float64) []area {
	var res []area
	var group []*pos
	flush := func() {
		if len(group) > 0 {
			res = append(res, group[0].lm.areas(group, adj)...)
		}
		group = nil
	}
	for _, p := range ps {
		if p.lm == nil {
			if p.brk && len(group) > 0 {
				group = append(group, p) // a table looks at the break it ends with
			}
			continue
		}
		in := p.inner
		if in == nil || in.lm == nil || in.lm == b {
			continue
		}
		if len(group) > 0 && group[0].lm != in.lm {
			flush()
		}
		group = append(group, in)
	}
	flush()
	return res
}

// newFrag starts a fragment with the borders and padding now in effect.
func (b *block) newFrag(ps []*pos) *frag {
	f := &frag{src: b, x: b.left, w: b.width, b: b.b, p: b.p}
	if b.noBB {
		f.b[0].w = 0
	}
	if b.noBA {
		f.b[2].w = 0
	}
	if b.noPB {
		f.p[0] = 0
	}
	if b.noPA {
		f.p[2] = 0
	}
	for _, p := range ps {
		if p.idx == 1 {
			f.first = true
		}
	}
	return f
}

func (f *frag) decoB() int { return mpt(f.b[0].w) + mpt(f.p[0]) + mpt(f.b[2].w) + mpt(f.p[2]) }

func (b *block) areas(ps []*pos, adj float64) []area {
	switch b.kind {
	case lkPlain:
		return childAreas(b, ps, adj)
	case lkItem:
		return b.itemAreas(ps, adj)
	case lkTable:
		return b.tableAreas(ps, adj)
	}
	f := b.newFrag(ps)
	h := 0
	if b.box != nil {
		h = b.bpd
		f.kids, _ = stack(b.box.areas(), 0)
	} else {
		f.kids, h = stack(childAreas(b, ps, adj), 0)
	}
	h += f.decoB()
	f.h = pt(h)
	a := area{it: f, h: h, sb: b.effB.eff(adj), sa: b.effA.eff(adj)}
	b.resetSpaces()
	return []area{a}
}

// ---------- lines ----------

// lineRun is a run of lines between block-level children (LineLayoutManager).
type lineRun struct {
	par   *block
	lines []*lineBox
	fin   bool

	resumed bool
}

func (l *lineRun) done() bool { return l.fin }

func (l *lineRun) next(c *kctx) []*elem {
	l.fin = true
	k := l.par.keepTogether()
	brk := func() *elem {
		return &elem{kind: eBreak, pen: k.penalty(), cls: k.cls, pos: &pos{lm: l}, bm: c.bm, am: c.am}
	}
	var els []*elem
	for i, ln := range l.lines {
		if i > 0 {
			if ln.paraID != l.lines[i-1].paraID {
				els = append(els, brk())
			} else if ln.idx >= l.par.orphans && ln.idx <= ln.nlines-l.par.widows {
				els = append(els, brk())
			}
		}
		els = append(els, &elem{kind: eBox, w: mpt(ln.h), fns: ln.fns, pos: &pos{lm: l, line: ln}})
	}
	return els
}

func (l *lineRun) areas(ps []*pos, _ float64) []area {
	var res []area
	for _, p := range ps {
		if p.line != nil {
			res = append(res, area{it: p.line, h: mpt(p.line.h)})
		}
	}
	return res
}

// ---------- boxes that never break ----------

// solid is a child laid out in advance: a rotated container, a spacer.
type solid struct {
	it  vitem
	h   int
	own *block // spaces and keeps
	fin bool
}

func (s *solid) height() float64                   { return s.it.height() }
func (s *solid) render(r *renderCtx, x, y float64) { s.it.render(r, x, y) }
func (s *solid) done() bool                        { return s.fin }

func (s *solid) next(c *kctx) []*elem {
	s.fin = true
	var l []*elem
	if s.own != nil {
		c.addPrev(s.own.kp)
		l = s.own.spaceEl(s.own.spB, false)
	}
	l = append(l, &elem{kind: eBox, w: s.h, pos: &pos{lm: s}})
	if s.own != nil {
		l = append(l, s.own.spaceEl(s.own.spA, true)...)
		c.addNext(s.own.kn)
		for _, e := range l {
			e.pos = &pos{lm: s}
		}
	}
	return l
}

func (s *solid) areas(_ []*pos, adj float64) []area {
	a := area{it: s.it, h: s.h}
	if s.own != nil {
		a.sb, a.sa = s.own.effB.eff(adj), s.own.effA.eff(adj)
		s.own.resetSpaces()
	}
	return []area{a}
}

// ---------- block-container ----------

func (b *block) containerNext(c *kctx) []*elem {
	b.resetSpaces()
	if e := b.serveBreakBefore(c); e != nil {
		return []*elem{e}
	}
	els := b.firstMarks(c)
	if b.fixedH {
		b.box = b.contain(b.bpd, false)
		p := b.pos(nil)
		els = append(els, &elem{kind: eBox, w: b.bpd, pos: p})
	} else {
		var content []*elem
		started := false
		for b.cur < len(b.kids) {
			k := b.kids[b.cur]
			cc := &kctx{suppressBreak: b.cur == 0}
			ce := k.next(cc)
			if k.done() {
				b.cur++
			}
			if len(content) == 0 && !cc.kPrev.auto() {
				c.addPrev(cc.kPrev)
				cc.kPrev = keepAuto
			}
			if len(ce) == 1 && startsWithForced(ce) {
				return append(els, b.wrap(append(content, ce...), false)...)
			}
			if started {
				content = b.inBetween(content, c, cc)
			}
			content = append(content, ce...)
			if len(ce) == 0 {
				continue
			}
			if endsWithForced(ce) {
				if b.cur == len(b.kids) {
					b.fin = true
				}
				return append(els, b.wrap(content, false)...)
			}
			c.addNext(cc.kNext)
			started = true
		}
		els = append(els, b.wrap(content, false)...)
	}
	els = append(els, b.lastMarks(c)...)
	if b.bAfter != clsAuto {
		els = append(els, forcedBreak(b, b.bAfter, c))
	}
	c.addNext(b.kn)
	b.fin = true
	return els
}

// contained is content broken on its own: containers with a height, static
// content, the footnote separator (AbstractBreaker with a single part).
type contained struct {
	b     *block
	seq   *blockSeq
	alg   *pageBreaking
	align string
	total int
}

// endSequence closes the elements up to a forced break at brk (nil: the end).
func endSequence(els []*elem, brk *pos) *blockSeq {
	for len(els) > 0 && !els[len(els)-1].isBox() {
		els = els[:len(els)-1]
	}
	if len(els) == 0 {
		return nil
	}
	return &blockSeq{els: append(els, infPenalty(), &elem{kind: eGlue, st: 10000000}, &elem{kind: ePen, pen: -kInfinite, cls: clsUnset, pos: brk}), ignoreEnd: 3}
}

// contain lays out the children of b in a height of bpd.
func (b *block) contain(bpd int, auto bool) *contained {
	var els []*elem
	for i := 0; i < len(b.kids); {
		c := &kctx{}
		els = append(els, b.wrap(b.kids[i].next(c), false)...)
		if b.kids[i].done() {
			i++
		}
	}
	res := &contained{b: b, align: b.displayAlign}
	if res.seq = endSequence(resolveElements(els), nil); res.seq == nil {
		return res
	}
	res.alg = &pageBreaking{seq: res.seq, width: bpd, autoH: auto, favorSingle: b.kind == lkContainer}
	res.alg.find(0, true)
	res.total = res.alg.totalWidth
	return res
}

// areas places all the content as one part.
func (c *contained) areas() []area {
	if c.alg == nil || len(c.alg.breaks) == 0 {
		return nil
	}
	pb := c.alg.breaks[len(c.alg.breaks)-1]
	pb.at = len(c.seq.els) - 1
	pl := &partPlacer{seq: c.seq, lastBreak: -1}
	as, _ := pl.place(pb, c.align)
	return as
}

// partPlacer turns the parts of a sequence into areas, one after the other.
type partPlacer struct {
	seq       *blockSeq
	start     int
	lastBreak int
}

// place returns the areas of the part ending at pb; ok is false when it is empty.
func (pl *partPlacer) place(pb partBreak, align string) (as []area, ok bool) {
	els := pl.seq.els
	end := pb.at
	if pl.start == 0 {
		pl.start = pl.seq.ignoreStart
	}
	notifyEnd := end
	if end == len(els)-1 {
		end -= pl.seq.ignoreEnd
	}
	if end >= 0 && els[end].isGlue() {
		end--
	}
	if from := pl.seq.firstBox(pl.start); from <= end {
		ok = true
		notifyConditionals(els, from, notifyEnd, pl.lastBreak)
		var ps []*pos
		for _, e := range els[from : end+1] {
			if e.pos != nil && (e.pos.lm != nil || (e.pos.brk && len(ps) > 0)) {
				ps = append(ps, e.pos)
			}
		}
		if len(ps) > 0 {
			as = childAreas(ps[0].lm, ps, pb.ratio)
		}
		if pb.difference != 0 && len(as) > 0 {
			switch align {
			case "center":
				as = append([]area{{h: pb.difference / 2}}, as...)
			case "after":
				as = append([]area{{h: pb.difference}}, as...)
			}
		}
	}
	pl.lastBreak = end
	pl.start = pb.at + 1
	return as, ok
}

// contentFrag lays out b, a box of its own, and returns it with its border box
// height; h is the content height, or nil for as much as the content needs.
func (b *block) contentFrag(h *float64) *frag {
	f := b.newFrag(nil)
	f.first = true
	bpd := 0
	if h != nil {
		bpd = mpt(*h)
	}
	c := b.contain(bpd, h == nil)
	if h == nil {
		bpd = c.total
	}
	f.kids, _ = stack(c.areas(), 0)
	f.h = pt(bpd + f.decoB())
	return f
}

// ---------- list-item ----------

type listStep struct{ from, to [2]int }

func (b *block) itemNext(c *kctx) []*elem {
	if e := b.serveBreakBefore(c); e != nil {
		return []*elem{e}
	}
	els := b.firstMarks(c)
	var lists [2][]*elem
	var kNext [2]keepv
	for i, p := range []*block{b.label, b.body} {
		if p == nil {
			continue
		}
		cc := &kctx{bm: c.bm, am: c.am, suppressBreak: true}
		lists[i] = resolveElements(p.next(cc))
		c.addPrev(cc.kPrev)
		kNext[i] = cc.kNext
	}
	b.labelEls, b.bodyEls = lists[0], lists[1]
	els = append(els, b.wrap(b.combine(lists, kNext, c), true)...)
	els = append(els, b.lastMarks(c)...)
	if b.bAfter != clsAuto {
		els = append(els, forcedBreak(b, b.bAfter, c))
	}
	c.addNext(kNext[0])
	c.addNext(kNext[1])
	c.addNext(b.kn)
	c.addPrev(b.kp)
	b.fin = true
	b.resetSpaces()
	return els
}

// combine merges the element lists of label and body.
func (b *block) combine(lists [2][]*elem, kNext [2]keepv, c *kctx) []*elem {
	full := [2]int{contentLength(lists[0]), contentLength(lists[1])}
	part := [2]int{}
	start, end := [2]int{-1, -1}, [2]int{-1, -1}
	total := max(full[0], full[1])
	added := 0
	active := keepAuto
	var res []*elem
	for {
		step := nextListStep(&lists, &start, &end, &part)
		if step <= 0 {
			return res
		}
		for i := range lists {
			if end[i]+1 == len(lists[i]) {
				active = active.cmp(kNext[i])
			}
		}
		pen := step + max(full[0]-part[0], full[1]-part[1]) - total
		extra, stepPen, cls := 0, 0, clsAuto
		for i := range lists {
			if len(lists[i]) == 0 || end[i] < 0 {
				continue
			}
			if e := lists[i][end[i]]; e.isPenalty() {
				extra = max(extra, e.w)
				if e.forced() {
					stepPen = -kInfinite
				} else {
					stepPen = max(stepPen, e.pen)
				}
				cls = compareBreaks(cls, e.cls)
			}
		}
		boxH := step - added - pen
		pen += extra
		var fns []*footnoteBody
		for i := range lists {
			for j := max(start[i], 0); j <= end[i]; j++ {
				fns = append(fns, lists[i][j].fns...)
			}
		}
		added += boxH
		sp := &pos{lm: b, step: &listStep{from: start, to: end}}
		res = append(res, &elem{kind: eBox, w: boxH, fns: fns, pos: sp})
		if added < total {
			k := active.cmp(b.keepTogether())
			p := stepPen
			if p > -kInfinite {
				p = max(p, k.penalty())
				cls = k.cls
			}
			res = append(res, &elem{kind: eBreak, w: pen, pen: p, cls: cls, pos: sp, bm: c.bm, am: c.am})
		}
	}
}

func nextListStep(lists *[2][]*elem, start, end, part *[2]int) int {
	backup := *part
	n := 0
	for i := range lists {
		start[i] = end[i] + 1
	loop:
		for end[i]+1 < len(lists[i]) {
			end[i]++
			e := lists[i][end[i]]
			switch e.kind {
			case ePen:
				if e.pen < kInfinite {
					break loop
				}
			case eGlue:
				if end[i] > 0 && lists[i][end[i]-1].isBox() {
					break loop
				}
				part[i] += e.w
			default:
				part[i] += e.w
			}
		}
		if end[i] < start[i] {
			part[i] = backup[i]
		} else {
			n++
		}
	}
	if n == 0 {
		return 0
	}
	first := backup[0] == 0 && backup[1] == 0
	step := math.MaxInt
	if first {
		step = math.MinInt
	}
	for i := range lists {
		if end[i] < start[i] {
			continue
		}
		if first {
			step = max(step, part[i])
		} else {
			step = min(step, part[i])
		}
	}
	for i := range lists {
		if part[i] > step {
			part[i] = backup[i]
			end[i] = start[i] - 1
		}
	}
	return step
}

func (b *block) itemAreas(ps []*pos, adj float64) []area {
	var steps []*listStep
	for _, p := range ps {
		if p.lm == child(b) && p.inner != nil && p.inner.step != nil {
			steps = append(steps, p.inner.step)
		}
	}
	if len(steps) == 0 {
		return nil
	}
	from, to := steps[0].from, steps[len(steps)-1].to
	f := b.newFrag(ps)
	h := 0
	for i, p := range []*block{b.label, b.body} {
		if p == nil || from[i] > to[i] {
			continue
		}
		els := b.labelEls
		if i == 1 {
			els = b.bodyEls
		}
		notifyConditionals(els, from[i], to[i], previousBreak(els, from[i]))
		var in []*pos
		for _, e := range els[from[i] : to[i]+1] {
			if e.pos != nil && (e.pos.lm != nil || (e.pos.brk && len(in) > 0)) {
				in = append(in, e.pos)
			}
		}
		if len(in) == 0 {
			continue
		}
		kids, n := stack(p.areas(in, adj), 0)
		f.kids = append(f.kids, kids...)
		h = max(h, n)
	}
	h += f.decoB()
	f.h = pt(h)
	a := area{it: f, h: h, sb: b.effB.eff(adj), sa: b.effA.eff(adj)}
	b.resetSpaces()
	return []area{a}
}
