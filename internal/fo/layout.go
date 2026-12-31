package fo

import (
	"math"
	"strconv"
	"strings"

	"github.com/ProDGG/fop-go/xmldom"
)

// lctx is the layout context for the content of one reference area.
type lctx struct {
	e       *Engine
	refW    float64 // width of the reference area
	refH    float64 // height of the containing region (0 if unknown)
	pctH    float64 // height of the parent area for percentages (0: it depends on the content)
	S, E    float64 // content-box start/end indents (absolute within the reference area)
	inPart  bool    // directly inside a table-cell, list-item-label or -body
	ox      float64 // where the parent's content box starts; 0 in a new reference area even when S is inherited
	pageNum int
	pageFmt string
	// list context for label-end() / body-start()
	listS, listDist, listSep float64
	markers                  []marker // markers available to retrieve-marker
	carry                    map[string]*Node
	fnW                      float64                 // width of the region for footnote bodies (0 outside the flow)
	fnm                      map[*Node]*footnoteBody // footnotes already met
}

func (lc *lctx) contentW() float64 { return max(lc.refW-lc.S-lc.E, 0) }

// pctBase is the width percentages of block-level children refer to.
func (lc *lctx) pctBase() float64 {
	if lc.inPart {
		return lc.refW // FOP: list-item-label and -body do not take off their indents
	}
	return lc.contentW()
}

func (lc *lctx) lengthCtx(n *Node, pct float64) *LengthCtx {
	ctx := lc.e.lengthCtx(n, pct)
	ctx.Funcs = map[string]func([]float64) float64{
		"label-end":  func([]float64) float64 { return lc.refW - (lc.listS + lc.listDist - lc.listSep) },
		"body-start": func([]float64) float64 { return lc.listS + lc.listDist },
	}
	return ctx
}

// length resolves property name on n (own or inherited value for inherited props).
func (lc *lctx) length(n *Node, name string, pct float64) (float64, bool) {
	v, ok := n.Own(name)
	if !ok || v == "" || v == "auto" {
		return 0, false
	}
	r, err := EvalLength(v, lc.lengthCtx(n, pct))
	if err != nil {
		lc.e.warn("cannot parse %s=%q: %v", name, v, err)
		return 0, false
	}
	return r, true
}

func (lc *lctx) lengthOr(n *Node, name string, pct, def float64) float64 {
	if v, ok := lc.length(n, name, pct); ok {
		return v
	}
	return def
}

// inheritedLength resolves an inherited property where it is specified.
func (lc *lctx) inheritedLength(n *Node, name string, pct, def float64) float64 {
	for ; n != nil; n = n.Parent {
		if v, ok := lc.length(n, name, pct); ok {
			return v
		}
	}
	return def
}

// blockSize resolves a height; a percentage of an area whose height depends on
// its content counts as auto.
func (lc *lctx) blockSize(n *Node) (float64, bool) {
	for _, name := range []string{"height", "block-progression-dimension", "block-progression-dimension.optimum"} {
		if v, ok := n.Own(name); !ok || (strings.Contains(v, "%") && lc.pctH <= 0) {
			continue
		}
		if h, ok := lc.length(n, name, lc.pctH); ok {
			return h, true
		}
	}
	return 0, false
}

// ---------- box properties ----------

func parseBrk(v string) int {
	switch strings.TrimSpace(v) {
	case "page":
		return clsPage
	case "column":
		return clsColumn
	case "odd-page":
		return clsOdd
	case "even-page":
		return clsEven
	}
	return clsAuto
}

