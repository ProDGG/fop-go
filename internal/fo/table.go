package fo

import (
	"strconv"
	"strings"
)

type colDef struct {
	kind int // 0 auto, 1 fixed, 2 proportional, 3 percent
	val  float64
	w    float64
	node *Node
}

type cellInfo struct {
	node   *Node
	row    int // index of the first row in its section
	col    int
	rs, cs int
	x, w   int // offset and width of the columns it covers
	blk    *block
	rows   [][]*gridUnit

	els          []*elem
	contentLen   int
	kPrev, kNext keepv
	brkB, brkA   int
	from         *effRow
}

// ---------- border resolution (collapsed model) ----------

func borderRank(s string) int {
	switch s {
	case "double":
		return 6
	case "solid":
		return 5
	case "dashed":
		return 4
	case "dotted":
		return 3
	case "ridge", "outset", "groove", "inset":
		return 2
	}
	return 1
}

// ---------- table layout ----------

func (lc *lctx) layoutTable(n *Node) vitem {
	e := lc.e
	b := newBlock()
	b.kind = lkTable
	cw := lc.pctBase()
	lc.boxProps(n, b, cw)
	t := &table{lc: lc, par: b, collapse: !strings.HasPrefix(n.Get("border-collapse"), "separate"),
		omitHeader: n.Get("table-omit-header-at-break") == "true", omitFooter: n.Get("table-omit-footer-at-break") == "true"}
	b.tbl = t
	if t.collapse {
		b.b = [4]border{{style: "none"}, {style: "none"}, {style: "none"}, {style: "none"}}
		b.p = [4]float64{}
	}
	S, E := lc.indents(n, b)
	hsep, vsep := 0.0, 0.0
	if !t.collapse {
		if v := n.Get("border-separation"); v != "" {
			toks := strings.Fields(v)
			if r, ok := e.parseLength(n, toks[0], 0); ok {
				hsep, vsep = r, r
			}
			if len(toks) > 1 {
				if r, ok := e.parseLength(n, toks[1], 0); ok {
					vsep = r
				}
			}
		}
		if v, ok := lc.length(n, "border-separation.inline-progression-dimension", cw); ok {
			hsep = v
		}
		if v, ok := lc.length(n, "border-separation.block-progression-dimension", cw); ok {
			vsep = v
		}
	}
	t.hsep, t.vsep = mpt(hsep)/2, mpt(vsep)/2
	deco := b.p[3] + b.b[3].w + b.p[1] + b.b[1].w
	tw := lc.refW - S - E // content width of the table box
	if v, ok := lc.length(n, "width", cw); ok {
		tw = v
	} else if v, ok := lc.length(n, "inline-progression-dimension", cw); ok {
		tw = v
	}
	if v, ok := lc.length(n, "inline-progression-dimension.maximum", cw); ok && tw > v {
		tw = v
	}
	b.width = tw + deco

	// ---- columns ----
	var cols []*colDef
	for _, c := range n.FindAll("table-column") {
		rep := 1
		if v, err := strconv.Atoi(strings.TrimSpace(c.Props["number-columns-repeated"])); err == nil && v > 0 {
			rep = v
		}
		cd := &colDef{node: c}
		spec := strings.TrimSpace(c.Props["column-width"])
		switch {
		case spec == "" || spec == "auto":
		case strings.HasPrefix(spec, "proportional-column-width("):
			inner := strings.TrimSuffix(strings.TrimPrefix(spec, "proportional-column-width("), ")")
			f, err := strconv.ParseFloat(strings.TrimSpace(inner), 64)
			if err != nil {
				f = 1
			}
			cd.kind, cd.val = 2, f
		case strings.HasSuffix(spec, "%"):
			f, err := strconv.ParseFloat(strings.TrimSuffix(spec, "%"), 64)
			if err == nil {
				cd.kind, cd.val = 3, f
			}
		default:
			if r, ok := lc.e.parseLength(c, spec, tw); ok {
				cd.kind, cd.val = 1, r
			}
		}
		for i := 0; i < rep; i++ {
			cp := *cd
			cols = append(cols, &cp)
		}
	}

	// ---- rows and cells ----
	ncols := len(cols)
	for _, h := range n.FindAll("table-header") {
		t.header = lc.sectionRows(h, t.header, &ncols)
	}
	for _, bd := range n.FindAll("table-body") {
		t.body = lc.sectionRows(bd, t.body, &ncols)
	}
	for _, f := range n.FindAll("table-footer") {
		t.footer = lc.sectionRows(f, t.footer, &ncols)
	}
	if ncols == 0 {
		return nil
	}
	for len(cols) < ncols {
		cols = append(cols, &colDef{})
	}
	t.cols = cols

	// ---- column widths ----
	avail := tw // FOP does not subtract border-separation from the column widths
	fixed, propSum := 0.0, 0.0
	autoN := 0
	for _, c := range cols {
		if c.kind == 0 { // FOP: column-width unspecified falls back to proportional-column-width(1)
			c.kind, c.val = 2, 1
		}
		switch c.kind {
		case 1:
			c.w = c.val
			fixed += c.w
		case 3:
			c.w = tw * c.val / 100
			fixed += c.w
		case 2:
			propSum += c.val
		default:
			autoN++
		}
	}
	rem := avail - fixed
	if rem < 0 {
		rem = 0
	}
	switch {
	case propSum > 0:
		for _, c := range cols {
			if c.kind == 2 {
				c.w = rem * c.val / propSum
			}
		}
		if autoN > 0 {
			// auto columns share nothing when proportional columns consume the width
			for _, c := range cols {
				if c.kind == 0 {
					c.w = 0
				}
			}
		}
	case autoN > 0:
		share := rem / float64(autoN)
		for _, c := range cols {
			if c.kind == 0 {
				c.w = share
			}
		}
	}
	// a table with too wide columns grows, and percentages count anew
	sum := 0
	for _, c := range cols {
		sum += mpt(c.w)
	}
	if sum > mpt(tw) {
		tw = pt(sum)
		b.width = tw + deco
		for _, c := range cols {
			if c.kind == 3 {
				c.w = tw * c.val / 100
			}
		}
	}
	t.colX = make([]int, ncols+1)
	for i, c := range cols {
		t.colX[i+1] = t.colX[i] + mpt(c.w)
	}
	sections := [][]*effRow{t.header, t.body, t.footer}
	for _, rows := range sections {
		lc.fillGrid(t, rows)
	}
	if t.collapse {
		lc.collapseBorders(t, n)
	}
	for _, rows := range sections {
		for _, r := range rows {
			for _, c := range r.cells {
				lc.layoutCell(t, c, S, E)
			}
		}
	}
	return b
}

