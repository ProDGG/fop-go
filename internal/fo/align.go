package fo

import (
	"math"
	"strings"
)

// Alignment of inline areas, ported from Apache FOP's AlignmentContext and
// ScaledBaselineTable. Offsets are in millipoints, positive upwards.

type blTable struct {
	alt, dep, xh          int // font altitude, depth (negative), x-height
	dom                   string
	off                   int
	beforeEdge, afterEdge int
}

func newBlTable(alt, dep, xh int, dom string) *blTable {
	t := &blTable{alt: alt, dep: dep, xh: xh, dom: dom}
	t.off = t.defaultOffset(dom)
	t.beforeEdge, t.afterEdge = alt-t.off, dep-t.off
	return t
}

func (t *blTable) defaultOffset(id string) int {
	round := func(f float32) int { return int(math.Floor(float64(f) + 0.5)) }
	switch id {
	case "text-before-edge":
		return t.alt
	case "hanging":
		return round(float32(t.alt) * 0.8)
	case "central":
		return (t.alt-t.dep)/2 + t.dep
	case "middle":
		return t.xh / 2
	case "mathematical":
		return round(float32(t.alt) * 0.5)
	case "ideographic", "text-after-edge":
		return t.dep
	}
	return 0
}

func (t *blTable) baseline(id string) int {
	switch id {
	case "before-edge":
		return t.beforeEdge
	case "after-edge":
		return t.afterEdge
	}
	return t.defaultOffset(id) - t.off
}

type alignCtx struct {
	h, lh, ap     int // area height, line height, alignment point (from the top)
	shift         int
	id            string // alignment baseline
	xh            int
	table, actual *blTable
	parent        *alignCtx
}

// rootAlign is the context of a line in the font of its block.
func rootAlign(st *textStyle) *alignCtx {
	a, d := st.ascDescMpt()
	t := newBlTable(a, -d, st.xHeightMpt(), "alphabetic")
	return &alignCtx{h: a + d, lh: mpt(st.lh), ap: a, id: "alphabetic", xh: t.xh, table: t, actual: t}
}

// alignProps are the alignment properties of an inline; vertical-align is
// their shorthand (VerticalAlignShorthandParser).
func alignProps(n *Node) (base, adjust, shift, dom string) {
	base, adjust, shift, dom = "baseline", "auto", "baseline", "auto"
	switch va := strings.TrimSpace(n.Props["vertical-align"]); va {
	case "", "baseline":
	case "top":
		base = "before-edge"
	case "text-top":
		base = "text-before-edge"
	case "middle":
		base = "middle"
	case "bottom":
		base = "after-edge"
	case "text-bottom":
		base = "text-after-edge"
	case "sub", "super":
		shift = va
	default:
		adjust = va
	}
	for _, p := range []struct {
		name string
		v    *string
	}{{"alignment-baseline", &base}, {"alignment-adjust", &adjust}, {"baseline-shift", &shift}, {"dominant-baseline", &dom}} {
		if v, ok := n.Own(p.name); ok && v != "" {
			*p.v = strings.TrimSpace(v)
		}
	}
	return
}

func (e *Engine) newAlign(n *Node, alt, dep, lh, xh int, p *alignCtx) *alignCtx {
	base, adjust, shift, dom := alignProps(n)
	a := &alignCtx{h: alt - dep, lh: lh, xh: xh, parent: p, table: p.table, id: base}
	parentDom := p.actual.dom
	if base == "auto" || base == "baseline" {
		a.id = parentDom
	}
	switch shift {
	case "baseline":
	case "sub":
		a.shift = int(math.Floor(-float64(xh)/2 + float64(p.actualOffset("alphabetic")) + 0.5))
	case "super":
		a.shift = p.xh + p.actualOffset("alphabetic")
	default:
		if v, ok := e.parseLength(n, shift, pt(p.lh)); ok {
			a.shift = mpt(v)
		}
	}
	fresh := a.shift != 0
	switch dom {
	case "auto", "use-script", "no-change":
	case "reset-size":
		fresh = true
	default:
		fresh = true
		parentDom = dom
	}
	a.actual = newBlTable(alt, dep, xh, parentDom)
	if fresh {
		a.table = newBlTable(alt, dep, xh, parentDom)
	}
	top := a.actual.baseline("before-edge")
	switch adjust {
	case "auto":
		a.ap = top - a.actual.baseline(a.id)
	case "baseline":
		a.ap = top
	case "before-edge", "text-before-edge", "central", "middle", "after-edge", "text-after-edge", "ideographic",
		"alphabetic", "hanging", "mathematical":
		a.ap = top - a.actual.baseline(adjust)
	default:
		a.ap = top
		if v, ok := e.parseLength(n, adjust, pt(lh)); ok {
			a.ap += mpt(v)
		}
	}
	return a
}

func (a *alignCtx) baselineOffset() int {
	if a.parent == nil {
		return 0
	}
	pd := a.parent.actual.dom
	t := newBlTable(a.table.alt, a.table.dep, a.table.xh, pd)
	return a.parent.table.baseline(a.id) - t.baseline(a.id) - a.table.baseline(pd) + a.shift
}