func firstToken(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func (lc *lctx) borderOf(n *Node, side string, cw float64) border {
	style := n.Props["border-"+side+"-style"]
	if style == "" || style == "none" || style == "hidden" {
		return border{style: "none"}
	}
	w := 1.0
	if v, ok := n.Props["border-"+side+"-width"]; ok {
		if r, ok := lc.e.parseLength(n, v, cw); ok {
			w = r
		}
	} else {
		w = 1
	}
	c, ok := ParseColor(n.Props["border-"+side+"-color"])
	if !ok || c.A == 0 {
		c, _ = ParseColor(n.Get("color"))
		if c.A == 0 {
			c = Color{0, 0, 0, 1}
		}
	}
	return border{w: w, style: style, c: c}
}

// boxProps fills padding, borders, background, spacing, keeps and breaks.
func (lc *lctx) boxProps(n *Node, b *block, cw float64) {
	sides := []string{"top", "right", "bottom", "left"}
	for i, s := range sides {
		b.p[i] = lc.lengthOr(n, "padding-"+s, cw, 0)
		b.b[i] = lc.borderOf(n, s, cw)
		b.bRet[i] = n.Props["border-"+s+"-width.conditionality"] == "retain"
		b.pRet[i] = n.Props["padding-"+s+".conditionality"] == "retain"
	}
	if c, ok := ParseColor(n.Props["background-color"]); ok {
		b.bg = c
	}
	if v := n.Props["background-image"]; v != "" && v != "none" {
		if im, err := lc.e.loadImage(v); err == nil {
			b.bgImg = im
			b.bgRepeat = n.Props["background-repeat"]
		} else {
			lc.e.warn("background image %q: %v", unwrapURL(v), err)
		}
	}
	b.spB = lc.spaces(n, "space-before")
	b.spA = lc.spaces(n, "space-after")
	b.node = n
	b.kt = keepOf(n, "keep-together")
	b.kn = keepOf(n, "keep-with-next")
	b.kp = keepOf(n, "keep-with-previous")
	b.span = n.Props["span"] == "all"
	b.bBefore = parseBrk(n.Props["break-before"])
	b.bAfter = parseBrk(n.Props["break-after"])
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get("orphans"))); err == nil {
		b.orphans = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get("widows"))); err == nil {
		b.widows = v
	}
	if id := n.Props["id"]; id != "" {
		b.ids = append(b.ids, id)
	}
	switch v := n.Get("display-align"); v {
	case "center", "after":
		b.displayAlign = v
	}
}

// refAreaFO reports whether the FO generates a reference area (FOP:
// FObj.generatesReferenceAreas), which stops start-indent inheritance when the
// indent is derived from margins.
func refAreaFO(n *Node) bool {
	switch n.Name {
	case "block-container", "inline-container", "table-cell", "flow", "static-content":
		return true
	}
	return false
}

// indents derives start-indent/end-indent the way Apache FOP does
// (IndentPropertyMaker.computeConforming, XSL 1.1 section 5.3.2):
//
//   - an explicit margin-left/right is converted into the indent:
//     inherited indent (unless the FO generates a reference area) + margin + padding + border;
//   - otherwise an explicit start-indent/end-indent is used as is;
//   - otherwise (including padding/border without margin) the inherited value is
//     used, so padding and borders protrude outside the content rectangle.
//
// It also sets the border-box position of b relative to the parent content box.
func (lc *lctx) indents(n *Node, b *block) (S, E float64) {
	cw := lc.pctBase()
	base, baseE := lc.S, lc.E
	if refAreaFO(n) {
		base, baseE = 0, 0
	}
	derive := func(abs string, forced bool, margin float64, pad, bw float64, inherited, parentBase float64, indent string) float64 {
		_, hasMargin := n.Props[abs]
		if forced || (hasMargin && !n.Has(indent)) {
			return parentBase + margin + pad + bw
		}
		if v, ok := lc.length(n, indent, cw); ok {
			return v
		}
		return inherited
	}
	ml := lc.lengthOr(n, "margin-left", cw, 0)
	mr := lc.lengthOr(n, "margin-right", cw, 0)
	S = derive("margin-left", n.Props["\x00ml"] != "", ml, b.p[3], b.b[3].w, lc.S, base, "start-indent")
	E = derive("margin-right", n.Props["\x00mr"] != "", mr, b.p[1], b.b[1].w, lc.E, baseE, "end-indent")
	b.left = S - b.p[3] - b.b[3].w - lc.ox
	b.width = lc.refW - S - E + b.p[3] + b.b[3].w + b.p[1] + b.b[1].w
	if lc.refW-S-E < 0 {
		lc.e.warn("<fo:%s>: no horizontal room left (indents exceed the available width)", n.Name)
		b.width = b.p[3] + b.b[3].w + b.p[1] + b.b[1].w
	}
	return
}

// ---------- block-level dispatch ----------

func isBlockLevel(name string) bool {
	switch name {
	case "block", "block-container", "table", "table-and-caption", "list-block", "table-caption":
		return true
	}
	return false
}

func containsBlock(n *Node) bool {
	for _, c := range n.Children {
		if isBlockLevel(c.Name) {
			return true
		}
		switch c.Name {
		case "wrapper", "inline", "basic-link", "inline-container", "bidi-override":
			if containsBlock(c) {
				return true
			}
		}
	}
	return false
}

// layoutBlockLevel lays out one block-level FO node.
func (lc *lctx) layoutBlockLevel(n *Node) vitem {
	lc.e.opts.Stop.Check()
	switch n.Name {
	case "block":
		return lc.layoutBlock(n)
	case "block-container":
		return lc.layoutBlockContainer(n)
	case "list-block":
		return lc.layoutList(n)
	case "table":
		return lc.layoutTable(n)
	case "table-and-caption":
		// Apache FOP has no layout manager for it and drops the whole object
		lc.e.warn("fo:table-and-caption is not implemented by Apache FOP; skipped")
		return nil
	case "table-caption":
		return lc.layoutBlock(n)
	}
	return nil
}

