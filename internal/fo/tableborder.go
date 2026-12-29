package fo

// Borders of the collapsing model, ported from Apache FOP's
// CollapsingBorderResolver, ConditionalBorder and
// CollapsingBorderModelEyeCatching.

// which border of a cell edge applies
const (
	bNormal  = iota
	bLeading // leading/trailing: at the edge of the table on a page
	bRest    // where the cell itself is broken
)

// ranks of the objects a border comes from
const (
	hCell   = 0
	hRow    = -1
	hPart   = -2
	hColumn = -3
	hTable  = -4
)

type bspec struct {
	border
	holder int
	retain bool
}

var noBorder = &bspec{border: border{style: "none"}}

type condBorder [3]*bspec

func (s *bspec) width() int {
	if s.style == "none" || s.style == "hidden" {
		return 0
	}
	return mpt(s.w)
}

func newCond(s *bspec) condBorder {
	if s.retain {
		return condBorder{s, s, s}
	}
	return condBorder{s, s, noBorder}
}

// winner returns nil when both borders are equivalent.
func winner(x, y *bspec) *bspec {
	switch {
	case x.style == "hidden":
		return x
	case y.style == "hidden":
		return y
	case y.style == "none":
		return x
	case x.style == "none":
		return y
	}
	c := x.width() - y.width()
	if c == 0 {
		c = borderRank(x.style) - borderRank(y.style)
	}
	if c == 0 {
		c = x.holder - y.holder
	}
	if c > 0 {
		return x
	}
	if c < 0 {
		return y
	}
	return nil
}

func win(x, y *bspec) *bspec {
	if w := winner(x, y); w != nil {
		return w
	}
	return x
}

type which [3]bool

// integrate merges the border of a parent object or of a neighbour.
func (c *condBorder) integrate(o *condBorder, w which) {
	for i := range w {
		if w[i] {
			c[i] = win(c[i], o[i])
		}
	}
}

type gridUnit struct {
	cell   *cellInfo // nil: no cell here
	dc, dr int       // position inside a spanning cell
	bb, ba condBorder
	bs, be *bspec
}

func (g *gridUnit) primary() bool { return g.cell != nil && g.dc == 0 && g.dr == 0 }
func (g *gridUnit) lastRow() bool { return g.cell == nil || g.dr == g.cell.rs-1 }
func (g *gridUnit) lastCol() bool { return g.cell == nil || g.dc == g.cell.cs-1 }

// objBorders are the borders of a table, column, part or row.
type objBorders struct {
	b, a condBorder
	s, e *bspec
}

func (lc *lctx) bordersOf(n *Node, holder int) objBorders {
	if n == nil {
		c := newCond(noBorder)
		return objBorders{c, c, noBorder, noBorder}
	}
	mk := func(side string) *bspec {
		b := lc.borderOf(n, side, 0)
		return &bspec{b, holder, n.Props["border-"+side+"-width.conditionality"] == "retain"}
	}
	return objBorders{newCond(mk("top")), newCond(mk("bottom")), mk("left"), mk("right")}
}

