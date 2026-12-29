package xhr

// Tables with -fs-table-paginate: paginate repeat their header and footer on
// every page and close their borders at page breaks. While such a table is
// laid out, the space of the repeated parts is kept free (extraTop and
// extraBottom of the layout context); afterwards the extent of the content on
// every page is recorded and used for painting.

const limitUndefined = -1

// contentLimit is the extent of the content on one page.
type contentLimit struct{ top, bottom int }

// contentLimits is Flying Saucer's ContentLimitContainer.
type contentLimits struct {
	parent      *contentLimits
	initialPage int
	limits      []contentLimit
}

func newContentLimits(lc *LayoutContext, startY int, parent *contentLimits) *contentLimits {
	return &contentLimits{parent: parent, initialPage: lc.rootLayer.pageAt(lc, startY).pageNo}
}

func (c *contentLimits) lastPage() int { return c.initialPage + len(c.limits) - 1 }

func (c *contentLimits) multiplePages() bool { return len(c.limits) > 1 }

// at returns the limits on a page, nil when the content does not reach it.
func (c *contentLimits) at(page int) *contentLimit {
	if i := page - c.initialPage; i >= 0 && i < len(c.limits) {
		return &c.limits[i]
	}
	return nil
}

func (c *contentLimits) need(page int) *contentLimit {
	for len(c.limits) < page-c.initialPage+1 {
		c.limits = append(c.limits, contentLimit{limitUndefined, limitUndefined})
	}
	return c.at(page)
}

func (c *contentLimits) updateTop(lc *LayoutContext, y int) {
	for page := lc.rootLayer.pageAt(lc, y).pageNo; c != nil; c = c.parent {
		if l := c.need(page); l != nil && (l.top == limitUndefined || y < l.top) {
			l.top = y
		}
	}
}

func (c *contentLimits) updateBottom(lc *LayoutContext, y int) {
	for page := lc.rootLayer.pageAt(lc, y).pageNo; c != nil; c = c.parent {
		if l := c.need(page); l != nil && (l.bottom == limitUndefined || y > l.bottom) {
			l.bottom = y
		}
	}
}

func (c *contentLimits) propagateExtraSpace(lc *LayoutContext, extraTop, extraBottom int) {
	for i, l := range c.limits {
		if i != 0 && l.top != limitUndefined {
			c.parent.updateTop(lc, l.top-extraTop)
		}
		if i != len(c.limits)-1 && l.bottom != limitUndefined {
			c.parent.updateBottom(lc, l.bottom+extraBottom)
		}
	}
}

// analyzePageBreaks records the content limits of a paginated table and
// everything in it.
func (b *Box) analyzePageBreaks(lc *LayoutContext, container *contentLimits) {
	switch {
	case b.Kind == KLine:
		container.updateTop(lc, b.absY)
		container.updateBottom(lc, b.absY+b.height)
		return // the inline content does not count
	case b.Kind != KTable && !(b.Kind == KRow && b.table().Style.IsPaginateTable()):
		container.updateTop(lc, b.absY)
		container.updateBottom(lc, b.absY+b.height)
		for _, c := range b.children {
			c.analyzePageBreaks(lc, container)
		}
		return
	}
	b.limits = newContentLimits(lc, b.absY, container)
	if container != nil {
		container.updateTop(lc, b.absY)
		container.updateBottom(lc, b.absY+b.height)
	}
	for _, c := range b.children {
		c.analyzePageBreaks(lc, b.limits)
	}
	if container != nil && b.limits.multiplePages() && (b.Kind == KRow || b.extraTop > 0 || b.extraBottom > 0) {
		b.limits.propagateExtraSpace(lc, b.extraTop, b.extraBottom)
	}
}

func (t *Box) needsPageBreakAnalysis() bool {
	for b := t.parent; b != nil; b = b.parent {
		if b.Style != nil && b.Style.IsTable() && b.Style.IsPaginateTable() {
			return false
		}
	}
	return true
}

// layoutTable is TableBox.layoutTable.
func (t *Box) layoutTable(lc *LayoutContext) {
	if !t.Style.IsPaginateTable() {
		t.layout(lc, 0)
		return
	}
	prevTop, prevBottom := lc.extraTop, lc.extraBottom
	p, bd, vs := t.getPadding(), t.getBorder(), t.Style.BorderVSpacing()
	lc.extraTop += int(p.Top) + int(bd.Top) + vs
	lc.extraBottom += int(p.Bottom) + int(bd.Bottom) + vs
	t.layout(lc, 0)
	if t.needsPageBreakAnalysis() {
		t.analyzePageBreaks(lc, nil)
		t.extraTop, t.extraBottom = 0, 0
	} else {
		t.extraTop, t.extraBottom = lc.extraTop-prevTop, lc.extraBottom-prevBottom
	}
	lc.extraTop, lc.extraBottom = prevTop, prevBottom
}