// ---------- block building ----------

type blockBuilder struct {
	lc      *lctx
	n       *Node
	items   []vitem
	ib      *inlineBuilder
	strut   *textStyle
	paraSeq int
	markers []*markerDef
}

func (lc *lctx) newBlockBuilder(n *Node) *blockBuilder {
	return &blockBuilder{lc: lc, n: n, ib: newInlineBuilder(lc), strut: lc.e.styleFor(n)}
}

func alignValue(v string) string {
	switch strings.TrimSpace(v) {
	case "left", "start", "inside", "":
		return "start"
	case "right", "end", "outside":
		return "end"
	case "center":
		return "center"
	case "justify":
		return "justify"
	}
	return "start"
}

func (bb *blockBuilder) flush() {
	ib := bb.ib
	atoms := ib.atoms
	ib.pending = false
	if !hasContent(atoms) && len(atoms) > 0 {
		// only anchors / spaces: keep anchors alive on a zero-height line
		ln := &lineBox{w: bb.lc.contentW()}
		for _, a := range atoms {
			if a.fn != nil {
				ln.fns = append(ln.fns, a.fn)
			} else if a.kind == aAnchor {
				ln.ids = append(ln.ids, a.id)
			}
		}
		ib.reset()
		if len(ln.ids)+len(ln.fns) > 0 {
			bb.paraSeq++
			ln.paraID, ln.nlines = bb.paraSeq, 1
			bb.items = append(bb.items, ln)
		}
		return
	}
	if len(atoms) == 0 {
		ib.reset()
		return
	}
	// white space at the end of the block goes, inside inlines too
	for i := len(atoms) - 1; i >= 0; i-- {
		k := atoms[i].kind
		if k == aGlue && !atoms[i].fixed {
			atoms = append(atoms[:i], atoms[i+1:]...)
		} else if k != aClose && k != aAnchor {
			break
		}
	}
	lc := bb.lc
	n := bb.n
	st := bb.strut
	align := alignValue(n.Get("text-align"))
	// text-align-last is derived from text-align unless specified (foproperties.xml <derive>)
	alignLast := ""
	for c := n; c != nil; c = c.Parent {
		if v, ok := c.Props["text-align-last"]; ok && v != "inherit" {
			alignLast = v
			break
		}
	}
	switch alignLast {
	case "", "relative":
		if align == "justify" {
			alignLast = "start"
		} else {
			alignLast = align
		}
	default:
		alignLast = alignValue(alignLast)
	}
	indent := lc.inheritedLength(n, "text-indent", lc.contentW(), 0)
	po := paraOpts{width: lc.contentW(), indent: indent, align: align, alignLast: alignLast, strut: st, nowrap: st.nowrap}
	// a preserved line feed ends a paragraph (FOP: separate Paragraph sequences)
	var segs [][]atom
	cur := []atom(nil)
	for _, a := range atoms {
		if a.kind == aBreak {
			segs = append(segs, cur)
			cur = nil
			continue
		}
		cur = append(cur, a)
	}
	if len(cur) > 0 || len(segs) == 0 {
		segs = append(segs, cur)
	}
	for si, seg := range segs {
		first := len(bb.items) == 0 && bb.paraSeq == 0
		var lines []*lineBox
		if !hasContent(seg) && len(segs) > 1 && si < len(segs) {
			if len(seg) == 0 || !hasContent(seg) {
				// an empty line produced by consecutive preserved line feeds
				lines = []*lineBox{lc.emptyLine(po)}
			}
		} else {
			lines = lc.paragraphLines(append([]atom(nil), seg...), po, first, nil)
		}
		bb.paraSeq++
		for _, l := range lines {
			l.paraID = bb.paraSeq
			bb.items = append(bb.items, l)
		}
	}
	ib.reset()
}

// emptyLine is a blank line (height of the block's strut).
func (lc *lctx) emptyLine(po paraOpts) *lineBox {
	lb := &lineBox{w: po.width}
	lc.place(lb, po.strut, po.grown)
	return lb
}

func (bb *blockBuilder) process(children []*Node) {
	for _, c := range children {
		bb.node(c)
	}
}

func (bb *blockBuilder) anchor(c *Node) {
	if id := c.Props["id"]; id != "" {
		bb.ib.atoms = append(bb.ib.atoms, atom{kind: aAnchor, id: id})
	}
}

func emptyInline(n *Node) bool {
	for _, c := range n.Children {
		if c.Name != "inline" || !emptyInline(c) {
			return false
		}
	}
	return true
}

