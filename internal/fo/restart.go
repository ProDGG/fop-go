package fo

// Restarting the layout at a page with another column width (FOP: RestartAtLM):
// the content after the break is laid out again for the new width.

// restartable reports whether the elements of p can be made again; tables go on
// as they were begun.
func restartable(p *pos) bool {
	for ; p != nil; p = p.inner {
		if b, ok := p.lm.(*block); ok && (b.kind == lkTable || b.box != nil) {
			return false
		}
		if _, ok := p.lm.(*solid); ok {
			return false
		}
	}
	return true
}

// restart prepares the flow to go on after element at of seq. It returns the
// elements that are kept from the old layout.
func (g *flowGen) restart(seq *blockSeq, at int, lc *lctx) []*elem {
	els := seq.els[:len(seq.els)-seq.ignoreEnd]
	var kept []*elem
	if at >= 0 && at < len(els) && !restartable(els[at].pos) {
		box := false
		for at+1 < len(els) {
			at++
			e := els[at]
			box = box || e.isBox()
			if box {
				kept = append(kept, e)
			}
			if e.pos != nil && restartable(e.pos) {
				break
			}
		}
	}
	// the first content after the break
	j := at + 1
	for j < len(els) && !hasContentPos(els[j].pos) {
		j++
	}
	if j >= len(els) {
		return kept
	}
	old, ok := els[j].pos.inner.lm.(*block)
	if !ok {
		return kept
	}
	// items after old may already be part of the sequence
	g.i = g.itemIndex(old.node)
	g.cur = nil
	if !g.load(lc) {
		return kept
	}
	sub, k := inside(els, at, old)
	if nb, ok := g.cur.(*block); ok && begun(old, sub, k) {
		resume(old, nb, sub, k)
	} else if ok && at < 0 {
		// the sequence is laid out from its start again; for FOP the blocks
		// around its first line have shown border and padding already
		for nb.kind == lkBlock || nb.kind == lkContainer {
			nb.bbServed, nb.fvStart = true, true
			if len(nb.kids) == 0 {
				break
			}
			k, ok := nb.kids[0].(*block)
			if !ok || nb.kind != lkBlock || k.kind != lkBlock || k.node == nil || k.node.Name != "block" {
				break
			}
			nb = k
		}
	}
	return kept
}

func (g *flowGen) itemIndex(n *Node) int {
	for i, it := range g.items {
		if it == n {
			return i
		}
	}
	return len(g.items)
}

func hasContentPos(p *pos) bool { return p != nil && p.inner != nil && p.inner.lm != nil }

// inside lists the elements that belong to b, seen from b; at becomes the index
// of the last one before the break.
func inside(els []*elem, at int, b child) (sub []*elem, k int) {
	k = -1
	for i, e := range els {
		if e.pos == nil || e.pos.inner == nil || e.pos.inner.lm != b {
			continue
		}
		c := *e
		c.pos = e.pos.inner
		sub = append(sub, &c)
		if i <= at {
			k = len(sub) - 1
		}
	}
	return sub, k
}

func started(els []*elem, at int) bool {
	for i := 0; i <= at && i < len(els); i++ {
		if els[i].isBox() {
			return true
		}
	}
	return false
}

// begun reports whether something of b lies before the break after element at,
// maybe in an earlier sequence.
func begun(b *block, els []*elem, at int) bool {
	if b.resumed || started(els, at) {
		return true
	}
	j := at + 1
	for j < len(els) && !hasContentPos(els[j].pos) {
		j++
	}
	if j == len(els) || len(b.kids) == 0 || b.kind == lkItem || b.kind == lkTable {
		return false
	}
	next := els[j].pos.inner.lm
	if b.kids[0] != next {
		return true
	}
	if t, ok := next.(*block); ok {
		sub, k := inside(els, at, t)
		return begun(t, sub, k)
	}
	return false
}