// headerSection and footerSection return the repeated parts of a table.
func (t *Box) headerSection() *Box {
	if len(t.children) > 0 && t.children[0].header {
		return t.children[0]
	}
	return nil
}

func (t *Box) footerSection() *Box {
	if n := len(t.children); n > 0 && t.children[n-1].footer {
		return t.children[n-1]
	}
	return nil
}

// layoutRunningSections measures the header and footer of a paginated table
// before the rest is laid out.
func (t *Box) layoutRunningSections(lc *LayoutContext) {
	measure := func(s *Box) int {
		if s == nil {
			return 0
		}
		lc.noPageBreak++
		s.initContainingLayer(lc)
		s.layoutBox(lc)
		h := s.height
		s.reset(lc)
		lc.noPageBreak--
		return h
	}
	vs := t.Style.BorderVSpacing()
	header := measure(t.headerSection())
	lc.extraTop += header
	footer, spacing := 0, 0
	if s := t.footerSection(); s != nil {
		footer = measure(s)
		lc.extraBottom += footer + vs
	}
	if footer != 0 {
		spacing = vs
	}
	first := lc.rootLayer.firstPage(lc, t)
	if t.absY+t.ty+header+footer+spacing > first.bottom {
		t.needPageClear = true
	}
}

// layoutRow is TableRowBox.layout.
func (r *Box) layoutRow(lc *LayoutContext) {
	t := r.table()
	if !t.Style.IsPaginateTable() {
		r.layout(lc, 0)
		return
	}
	prevTop, prevBottom := lc.extraTop, lc.extraBottom
	r.calcRowExtraSpace()
	lc.extraTop += r.extraTop
	lc.extraBottom += r.extraBottom
	r.layout(lc, 0)
	if r.shouldMoveToNextPage(lc) {
		if t.firstBodyRow() == r {
			t.needPageClear = true
		} else {
			r.needPageClear = true
		}
	}
	lc.extraTop, lc.extraBottom = prevTop, prevBottom
}

func (t *Box) firstBodyRow() *Box {
	for _, s := range t.children {
		if !s.header && !s.footer && len(s.children) > 0 {
			return s.children[0]
		}
	}
	return nil
}

func (r *Box) shouldMoveToNextPage(lc *LayoutContext) bool {
	page := lc.rootLayer.firstPage(lc, r)
	if r.absY+r.height < page.bottom {
		return false
	}
	for _, cell := range r.children {
		if bl := cell.calcBlockBaseline(lc); bl != noBaseline && bl < page.bottom {
			return false
		}
	}
	return true
}

// calcRowExtraSpace finds the largest padding and border above and below the
// cells of a row.
func (r *Box) calcRowExtraSpace() {
	r.extraTop, r.extraBottom = 0, 0
	for _, c := range r.children {
		r.extraTop = max(r.extraTop, int(c.getPadding().Top)+int(c.getBorder().Top))
	}
	s := r.section()
	row := -1
	for i, c := range s.children {
		if c == r {
			row = i
			break
		}
	}
	if row < 0 || row >= len(s.grid) {
		return
	}
	for col, c := range s.grid[row] {
		if c == nil || c == spanningCell || row < s.numRows()-1 && s.cellAt(row+1, col) == c {
			continue
		}
		r.extraBottom = max(r.extraBottom, int(c.getPadding().Bottom)+int(c.getBorder().Bottom))
	}
}

// ---- painting ------------------------------------------------------------------------------