func (bb *blockBuilder) node(c *Node) {
	bb.lc.e.opts.Stop.Tick()
	lc := bb.lc
	ib := bb.ib
	e := lc.e
	switch c.Name {
	case "#text":
		ib.addFOText(c, c.Text)
	case "block", "block-container", "table", "table-and-caption", "list-block":
		bb.flush()
		if it := lc.layoutBlockLevel(c); it != nil {
			bb.items = append(bb.items, it)
		}
	case "inline-container":
		bb.anchor(c)
		ib.addBox(lc.inlineContainerAtom(c))
	case "wrapper", "inline", "basic-link", "bidi-override", "fox:destination":
		bb.anchor(c)
		if containsBlock(c) {
			bb.flush()
			bb.process(c.Children)
			bb.flush()
			return
		}
		if c.Name == "inline" {
			if emptyInline(c) { // no area: its border and padding take no room either
				ib.flushSpace(e.styleFor(c))
				return
			}
			if d := lc.inlineDecorOf(c); d != nil {
				st := e.styleFor(c)
				ib.flushSpace(st)
				ib.atoms = append(ib.atoms, atom{kind: aOpen, w: d.p[3] + d.b[3].w, gap: d.space[0], decor: d, style: st})
				bb.process(c.Children)
				ib.flushSpace(st)
				ib.atoms = append(ib.atoms, atom{kind: aClose, w: d.p[1] + d.b[1].w, gap: d.space[1], decor: d, style: st})
				return
			}
		}
		bb.process(c.Children)
	case "character":
		bb.anchor(c)
		if ch := c.Props["character"]; ch != "" {
			ib.addText(c, ch)
		}
	case "page-number":
		bb.anchor(c)
		ib.addNumber(c, fmtPage(lc.pageNum, lc.pageFmt), true)
	case "page-number-citation", "page-number-citation-last":
		bb.anchor(c)
		e.cited = true
		id := c.Props["ref-id"]
		if c.Name == "page-number-citation-last" {
			id += "\x00last"
		}
		text := "00"
		e.cites[id] = true
		if info, ok := e.prevIDs[id]; ok {
			text = info.pageNum
		}
		ib.addNumber(c, text, false)
	case "external-graphic":
		bb.anchor(c)
		if a, ok := lc.graphicAtom(c); ok {
			ib.addBox(a)
		}
	case "instream-foreign-object":
		bb.anchor(c)
		if a, ok := lc.foreignAtom(c); ok {
			ib.addBox(a)
		}
	case "leader":
		bb.anchor(c)
		ib.addBox(lc.leaderAtom(c))
	case "marker":
		bb.markers = append(bb.markers, &markerDef{class: c.Props["marker-class-name"], node: c})
	case "retrieve-marker":
		bb.anchor(c)
		if m := lc.findMarker(c); m != nil {
			clone := &Node{Name: "wrapper", Props: map[string]string{}, Parent: c}
			for _, ch := range m.Children {
				clone.Children = append(clone.Children, ch.cloneUnder(clone))
			}
			if containsBlock(clone) {
				bb.flush()
			}
			bb.process(clone.Children)
		}
	case "footnote":
		for _, ch := range c.Children {
			if ch.Name == "inline" {
				bb.node(ch)
			}
		}
		for _, ch := range c.Children {
			if ch.Name == "footnote-body" {
				if ref := lc.makeFootnote(ch); ref != nil {
					ib.atoms = append(ib.atoms, atom{kind: aAnchor, fn: ref})
				}
			}
		}
	case "initial-property-set", "float":
		if c.Name == "float" {
			e.warn("fo:float is not supported (content rendered inline)")
			bb.process(c.Children)
		}
	default:
		if !strings.HasPrefix(c.Name, "fox:") {
			e.warn("unsupported flow object fo:%s ignored", c.Name)
		}
	}
}

func (lc *lctx) inlineDecorOf(c *Node) *inlineDecor {
	d := &inlineDecor{style: lc.e.styleFor(c)}
	any := false
	if col, ok := ParseColor(c.Props["background-color"]); ok && col.A > 0 {
		d.bg, any = col, true
	}
	for i, s := range []string{"top", "right", "bottom", "left"} {
		d.p[i] = lc.lengthOr(c, "padding-"+s, 0, 0)
		d.b[i] = lc.borderOf(c, s, 0)
		if d.p[i] > 0 || d.b[i].w > 0 {
			any = true
		}
	}
	for i, name := range []string{"space-start", "space-end"} {
		d.space[i] = lc.lengthOr(c, name, 0, 0)
		any = any || d.space[i] != 0
	}
	if !any {
		return nil
	}
	return d
}