func (a *alignCtx) totalBaselineOffset() int {
	if a.parent == nil {
		return 0
	}
	return a.baselineOffset() + a.parent.totalBaselineOffset()
}

// alignOffset is the height of the alignment baseline above the line's baseline.
func (a *alignCtx) alignOffset() int {
	if a.parent == nil {
		return a.shift
	}
	return a.parent.totalBaselineOffset() + a.parent.table.baseline(a.id) + a.shift
}

func (a *alignCtx) actualOffset(id string) int {
	t := newBlTable(a.actual.alt, a.actual.dep, a.actual.xh, a.id)
	return a.alignOffset() - a.totalBaselineOffset() + t.baseline(id)
}

// top is the height of the area's before edge above the line's baseline.
func (a *alignCtx) top() int { return a.alignOffset() + a.ap }

func (a *alignCtx) initialTable() bool {
	return a.parent == nil || (a.table == a.parent.table && a.parent.initialTable())
}

// lineAlign creates the contexts of the inlines of one line.
type lineAlign struct {
	e     *Engine
	root  *alignCtx
	block *Node
	m     map[*Node]*alignCtx
}

func isInlineArea(n *Node) bool {
	switch n.Name {
	case "inline", "basic-link", "character", "page-number", "page-number-citation", "page-number-citation-last", "bidi-override":
		return true
	}
	return false
}

// of returns the context text of element n is set in.
func (l *lineAlign) of(n *Node) *alignCtx {
	for n != nil && n != l.block && !isInlineArea(n) && (n.Name == "wrapper" || n.Name == "#text" || n.Name == "retrieve-marker" ||
		n.Name == "footnote" || n.Name == "leader") {
		n = n.Parent
	}
	if n == nil || n == l.block || !isInlineArea(n) {
		return l.root
	}
	if a := l.m[n]; a != nil {
		return a
	}
	st := l.e.styleFor(n)
	if st.ft == nil {
		return l.root
	}
	as, ds := st.ascDescMpt()
	a := l.e.newAlign(n, as, -ds, mpt(st.lh), st.xHeightMpt(), l.of(n.Parent))
	l.m[n] = a
	return a
}

// place computes height and baseline of a line (LineLayoutManager.
// makeLineBreakPosition) and the position of its items.
//
// grown are the ascent and descent of the line placed last when the layout of a
// paragraph starts again after it: its lines share one context (FOP resizes it
// for every line), so that text set directly in the block takes up as much.
func (lc *lctx) place(lb *lineBox, strut *textStyle, grown [2]int) {
	if strut == nil || strut.ft == nil {
		return
	}
	l := &lineAlign{e: lc.e, root: rootAlign(strut), block: strut.node, m: map[*Node]*alignCtx{}}
	if h := grown[0] + grown[1]; h > 0 {
		l.root.h, l.root.ap = h, grown[0]
		l.root.table.beforeEdge, l.root.table.afterEdge = grown[0], -grown[1]
	}
	lead, follow := strut.ascDescMpt()
	lh := mpt(strut.lh)
	before := (lh - lead - follow) / 2
	after := lh - lead - follow - before
	acs := make([]*alignCtx, len(lb.items))
	ignored := 0
	grow := strut.node == nil || strut.node.Get("line-stacking-strategy") != "font-height"
	for i := range lb.items {
		it := &lb.items[i]
		switch it.kind {
		case itText:
			if it.style == nil || it.style.ft == nil {
				continue
			}
			acs[i] = l.of(it.style.node)
		case itImage:
			h := mpt(it.img.h)
			acs[i] = lc.e.newAlign(it.style.node, h, 0, h, h, l.of(it.style.node.Parent))
			if it.img.blk != nil {
				// the baseline of an inline-container is that of its first line
				acs[i].ap = mpt(it.img.base)
			}
		case itLeader:
			if grow && it.lead != nil && it.lead.pattern == "rule" {
				lead = max(lead, mpt(it.lead.thickness))
			}
			continue
		default:
			continue
		}
		a := acs[i]
		if !grow {
			continue
		}
		if a.initialTable() && (a.id == "before-edge" || a.id == "after-edge") {
			ignored = max(ignored, a.h)
			continue
		}
		off := a.alignOffset()
		lead = max(lead, off+a.ap)
		follow = max(follow, a.h-a.ap-off)
	}
	follow = max(follow, ignored-lead)
	lb.h, lb.base = pt(before+lead+follow+after), pt(before+lead)
	lb.grown = [2]int{lead, follow}
	// now the edges of the line are known
	l.root.h, l.root.ap = lead+follow, lead
	l.root.table.beforeEdge, l.root.table.afterEdge = lead, -follow
	for i, a := range acs {
		if a == nil || a == l.root {
			continue
		}
		it := &lb.items[i]
		if it.kind == itImage {
			it.rise = pt(a.top() - a.h)
		} else {
			as, _ := it.style.ascDescMpt()
			it.rise = pt(a.top() - as)
		}
	}
	for i := range lb.decors {
		if d := &lb.decors[i]; d.d.style.node != nil {
			if a := l.of(d.d.style.node); a != l.root {
				as, _ := d.d.style.ascDescMpt()
				d.rise = pt(a.top() - as)
			}
		}
	}
}