// sectionRows appends the rows of a table-header, table-body or table-footer.
func (lc *lctx) sectionRows(sec *Node, rows []*effRow, ncols *int) []*effRow {
	var occ []int
	base := len(rows)
	addRow := func(rn *Node, cells []*Node) {
		r := &effRow{node: rn, part: sec, index: len(rows)}
		rows = append(rows, r)
		col := 0
		for _, cn := range cells {
			num := func(name string, def int) int {
				if v, err := strconv.Atoi(strings.TrimSpace(cn.Props[name])); err == nil && v > 0 {
					return v
				}
				return def
			}
			cs, rs := num("number-columns-spanned", 1), num("number-rows-spanned", 1)
			col = num("column-number", col+1) - 1
			for col < len(occ) && occ[col] > 0 {
				col++
			}
			for len(occ) < col+cs {
				occ = append(occ, 0)
			}
			for k := 0; k < cs; k++ {
				occ[col+k] = rs
			}
			r.cells = append(r.cells, &cellInfo{node: cn, row: r.index, col: col, rs: rs, cs: cs, from: r})
			col += cs
			*ncols = max(*ncols, col)
		}
		for i := range occ {
			if occ[i] > 0 {
				occ[i]--
			}
		}
	}
	var pending []*Node
	flush := func() {
		if len(pending) > 0 {
			addRow(nil, pending)
			pending = nil
		}
	}
	for _, c := range sec.Children {
		switch c.Name {
		case "table-row":
			flush()
			addRow(c, c.FindAll("table-cell"))
		case "table-cell":
			if c.Props["starts-row"] == "true" {
				flush()
			}
			pending = append(pending, c)
			if c.Props["ends-row"] == "true" {
				flush()
			}
		}
	}
	flush()
	// a cell cannot span beyond its part
	for _, r := range rows[base:] {
		for _, c := range r.cells {
			c.rs = min(c.rs, len(rows)-c.row)
		}
	}
	return rows
}