func (lc *lctx) findMarker(c *Node) *Node {
	class := c.Props["retrieve-class-name"]
	pos := c.Props["retrieve-position"]
	var found *Node
	for _, m := range lc.markers {
		if m.class != class {
			continue
		}
		if found == nil || strings.HasPrefix(pos, "last") {
			found = m.node
		}
		if found != nil && !strings.HasPrefix(pos, "last") {
			break
		}
	}
	// AbstractPageSequenceLayoutManager.resolveRetrieveMarker: unless the retrieve
	// boundary is "page", earlier pages are searched (last-ending-within-page)
	if found == nil && lc.carry != nil && c.Get("retrieve-boundary") != "page" {
		found = lc.carry[class]
	}
	return found
}

// ---------- fo:block ----------

func (lc *lctx) layoutBlock(n *Node) vitem {
	b := newBlock()
	cw := lc.pctBase()
	lc.boxProps(n, b, cw)
	S, E := lc.indents(n, b)
	lc2 := *lc
	lc2.S, lc2.E, lc2.ox, lc2.pctH = S, E, S, 0
	lc2.inPart = n.Name == "list-item-label" || n.Name == "list-item-body"
	bb := lc2.newBlockBuilder(n)
	bb.process(n.Children)
	bb.flush()
	b.setKids(bb.items)
	b.markers = bb.markers
	return b
}

// ---------- fo:list-block ----------

func (lc *lctx) layoutList(n *Node) vitem {
	b := newBlock()
	cw := lc.pctBase()
	lc.boxProps(n, b, cw)
	S, E := lc.indents(n, b)
	lc2 := *lc
	lc2.S, lc2.E, lc2.ox, lc2.pctH = S, E, S, 0
	lc2.inPart = n.Name == "list-item-label" || n.Name == "list-item-body"
	lc2.listS = S
	lc2.listDist = lc.inheritedLength(n, "provisional-distance-between-starts", cw, 24)
	lc2.listSep = lc.inheritedLength(n, "provisional-label-separation", cw, 6)
	var items []vitem
	for _, c := range n.Children {
		switch c.Name {
		case "list-item":
			items = append(items, lc2.layoutListItem(c))
		case "block", "block-container", "table", "list-block":
			if it := lc2.layoutBlockLevel(c); it != nil {
				items = append(items, it)
			}
		}
	}
	b.setKids(items)
	return b
}

func (lc *lctx) layoutListItem(n *Node) vitem {
	b := newBlock()
	b.kind = lkItem
	cw := lc.pctBase()
	lc.boxProps(n, b, cw)
	S, E := lc.indents(n, b)
	lc2 := *lc
	lc2.S, lc2.E, lc2.ox, lc2.pctH = S, E, S, 0
	lc2.listS = S
	lc2.inPart = n.Name == "list-item-label" || n.Name == "list-item-body"
	for i, name := range []string{"list-item-label", "list-item-body"} {
		c := n.Find(name)
		if c == nil {
			continue
		}
		p := lc2.layoutBlock(c).(*block)
		p.kind, p.par = lkPart, b
		if i == 0 {
			b.label = p
		} else {
			b.body = p
		}
	}
	return b
}

// ---------- fo:block-container ----------

func (lc *lctx) layoutBlockContainer(n *Node) vitem {
	b := newBlock()
	b.kind = lkContainer
	cw := lc.pctBase()
	lc.boxProps(n, b, cw)
	abs := n.Props["absolute-position"]
	if abs == "absolute" || abs == "fixed" {
		return &solid{it: lc.layoutAbsolute(n, abs == "fixed")}
	}
	if rot := lc.orientation(n); rot != 0 {
		return lc.layoutRotated(n, rot, nil)
	}
	S, E := lc.indents(n, b)
	Sc, Ec := S, E // indent property values inherited by the container's children
	// explicit width narrows the container
	// width and height of a block-container are content dimensions in FOP
	deco := b.p[3] + b.b[3].w + b.p[1] + b.b[1].w
	if w, ok := lc.length(n, "width", cw); ok {
		b.width = w + deco
	} else if w, ok := lc.length(n, "inline-progression-dimension", cw); ok {
		b.width = w + deco
	}
	inner := b.width - deco
	if inner < 1 {
		inner = 1
	}
	// a block-container establishes a new reference area
	h, ok := lc.blockSize(n)
	lc2 := &lctx{e: lc.e, refW: inner, refH: lc.refH, pctH: h, S: Sc, E: Ec, pageNum: lc.pageNum, pageFmt: lc.pageFmt, markers: lc.markers, carry: lc.carry, fnW: lc.fnW, fnm: lc.fnm}
	bb := lc2.newBlockBuilder(n)
	bb.process(n.Children)
	bb.flush()
	b.setKids(bb.items)
	b.markers = bb.markers
	if ok {
		b.fixedH = true
		b.bpd = mpt(h)
	}
	b.clipH = needClip(n)
	return b
}

// needClip: overflow values that clip the content of a block-container.
func needClip(n *Node) bool {
	switch n.Get("overflow") {
	case "hidden", "scroll", "error-if-overflow":
		return true
	}
	return false
}

