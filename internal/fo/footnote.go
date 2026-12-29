package fo

// footnoteBody is a fo:footnote-body cited in a line.
type footnoteBody struct {
	node *Node
	lc   *lctx
	els  []*elem
}

// elements lays the body out over the full width of the region (all columns)
// and returns its element list. The context is that of the content the footnote is
// cited in; the keep conditions pending there apply to the footnote, too.
func (f *footnoteBody) elements(c *kctx) []*elem {
	if f.els != nil {
		return f.els
	}
	lc := &lctx{e: f.lc.e, refW: f.lc.fnW, refH: f.lc.refH, S: f.lc.S, E: f.lc.E, pageNum: f.lc.pageNum, pageFmt: f.lc.pageFmt, carry: f.lc.carry, fnW: f.lc.fnW, fnm: f.lc.fnm}
	b := lc.plainBlock(f.node)
	var els []*elem
	for !b.fin {
		els = append(els, b.next(c)...)
	}
	f.els = resolveElements(els)
	return f.els
}

// plainBlock lays out the children of an object without a box of its own.
func (lc *lctx) plainBlock(n *Node) *block {
	bb := lc.newBlockBuilder(n)
	bb.process(n.Children)
	bb.flush()
	b := newBlock()
	b.kind = lkPlain
	b.node = n
	b.width = lc.refW
	b.setKids(bb.items)
	return b
}

// makeFootnote notes a fo:footnote-body for the page breaker.
func (lc *lctx) makeFootnote(body *Node) *footnoteBody {
	if lc.fnW == 0 {
		return nil // footnotes are allowed in the flow only
	}
	// content laid out again for another page keeps its footnotes as they are
	f := lc.fnm[body]
	if f == nil {
		f = &footnoteBody{node: body, lc: lc}
		lc.fnm[body] = f
	}
	return f
}