// collapseBorders resolves the borders of all grid units of t.
func (lc *lctx) collapseBorders(t *table, n *Node) {
	tb := lc.bordersOf(n, hTable)
	cols := make([]objBorders, len(t.cols))
	for i, c := range t.cols {
		cols[i] = lc.bordersOf(c.node, hColumn)
		cols[i].b.integrate(&tb.b, which{true, false, true})
		cols[i].b[bLeading] = cols[i].b[bRest]
		cols[i].a.integrate(&tb.a, which{true, false, true})
		cols[i].a[bLeading] = cols[i].a[bRest]
	}
	all := which{true, true, true}
	between := func(x, y []*gridUnit) {
		for i, g := range y {
			if g.dr != 0 {
				continue
			}
			if w := winner(g.bb[bNormal], x[i].ba[bNormal]); w != nil {
				g.bb[bNormal], x[i].ba[bNormal] = w, w
			}
		}
	}
	level := func(c *condBorder) { c[bLeading], c[bRest] = c[bNormal], c[bNormal] }

	// what every row needs, whatever part it is in
	endRow := func(r *effRow, part *objBorders, first bool) {
		start, end := win(tb.s, part.s), win(tb.e, part.e)
		if r.node != nil {
			rb := lc.bordersOf(r.node, hRow)
			for _, g := range r.units {
				top, bottom := g.dr == 0, g.lastRow()
				g.bb.integrate(&rb.b, which{top, top, true})
				g.ba.integrate(&rb.a, which{bottom, bottom, true})
			}
			start, end = win(start, rb.s), win(end, rb.e)
		}
		if first {
			for _, g := range r.units {
				g.bb.integrate(&part.b, all)
			}
		}
		u := r.units
		u[0].bs = win(win(u[0].bs, cols[0].s), start)
		for i := 0; i+1 < len(u); i++ {
			if !u[i].lastCol() {
				continue
			}
			u[i].be = win(u[i].be, cols[i].e)
			u[i+1].bs = win(u[i+1].bs, cols[i+1].s)
			if w := winner(u[i].be, u[i+1].bs); w != nil {
				u[i].be, u[i+1].bs = w, w
			}
		}
		l := len(u) - 1
		u[l].be = win(win(u[l].be, cols[l].e), end)
	}
	lastInPart := func(r []*gridUnit, part *objBorders) {
		for _, g := range r {
			g.ba.integrate(&part.a, all)
		}
	}
	firstInTable := true
	firstRow := func(r []*gridUnit, w which) {
		for i, g := range r {
			g.bb.integrate(&cols[i].b, w)
		}
		firstInTable = false
	}

	var prev []*gridUnit
	leading := make([]condBorder, len(cols))
	trailing := make([]condBorder, len(cols))
	for i := range cols {
		leading[i], trailing[i] = cols[i].b, cols[i].a
	}
	if len(t.header) > 0 {
		pb := lc.bordersOf(t.header[0].part, hPart)
		for i, r := range t.header {
			endRow(r, &pb, i == 0)
			if prev != nil {
				between(prev, r.units)
			} else {
				for _, g := range r.units {
					level(&g.bb)
				}
				firstRow(r.units, which{true, false, true})
			}
			prev = r.units
		}
		lastInPart(prev, &pb)
		for i, g := range prev {
			level(&g.ba)
			if !t.omitHeader {
				leading[i] = g.ba
			}
		}
	}
	var footFirst, footLast []*gridUnit
	if len(t.footer) > 0 {
		pb := lc.bordersOf(t.footer[0].part, hPart)
		for i, r := range t.footer {
			endRow(r, &pb, i == 0)
			if i == 0 {
				footFirst = r.units
			} else {
				between(footLast, r.units)
			}
			footLast = r.units
		}
		lastInPart(footLast, &pb)
		for i, g := range footFirst {
			level(&g.bb)
			if !t.omitFooter {
				trailing[i] = g.bb
			}
		}
	}
	edge := which{false, true, true}
	var pb objBorders
	for i, r := range t.body {
		newPart := i == 0 || t.body[i-1].part != r.part
		if newPart {
			if i > 0 {
				lastInPart(prev, &pb)
			}
			pb = lc.bordersOf(r.part, hPart)
		}
		endRow(r, &pb, newPart)
		if firstInTable {
			firstRow(r.units, all)
		} else {
			between(prev, r.units)
			for k, g := range r.units {
				g.bb.integrate(&leading[k], edge)
			}
		}
		for k, g := range r.units {
			g.ba.integrate(&trailing[k], edge)
			if i == 0 {
				g.bb[bLeading] = g.bb[bNormal]
			}
		}
		prev = r.units
	}
	if len(t.body) > 0 {
		lastInPart(prev, &pb)
	}
	if footFirst != nil {
		if prev != nil {
			between(prev, footFirst)
		}
		for i, g := range footLast {
			level(&g.ba)
			g.ba.integrate(&cols[i].a, which{true, false, true})
		}
	} else {
		for i, g := range prev {
			g.ba.integrate(&cols[i].a, which{true, false, false})
		}
	}
	trail := func(r []*gridUnit) {
		for _, g := range r {
			g.ba[bLeading] = g.ba[bNormal]
		}
	}
	trail(prev)
	if len(t.header) > 0 {
		trail(t.header[len(t.header)-1].units)
	}
	trail(footLast)
}