func (lc *lctx) orientation(n *Node) int {
	v, ok := n.Props["reference-orientation"]
	if !ok {
		return 0
	}
	f, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0
	}
	f = ((f % 360) + 360) % 360
	return f
}

// absItem is a zero-height placeholder that draws an absolutely positioned container.
type absItem struct {
	blk    vitem
	w      float64
	x, y   float64
	fixed  bool
	right  bool
	bottom bool
	rx, ry float64
}

func (a *absItem) height() float64 { return 0 }

func (a *absItem) render(r *renderCtx, _, _ float64) {
	reg := r.region
	if a.fixed {
		reg = rect{0, 0, r.pageW, r.pageH}
	}
	x := reg.x + a.x
	y := reg.y + a.y
	if a.right {
		x = reg.x + reg.w - a.rx - a.w
	}
	if a.bottom {
		y = reg.y + reg.h - a.ry - a.blk.height()
	}
	a.blk.render(r, x, y)
}

func mptDeco(b *block) float64 { return b.deco(0) + b.deco(2) }

func (lc *lctx) layoutAbsolute(n *Node, fixed bool) vitem {
	b := newBlock()
	regW, regH := lc.refW, lc.refH
	lc.boxProps(n, b, regW)
	var left, top, right, bottom *float64
	get := func(name string, base float64) *float64 {
		if v, ok := lc.length(n, name, base); ok {
			return &v
		}
		return nil
	}
	left, top = get("left", regW), get("top", regH)
	right, bottom = get("right", regW), get("bottom", regH)
	width := get("width", regW)
	if width == nil {
		width = get("inline-progression-dimension", regW)
	}
	var w float64
	deco := b.p[3] + b.b[3].w + b.p[1] + b.b[1].w
	switch {
	case width != nil:
		w = *width + deco // an explicit width is the content width
	case left != nil && right != nil:
		w = regW - *left - *right
	case left != nil:
		w = regW - *left
	case right != nil:
		w = regW - *right
	default:
		w = regW
	}
	if w < 1 {
		w = 1
	}
	if rot := lc.orientation(n); rot != 0 {
		a := &absItem{fixed: fixed}
		it := lc.layoutRotated(n, rot, &w)
		a.blk, a.w = it, it.(*rotItem).w
		if left != nil {
			a.x = *left
		} else if right != nil {
			a.right, a.rx = true, *right
		}
		if top != nil {
			a.y = *top
		} else if bottom != nil {
			a.bottom, a.ry = true, *bottom
		}
		return a
	}
	b.width = w
	b.left = 0
	b.noInset = true
	inner := w - deco
	lc2 := &lctx{e: lc.e, refW: math.Max(inner, 1), refH: regH, pageNum: lc.pageNum, pageFmt: lc.pageFmt, markers: lc.markers, carry: lc.carry, fnW: lc.fnW, fnm: lc.fnm}
	bb := lc2.newBlockBuilder(n)
	bb.process(n.Children)
	bb.flush()
	b.setKids(bb.items)
	h := get("height", regH)
	if h == nil {
		h = get("block-progression-dimension", regH)
	}
	if h == nil && bottom != nil && regH > 0 {
		v := regH - *bottom - mptDeco(b)
		if top != nil {
			v -= *top
		}
		v = math.Max(v, 0)
		h = &v
	}
	b.clipH = h != nil && needClip(n)
	a := &absItem{blk: b.contentFrag(h), w: b.width, fixed: fixed}
	if left != nil {
		a.x = *left
	} else if right != nil {
		a.right, a.rx = true, *right
	}
	if top != nil {
		a.y = *top
	} else if bottom != nil {
		a.bottom, a.ry = true, *bottom
	}
	return a
}

// ---------- images and leaders ----------

func (lc *lctx) graphicAtom(c *Node) (atom, bool) {
	e := lc.e
	src := c.Props["src"]
	if src == "" {
		return atom{}, false
	}
	im, err := e.loadImage(src)
	if err != nil {
		e.warn("image %q: %v", unwrapURL(src), err)
		return atom{}, false
	}
	return lc.graphicAtomFor(c, im)
}

// foreignAtom builds the inline box of an fo:instream-foreign-object holding SVG.
func (lc *lctx) foreignAtom(c *Node) (atom, bool) {
	if c.Src == nil {
		return atom{}, false
	}
	for _, ch := range c.Src.Children {
		if ch.Type != xmldom.ElementNode {
			continue
		}
		if ch.Name == "svg" && ch.URI == svgNS {
			im, err := lc.e.parseSVG(ch)
			if err != nil {
				lc.e.warn("instream-foreign-object: %v", err)
				return atom{}, false
			}
			return lc.graphicAtomFor(c, im)
		}
		lc.e.warn("instream-foreign-object: unsupported content <%s> ignored", ch.Name)
		return atom{}, false
	}
	return atom{}, false
}