// fillGrid creates the grid units and finds the groups of rows tied by spans.
func (lc *lctx) fillGrid(t *table, rows []*effRow) {
	n := len(t.cols)
	for _, r := range rows {
		r.units = make([]*gridUnit, n)
	}
	for _, r := range rows {
		for _, c := range r.cells {
			own := newCond(noBorder)
			ob := objBorders{own, own, noBorder, noBorder}
			if t.collapse {
				ob = lc.bordersOf(c.node, hCell)
			}
			c.x, c.w = t.colX[c.col], t.colX[c.col+c.cs]-t.colX[c.col]
			for dr := 0; dr < c.rs; dr++ {
				var line []*gridUnit
				for dc := 0; dc < c.cs; dc++ {
					g := &gridUnit{cell: c, dc: dc, dr: dr, bb: ob.b, ba: ob.a, bs: noBorder, be: noBorder}
					if dr > 0 {
						g.bb[bNormal] = noBorder
					}
					if dr < c.rs-1 {
						g.ba[bNormal] = noBorder
					}
					if dc == 0 {
						g.bs = ob.s
					}
					if dc == c.cs-1 {
						g.be = ob.e
					}
					rows[c.row+dr].units[c.col+dc] = g
					line = append(line, g)
				}
				c.rows = append(c.rows, line)
			}
		}
	}
	group, left := 0, 0
	for _, r := range rows {
		for i, g := range r.units {
			if g == nil {
				none := newCond(noBorder)
				r.units[i] = &gridUnit{bb: none, ba: none, bs: noBorder, be: noBorder}
			} else if g.dr == 0 {
				left = max(left, g.cell.rs)
			}
		}
		r.group = group
		if left = max(left-1, 0); left == 0 {
			group++
		}
	}
}

// layoutCell lays out the content of a cell.
func (lc *lctx) layoutCell(t *table, c *cellInfo, S, E float64) {
	lc.e.opts.Stop.Check()
	e := lc.e
	cb := newBlock()
	cb.kind = lkCell
	w := pt(c.w)
	lc.boxProps(c.node, cb, w)
	cb.spB, cb.spA = nil, nil
	cb.kn, cb.kp, cb.kt, cb.bBefore, cb.bAfter = keepAuto, keepAuto, keepAuto, clsAuto, clsAuto
	var bs, be int
	if t.collapse {
		for _, l := range c.rows {
			bs, be = max(bs, l[0].bs.width()), max(be, l[len(l)-1].be.width())
		}
		bs, be = bs/2, be/2
	} else {
		bs, be = mpt(cb.b[3].w)+t.hsep, mpt(cb.b[1].w)+t.hsep
	}
	cb.left = pt(bs) + cb.p[3]
	cb.width = w - pt(bs+be) - cb.p[3] - cb.p[1] // content width
	inner := max(cb.width, 0)
	lcc := &lctx{e: e, refW: inner, refH: lc.refH, S: S, E: E, inPart: true, pageNum: lc.pageNum, pageFmt: lc.pageFmt, markers: lc.markers, carry: lc.carry, fnW: lc.fnW, fnm: lc.fnm}
	bb := lcc.newBlockBuilder(c.node)
	bb.process(c.node.Children)
	bb.flush()
	cb.setKids(bb.items)
	cb.markers = bb.markers
	c.blk = cb
}