// resume removes from nb, a new layout of old, what lies before the break.
func resume(old, nb *block, els []*elem, at int) {
	nb.bbServed, nb.fvStart, nb.resumed = true, true, true
	if old.kind == lkItem {
		var step *listStep
		for i := 0; i <= at && i < len(els); i++ {
			if p := els[i].pos; p.inner != nil && p.inner.step != nil {
				step = p.inner.step
			}
		}
		if step == nil {
			step = &listStep{to: [2]int{-1, -1}}
		}
		part := func(o, n *block, l []*elem, to int) *block {
			if o == nil || n == nil || to+1 >= len(l) {
				return nil
			}
			if o.resumed || started(l, to) {
				resume(o, n, l, to)
			}
			return n
		}
		nb.label = part(old.label, nb.label, old.labelEls, step.to[0])
		nb.body = part(old.body, nb.body, old.bodyEls, step.to[1])
		return
	}
	j := at + 1
	for j < len(els) && !hasContentPos(els[j].pos) {
		j++
	}
	if j >= len(els) {
		nb.kids = nil
		return
	}
	next := els[j].pos.inner.lm
	k := 0
	for k < len(old.kids) && old.kids[k] != next {
		k++
	}
	if old.skipped+k >= len(nb.kids) {
		return
	}
	nb.skipped = old.skipped + k
	nb.kids = nb.kids[nb.skipped:]
	sub, m := inside(els, at, next)
	switch t := next.(type) {
	case *block:
		if !begun(t, sub, m) {
			return
		}
	case *lineRun:
		if !t.resumed && !started(sub, m) {
			return
		}
	}
	switch t := next.(type) {
	case *block:
		if n, ok := nb.kids[0].(*block); ok {
			resume(t, n, sub, m)
		}
	case *lineRun:
		n, ok := nb.kids[0].(*lineRun)
		if !ok {
			return
		}
		var ln *lineBox
		for _, e := range sub[m+1:] {
			if ln = e.pos.line; ln != nil {
				break
			}
		}
		if ln == nil {
			return
		}
		var grown [2]int
		for i := m; i >= 0 && grown[1] == 0; i-- {
			if l := sub[i].pos.line; l != nil {
				grown = l.grown
			}
		}
		var lines []*lineBox
		if ln.src != nil && len(n.lines) > 0 {
			lines = ln.src.reflowLines(ln, n.lines[0].w-ln.w, grown)
		}
		if lines == nil {
			lines = []*lineBox{ln}
		}
		for _, l := range n.lines {
			if l.paraID > ln.paraID {
				if l.src != nil {
					l.src.lc.place(l, l.src.po.strut, grown)
				}
				lines = append(lines, l)
			}
		}
		n.lines, n.resumed = lines, true
	}
}

// refit prepares the item in progress for a page of another width: what
// follows a forced break has not been laid out yet.
func (g *flowGen) refit(lc *lctx) {
	old, ok := g.cur.(*block)
	if !ok || g.width == lc.refW || !(old.kind == lkBlock || old.kind == lkContainer) {
		return
	}
	i := g.itemIndex(old.node)
	if i >= len(g.items) {
		return
	}
	g.i, g.cur = i, nil
	if g.load(lc) {
		if n, ok := g.cur.(*block); ok && old.carryOn(n) {
			return
		}
	}
	g.i, g.cur = i+1, old
	g.root.kids = []child{old}
}

// carryOn makes nb, a new layout of b, go on where b has stopped.
func (b *block) carryOn(nb *block) bool {
	kids := nb.kids
	if b.skipped > len(kids) || len(kids)-b.skipped != len(b.kids) || b.fixedH {
		return false
	}
	nb.kids, nb.skipped, nb.resumed = kids[b.skipped:], b.skipped, b.resumed
	nb.cur, nb.fin, nb.npos = b.cur, b.fin, b.npos
	nb.bbServed, nb.fvStart = b.bbServed, b.fvStart
	if nb.cur >= len(nb.kids) {
		return true
	}
	switch k := b.kids[b.cur].(type) {
	case *block:
		if !k.bbServed && !k.fvStart && k.cur == 0 && !k.resumed {
			break // not begun
		}
		n, ok := nb.kids[nb.cur].(*block)
		if ok && (k.kind == lkBlock || k.kind == lkContainer) && k.carryOn(n) {
			break
		}
		nb.kids[nb.cur] = k
	case *lineRun:
		if k.resumed {
			nb.kids[nb.cur] = k
		}
	}
	return true
}