// graphicAtomFor sizes a graphic and its viewport (FOP: ImageLayout).
func (lc *lctx) graphicAtomFor(c *Node, im *imageData) (atom, bool) {
	cw := lc.contentW()
	iw, ih := mpt(im.wPt), mpt(im.hPt)
	// a dimension of the viewport or of the content, -1 for auto
	get := func(pct float64, names ...string) int {
		for _, name := range names {
			if v, ok := lc.length(c, name, pct); ok {
				return mpt(v)
			}
		}
		return -1
	}
	ipd := get(cw, "width", "inline-progression-dimension", "inline-progression-dimension.optimum", "inline-progression-dimension.minimum")
	bpd := get(lc.pctH, "height", "block-progression-dimension", "block-progression-dimension.optimum", "block-progression-dimension.minimum")
	maxW, minW := get(cw, "inline-progression-dimension.maximum", "max-width"), get(cw, "inline-progression-dimension.minimum", "min-width")
	maxH, minH := get(lc.pctH, "block-progression-dimension.maximum", "max-height"), get(lc.pctH, "block-progression-dimension.minimum", "min-height")
	// width="..." stands for minimum, optimum and maximum
	if v := get(cw, "width", "inline-progression-dimension"); v != -1 {
		minW, maxW = v, v
	}
	if v := get(lc.pctH, "height", "block-progression-dimension"); v != -1 {
		minH, maxH = v, v
	}
	fits := false
	content := func(name string, view, own int) int {
		spec := strings.TrimSpace(c.Props[name])
		switch spec {
		case "", "auto":
			return -1
		case "scale-to-fit", "scale-down-to-fit", "scale-up-to-fit":
			fits = true
			if view == -1 || (spec == "scale-down-to-fit" && own <= view) || (spec == "scale-up-to-fit" && own >= view) {
				return -1
			}
			return view
		}
		if v, ok := lc.parseCW(c, spec, pt(own), cw); ok {
			return mpt(v)
		}
		return -1
	}
	w, h := content("content-width", ipd, iw), content("content-height", bpd, ih)
	limit := func(v, lo, hi int, spec string) int {
		if hi != -1 && spec != "scale-up-to-fit" {
			v = min(v, hi)
		}
		if lo != -1 && spec != "scale-down-to-fit" {
			v = max(v, lo)
		}
		return v
	}
	wSpec, hSpec := strings.TrimSpace(c.Props["content-width"]), strings.TrimSpace(c.Props["content-height"])
	uniform := c.Props["scaling"] != "non-uniform"
	dw, dh := iw, ih // the size taken when nothing else is asked for
	if fits && iw > 0 && ih > 0 {
		ew, eh := limit(iw, minW, maxW, wSpec), limit(ih, minH, maxH, hSpec)
		dw, dh = ew, eh
		if r1, r2 := float64(ew)/float64(iw), float64(eh)/float64(ih); uniform && r1 < r2 {
			dh = int(r1 * float64(ih))
		} else if uniform && r1 > r2 {
			dw = int(r2 * float64(iw))
		}
	}
	switch {
	case w == -1 && h == -1:
		w, h = dw, dh
	case dw == 0 || dh == 0:
		w, h = max(w, 0), max(h, 0)
	case w == -1:
		w = int(float64(dw) * float64(h) / float64(dh))
	case h == -1:
		h = int(float64(dh) * float64(w) / float64(dw))
	case uniform:
		if r1, r2 := float64(w)/float64(dw), float64(h)/float64(dh); r1 < r2 {
			h = int(r1 * float64(dh))
		} else if r1 > r2 {
			w = int(r2 * float64(dw))
		}
	}
	if ipd == -1 {
		ipd = limit(w, minW, maxW, wSpec)
	}
	if bpd == -1 {
		bpd = limit(h, minH, maxH, hSpec)
	}
	box := &imageBox{img: im, cw: pt(w), ch: pt(h), w: pt(ipd), h: pt(bpd)}
	switch c.Get("overflow") {
	case "hidden", "error-if-overflow":
		box.clip = true
	}
	switch alignValue(c.Get("text-align")) {
	case "center":
		box.dx = pt((ipd - w) / 2)
	case "end":
		box.dx = pt(ipd - w)
	}
	switch c.Get("display-align") {
	case "center":
		box.dy = pt((bpd - h) / 2)
	case "after":
		box.dy = pt(bpd - h)
	}
	deco := newBlock()
	lc.boxProps(c, deco, cw)
	deco.ids = nil
	if deco.deco(0)+deco.deco(1)+deco.deco(2)+deco.deco(3) > 0 || deco.bg.A > 0 || deco.bgImg != nil {
		box.deco = deco
		box.w += deco.deco(1) + deco.deco(3)
		box.h += deco.deco(0) + deco.deco(2)
	}
	return atom{kind: aBox, w: box.w, img: box, style: lc.e.styleFor(c)}, true
}