// limitedBorderEdge is getContentLimitedBorderEdge: the border box cut to the
// part of the current page. ok is false when nothing is to be painted.
func (p *painter) limitedBorderEdge(b *Box) (r Rect, ok bool) {
	r = b.paintingBorderEdge()
	owner := b
	switch b.Kind {
	case KTable:
		if b.limits == nil {
			return r, true
		}
	case KCell:
		if s := b.section(); !b.table().Style.IsPaginateTable() || s.header || s.footer {
			return r, true
		}
		if owner = b.parent; owner.limits == nil {
			return r, false
		}
	default:
		return r, true
	}
	limit := owner.limits.at(p.pageNo)
	if limit == nil {
		return r, b.Kind == KTable
	}
	if limit.top == limitUndefined || limit.bottom == limitUndefined {
		return r, true
	}
	above, below := owner.extraTop, owner.extraBottom
	if b.Kind == KTable {
		pad, bd, vs := b.getPadding(), b.getBorder(), b.Style.BorderVSpacing()
		above = int(pad.Top) + int(bd.Top) + vs
		below = int(pad.Bottom) + int(bd.Bottom) + vs
		if s := b.headerSection(); s != nil {
			above += s.height
		}
		if s := b.footerSection(); s != nil {
			below += s.height
		}
	}
	top, bottom := r.Y, r.Y+r.H
	if p.pageNo != owner.limits.initialPage {
		top = limit.top - above
	}
	if p.pageNo != owner.limits.lastPage() {
		bottom = limit.bottom + below
	}
	r.Y, r.H = top, bottom-top
	return r, true
}

// updateHeaderFooterPosition moves the repeated sections to the current page.
func (p *painter) updateHeaderFooterPosition(t *Box) {
	limit := t.limits.at(p.pageNo)
	if limit == nil {
		return
	}
	move := func(s *Box, home bool, y int) {
		if !s.originalYSet {
			s.originalY, s.originalYSet = s.absY, true
		}
		if home {
			y = s.originalY
		}
		if d := y - s.absY; d != 0 {
			s.y += d
			s.calcCanvasLocation()
			s.calcChildLocations()
			s.calcPaintingBounds(false)
		}
	}
	if s := t.headerSection(); s != nil && (limit.top != limitUndefined || p.pageNo == t.limits.initialPage) {
		move(s, p.pageNo == t.limits.initialPage, limit.top-t.Style.BorderVSpacing()-s.height)
	}
	if s := t.footerSection(); s != nil && (limit.bottom != limitUndefined || p.pageNo == t.limits.lastPage()) {
		move(s, p.pageNo == t.limits.lastPage(), limit.bottom)
	}
}

// childrenClipEdge is the area the content of an overflow box is clipped to.
func (p *painter) childrenClipEdge(b *Box) Rect {
	if b.Kind == KCell && b.table().Style.IsPaginateTable() {
		if r, ok := p.limitedBorderEdge(b); ok {
			bd, pad := b.getBorder(), b.getPadding()
			r.Y += int(bd.Top) + int(pad.Top)
			r.H -= int(bd.Top+bd.Bottom) + int(pad.Top+pad.Bottom)
			return r
		}
	}
	return b.paddingEdge(b.absX, b.absY)
}

// calcPaintingBounds is Box.calcPaintingInfo: the area covered by the box and
// its descendants, used to skip what is not on the page being painted.
func (b *Box) calcPaintingBounds(useCache bool) Rect {
	if b.boundsSet && useCache {
		return b.bounds
	}
	r := b.paintingClipEdge()
	if !b.Style.IsOverflowApplies() || b.Style.IsIdent("overflow", "visible") {
		if b.persistentBFC != nil {
			b.persistentBFC.performOnFloats(func(f *Box) { f.calcPaintingBounds(useCache) })
		}
		for _, c := range b.children {
			r = r.union(c.calcPaintingBounds(useCache))
		}
		for _, o := range b.inlineChildren {
			if c, ok := o.(*Box); ok {
				r = r.union(c.calcPaintingBounds(useCache))
			}
		}
	}
	b.bounds, b.boundsSet = r, true
	return r
}

// calcLayerBounds computes the painting bounds below a layer.
func calcLayerBounds(l *Layer) {
	l.master.calcPaintingBounds(true)
	for _, c := range l.children {
		if !c.master.Style.IsFixed() && c.master.Style.IsAbsolute() {
			calcLayerBounds(c)
		}
	}
}

// visible reports whether anything of the box may be on the current page.
func (p *painter) visible(b *Box) bool {
	if b.boundsSet {
		return p.clip.Intersects(b.bounds)
	}
	return p.clip.Intersects(b.paintingClipEdge()) || b.Kind == KLine && p.intersectsInlineBlocks(b)
}

func (p *painter) intersectsInlineBlocks(b *Box) bool {
	hit := func(c *Box) bool {
		if c.Kind == KInline {
			return p.intersectsInlineBlocks(c)
		}
		return p.intersectsAny(c, c)
	}
	for _, c := range b.children {
		if hit(c) {
			return true
		}
	}
	for _, o := range b.inlineChildren {
		if c, ok := o.(*Box); ok && hit(c) {
			return true
		}
	}
	return false
}