func (lc *lctx) parseCW(c *Node, spec string, intrinsic, cw float64) (float64, bool) {
	if strings.HasSuffix(spec, "%") {
		f, err := strconv.ParseFloat(strings.TrimSuffix(spec, "%"), 64)
		if err != nil {
			return 0, false
		}
		return intrinsic * f / 100, true
	}
	return lc.e.parseLength(c, spec, cw)
}

func (lc *lctx) leaderAtom(c *Node) atom {
	e := lc.e
	st := e.styleFor(c)
	cw := lc.contentW()
	ld := &leaderSpec{pattern: c.Props["leader-pattern"], thickness: 1, rstyle: "solid", style: st}
	if ld.pattern == "" {
		ld.pattern = "space"
	}
	ld.color = st.color
	if v, ok := lc.length(c, "rule-thickness", cw); ok {
		ld.thickness = v
	}
	if v := c.Props["rule-style"]; v != "" {
		ld.rstyle = v
	}
	get := func(name string, def float64) float64 {
		if v, ok := lc.length(c, name, cw); ok {
			return v
		}
		return def
	}
	// A bare leader-length="L" yields min = opt = max = L (LengthRangeProperty);
	// the component properties override it individually.
	opt, minW, maxW := 12.0, 0.0, cw
	if v, ok := lc.length(c, "leader-length", cw); ok {
		opt, minW, maxW = v, v, v
	}
	opt = get("leader-length.optimum", opt)
	minW = get("leader-length.minimum", minW)
	maxW = get("leader-length.maximum", maxW)
	// LeaderLayoutManager.getLeaderAllocIPD: MinOptMax(min, min(opt, max), max)
	ld.minW, ld.maxW = minW, maxW
	ld.optW = math.Min(opt, maxW)
	switch ld.pattern {
	case "dots":
		ld.patRuns = e.measure(st, ".")
		if len(ld.patRuns) > 0 {
			dot := runsWidth(ld.patRuns)
			ld.patW = math.Max(dot, get("leader-pattern-width", 0))
		}
	case "use-content":
		txt := c.TextContent()
		ld.patRuns = e.measure(st, txt)
		ld.patW = math.Max(runsWidth(ld.patRuns), get("leader-pattern-width", 0))
	}
	a := atom{kind: aLeader, leader: ld, style: st}
	a.w = ld.optW
	return a
}

// inlineContainerAtom lays out an fo:inline-container as an inline box; its baseline
// is the baseline of its first line.
func (lc *lctx) inlineContainerAtom(c *Node) atom {
	e := lc.e
	cw := lc.contentW()
	b := newBlock()
	lc.boxProps(c, b, cw)
	// FOP ignores border and padding on fo:inline-container
	b.b = [4]border{{style: "none"}, {style: "none"}, {style: "none"}, {style: "none"}}
	b.p = [4]float64{}
	b.bg = Color{}
	deco := 0.0
	w := cw
	if v, ok := lc.length(c, "width", cw); ok {
		w = v + deco
	} else if v, ok := lc.length(c, "inline-progression-dimension", cw); ok {
		w = v + deco
	}
	b.width = w
	b.kind = lkContainer
	b.spB, b.spA = nil, nil
	lc2 := &lctx{e: e, refW: math.Max(w-deco, 1), refH: lc.refH, pageNum: lc.pageNum, pageFmt: lc.pageFmt, markers: lc.markers, carry: lc.carry, fnW: lc.fnW, fnm: lc.fnm}
	bb := lc2.newBlockBuilder(c)
	bb.process(c.Children)
	bb.flush()
	b.setKids(bb.items)
	var bpd *float64
	if h, ok := lc.length(c, "height", cw); ok {
		bpd = &h
	}
	f := b.contentFrag(bpd)
	first, ok := firstBaseline(f)
	if !ok {
		first = f.h
	}
	box := &imageBox{blk: f, w: w, h: f.h, cw: w, ch: f.h, base: first}
	return atom{kind: aBox, w: w, img: box, style: e.styleFor(c)}
}

// firstBaseline is the distance from the top of a painted piece to the baseline
// of its first line.
func firstBaseline(v vitem) (float64, bool) {
	switch t := v.(type) {
	case *lineBox:
		return t.base, true
	case *frag:
		for _, k := range t.kids {
			if y, ok := firstBaseline(k.it); ok {
				return t.b[0].w + t.p[0] + k.dy + y, true
			}
		}
	}
	return 0, false
}
