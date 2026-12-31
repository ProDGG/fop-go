package fo

import "strings"

// Port of Apache FOP's AbstractBreaker.doLayout, PageBreaker, PageProvider and
// FlowLayoutManager: the flow is turned into sequences of elements that end at
// forced breaks, each sequence is broken into columns and placed on pages.

// outPage is a page being filled.
type outPage struct {
	pm    *pageMaster
	num   int
	blank bool
	last  bool
	only  bool // chosen by page-position="only"
	spans []*outSpan
	full  bool // counts as not empty

	notes  []area // footnotes
	notesH int
	sep    []fkid
	sepH   int
}

// outSpan is a group of columns (fo: span-reference-area).
type outSpan struct {
	colW, gap int
	flows     [][]fkid
	used      []int
	cur       int
	top, h    int
}

func (p *outPage) addSpan(all bool) {
	br := p.pm.bodyRect()
	n, gap := p.pm.body.columns, mpt(p.pm.body.gap)
	if all {
		n = 1
	}
	if n == 1 {
		gap = 0
	}
	s := &outSpan{colW: (mpt(br.w) - (n-1)*gap) / n, gap: gap, flows: make([][]fkid, n), used: make([]int, n)}
	for _, o := range p.spans {
		s.top += o.h
	}
	p.spans = append(p.spans, s)
}

func (p *outPage) span() *outSpan { return p.spans[len(p.spans)-1] }

func (p *outPage) empty() bool {
	if p.full {
		return false
	}
	for _, s := range p.spans {
		for _, f := range s.flows {
			if len(f) > 0 {
				return false
			}
		}
	}
	return true
}

func (p *outPage) remaining() int {
	return mpt(p.pm.bodyRect().h) - p.span().top
}

func (p *outPage) renderFootnotes(r *renderCtx, br rect) {
	if len(p.notes) == 0 {
		return
	}
	y := br.y + br.h - pt(p.notesH+p.sepH)
	for _, k := range p.sep {
		k.it.render(r, br.x+k.dx, y+k.dy)
	}
	kids, _ := stack(p.notes, p.sepH)
	for _, k := range kids {
		k.it.render(r, br.x+k.dx, y+k.dy)
	}
}

// ---------- page provider ----------

type pageProvider struct {
	s         *seqRun
	first     int // number of the first page
	pages     []*outPage
	pickers   []masterPicker // state before each cached page
	picker    masterPicker
	startPage int
	startCol  int
	spanAll   bool
	lastNum   int // number of the last page, or -1
	lastAt    int // cached index of the last page, or -1
	hasOnly   bool
	skipOnly  bool
	err       error
}

func (pp *pageProvider) setStart(num, col int, all bool) {
	pp.startPage, pp.startCol, pp.spanAll = num, col, all
}

func (pp *pageProvider) create(num int, blank bool) *outPage {
	pp.pickers = append(pp.pickers, pp.picker)
	last := num == pp.lastNum
	pc := pageCtx{first: num == pp.first, odd: num%2 != 0, blank: blank, last: last,
		skipOnly: pp.skipOnly && pp.s.forcePageCount() != "odd"}
	only := pp.hasOnly && !pp.skipOnly
	if only {
		pc.last = true
	}
	pm, err := pp.picker.pick(pc)
	if err != nil {
		panic(layoutError{err})
	}
	p := &outPage{pm: pm, num: num, blank: blank, last: last, only: only}
	p.addSpan(pp.spanAll)
	pp.pages = append(pp.pages, p)
	switch {
	case last:
		pp.s.e.lastSeq = pp.s
	case !pc.first:
		pp.s.e.lastSeq = nil
	}
	return p
}

type layoutError struct{ err error }

func (pp *pageProvider) discard(i int) {
	if i < len(pp.pages) {
		pp.picker = pp.pickers[i]
		pp.pages, pp.pickers = pp.pages[:i], pp.pickers[:i]
	}
}

func (pp *pageProvider) page(num int, blank bool) *outPage {
	i := num - pp.first
	for len(pp.pages) < i {
		pp.create(pp.first+len(pp.pages), false)
	}
	if i == len(pp.pages) {
		pp.create(num, blank)
	}
	p := pp.pages[i]
	isLast := num == pp.lastNum
	replace := p.blank != blank
	if len(p.span().flows) == 1 && !pp.spanAll && p.pm.body.columns > 1 {
		replace = true
	}
	if (isLast && pp.lastAt != i) || (!isLast && pp.lastAt >= 0) {
		replace = true
		pp.lastAt = -1
		if isLast {
			pp.lastAt = i
		}
	}
	if replace {
		pp.discard(i)
		p = pp.create(num, blank)
	}
	return p
}

// column locates part i of the current sequence.
func (pp *pageProvider) column(i int) (p *outPage, page, col, n int) {
	col = pp.startCol + i
	for page = 0; ; page++ {
		p = pp.page(pp.startPage+page, false)
		n = len(p.span().flows)
		if col < n {
			return p, page, col, n
		}
		col -= n
	}
}

func (pp *pageProvider) availableBPD(i int) int {
	p, _, _, _ := pp.column(max(i, 0))
	return p.remaining()
}

func colWidth(p *outPage) int {
	n := p.pm.body.columns
	return (mpt(p.pm.bodyRect().w) - (n-1)*mpt(p.pm.body.gap)) / n
}

func (pp *pageProvider) compareIPDs(i int) int {
	p, page, col, n := pp.column(max(i, 0))
	if col+1 < n {
		return 0
	}
	return colWidth(p) - colWidth(pp.page(pp.startPage+page+1, false))
}

func (pp *pageProvider) endPage(i int) bool {
	if i < 0 {
		return false
	}
	_, _, col, n := pp.column(i)
	return col == n-1
}

// ---------- flow ----------

// flowItems lists the block-level children of a flow; runs of inline content
// are wrapped into anonymous blocks.
func flowItems(flow *Node) []*Node {
	var q, group []*Node
	if flow == nil {
		return nil
	}
	flush := func() {
		blank := true
		for _, g := range group {
			if g.Name != "#text" || strings.TrimSpace(g.Text) != "" {
				blank = false
			}
		}
		if !blank {
			q = append(q, &Node{Name: "block", Props: map[string]string{}, Parent: flow, Children: append([]*Node{}, group...)})
		}
		group = nil
	}
	for _, c := range flow.Children {
		switch {
		case isBlockLevel(c.Name):
			flush()
			q = append(q, c)
		case c.Name == "wrapper" && containsBlock(c):
			flush()
			// wrapper around blocks: flatten, the blocks inherit its properties
			q = append(q, flowItems(c)...)
		default:
			group = append(group, c)
		}
	}
	flush()
	return q
}

// flowGen generates the elements of the flow.
type flowGen struct {
	items []*Node
	i     int
	cur   child
	root  *block // owner of all positions
	ctx   kctx
	width float64 // cur was laid out for
	span  bool    // the current sequence spans all columns
	want  bool    // ... the next one
}

func spansAll(n *Node) bool {
	return (n.Name == "block" || n.Name == "block-container") && n.Props["span"] == "all"
}

func (g *flowGen) finished() bool { return g.cur == nil && g.i >= len(g.items) }

func (g *flowGen) load(lc *lctx) bool {
	for g.cur == nil && g.i < len(g.items) {
		it := lc.layoutBlockLevel(g.items[g.i])
		g.i++
		if it == nil {
			continue
		}
		g.root.kids = nil
		g.root.setKids([]vitem{it})
		g.cur, g.width = g.root.kids[0], lc.refW
	}
	return g.cur != nil
}

// next returns the elements up to the next forced break or change of span. The
// elements kept from an earlier layout come first; they are complete, nothing is
// added between them and the others.
func (g *flowGen) next(lc *lctx, kept []*elem) (els []*elem, spanChange bool) {
	if g.cur != nil {
		g.refit(lc)
	} else if len(kept) > 0 {
		return kept, false // nothing could be laid out again after them
	}
	done := func() []*elem { return append(kept, resolveElements(els)...) }
	for {
		if g.cur == nil && g.i < len(g.items) && spansAll(g.items[g.i]) != g.span {
			g.want = !g.span
			return done(), true
		}
		if !g.load(lc) {
			return done(), false
		}
		cc := &kctx{}
		ce := g.root.wrap(g.cur.next(cc), false)
		if g.cur.done() {
			g.cur = nil
		}
		if len(els) == 0 {
			g.ctx.addPrev(cc.kPrev)
		} else if !startsWithForced(ce) {
			els = g.root.inBetween(els, &g.ctx, cc)
		}
		g.ctx.addNext(cc.kNext)
		els = append(els, ce...)
		if endsWithForced(els) {
			return done(), false
		}
	}
}

// ---------- page breaker ----------

type pageBreaker struct {
	s         *seqRun
	pp        *pageProvider
	flow      *flowGen
	page      *outPage
	num       int
	firstPart bool
	handled   bool // the break before the next part has been dealt with
	balance   bool
	spanAll   bool
	sepH      int // of the separator the page breaking counts with
	rendered  int
	fnm       map[*Node]*footnoteBody
	redone    bool // the last page has been laid out again
	redoAt    int  // number of elements left when that was done last
	prevCols  int
	lastAt    int
}

type onlyPageError struct{}

func (b *pageBreaker) checkOnly() {
	if b.page.only {
		panic(onlyPageError{})
	}
}

func (b *pageBreaker) finishPage() {
	if b.page != nil {
		b.s.renderPage(b.page, b.rendered == 0)
		b.rendered++
		b.page = nil
	}
	if b.rendered > 100000 {
		panic(layoutError{errTooManyPages})
	}
}

func (b *pageBreaker) newPage(blank bool) {
	b.finishPage()
	b.num++
	b.page = b.pp.page(b.num, blank)
}

func (b *pageBreaker) lc() *lctx {
	br := b.page.pm.bodyRect()
	return &lctx{e: b.s.e, refW: pt(b.page.span().colW), refH: br.h, pctH: br.h, pageNum: b.num, pageFmt: b.s.pageFmt, carry: b.s.carry, fnW: br.w, fnm: b.fnm}
}

// breakTo handles the kind of break before the next part.
func (b *pageBreaker) breakTo(cls int, emptyContent bool) {
	switch cls {
	case clsAll, clsNone:
		b.page.addSpan(cls == clsAll)
		b.spanAll = cls == clsAll
		return
	case clsColumn, clsAuto, clsPage, clsUnset: // clsLine ends a page
		if b.page.pm.body.columns > 1 && len(b.page.span().flows) == 1 {
			b.checkOnly()
			b.newPage(false)
			b.page.addSpan(true)
			return
		}
		if cls != clsPage {
			if s := b.page.span(); s.cur < len(s.flows)-1 {
				s.cur++
				return
			}
			b.checkOnly()
			b.newPage(false)
			return
		}
	}
	empty := b.page.empty()
	even := b.num%2 == 0
	if !empty && ((even && cls == clsEven) || (!even && cls == clsOdd)) {
		b.checkOnly()
		b.newPage(true)
		empty, even = b.page.empty(), !even
	}
	if !empty || (even && cls == clsOdd) || (!even && cls == clsEven) {
		b.checkOnly()
		b.newPage(false)
	}
}

// sequence collects the next block sequence; startOn tells how it begins.
func (b *pageBreaker) sequence(startOn int, first []*elem) (seq *blockSeq, next int) {
	if !b.redone {
		if !b.firstPart {
			b.breakTo(startOn, false)
		}
		b.firstPart, b.handled = false, true
		b.pp.setStart(b.num, b.page.span().cur, b.spanAll)
	}
	b.flow.span = b.flow.want
	els, change := b.flow.next(b.lc(), first)
	next = startOn
	b.balance = false
	if change {
		next = clsNone
		if b.flow.want {
			next = clsAll
			b.balance = true
		}
	}
	if len(els) == 0 {
		return nil, next
	}
	for _, e := range els {
		if len(e.fns) > 0 && e.fnLists == nil {
			c := kctx{kNext: b.flow.ctx.kNext, kPrev: b.flow.ctx.kPrev}
			for _, f := range e.fns {
				e.fnLists = append(e.fnLists, f.elements(&c))
			}
			_, b.sepH = b.separator() // may be another one than on the page in the end
		}
	}
	var brk *pos
	if last := els[len(els)-1]; last.forced() {
		brk = last.pos
		els = els[:len(els)-1]
		if next = last.cls; next == clsPage {
			next = clsAny
		}
		if len(els) == 1 && els[0].isBox() && els[0].w == 0 && !holdsAbsolute(els[0].pos) {
			els = nil
		}
	}
	if seq = endSequence(els, brk); seq != nil {
		seq.startOn = startOn
	}
	return seq, next
}

func holdsAbsolute(p *pos) bool {
	for ; p != nil; p = p.inner {
		if s, ok := p.lm.(*solid); ok && s.own == nil {
			return true
		}
	}
	return false
}

// separator lays out the static content above the footnotes of the current page.
func (b *pageBreaker) separator() ([]fkid, int) {
	sc := b.s.statics["xsl-footnote-separator"]
	if sc == nil {
		return nil, 0
	}
	lc := b.lc()
	lc.refW, lc.fnW = lc.fnW, 0
	return stack(lc.plainBlock(sc).contain(0, true).areas(), 0)
}

func (b *pageBreaker) algorithm(seq *blockSeq) *pageBreaking {
	return &pageBreaking{stop: b.s.e.opts.Stop, seq: seq, columns: b.pp, recover: true, sep: b.sepH}
}

func (b *pageBreaker) run() {
	next := clsAny
	for !b.flow.finished() {
		var seq *blockSeq
		seq, next = b.sequence(next, nil)
		for seq != nil {
			alg := b.algorithm(seq)
			n := alg.find(0, true)
			ipdChange := alg.ipdDiff != 0
			if (ipdChange || !b.flow.finished() || n > 1) && b.page.only && b.page.pm.body.columns == 1 {
				panic(onlyPageError{})
			}
			pl := &partPlacer{seq: seq, lastBreak: -1}
			var first []*elem
			switch {
			case ipdChange:
				b.addParts(alg, pl, 0, n)
				// the content goes on in the column after the break
				first = b.flow.restart(seq, alg.beforeIPD.position, b.nextLC())
			case b.lastPageDiffers(alg, n):
				at := b.redoLastPage(alg, pl, n)
				first = b.flow.restart(seq, at, b.lc())
			default:
				b.place(alg, pl, n)
				seq = nil
			}
			if seq != nil {
				seq, next = b.sequence(clsColumn, first)
			}
		}
	}
}

// lastPageDiffers reports whether the last page has a master of its own with
// columns of another width, so that its content has to be laid out again.
func (b *pageBreaker) lastPageDiffers(alg *pageBreaking, n int) bool {
	pp := b.pp
	if !pp.picker.uses("last") || pp.picker.uses("only") {
		return false
	}
	p, _, _, cols := pp.column(pp.startCol) // sic: the column counts twice
	changed := b.prevCols > 0 && b.prevCols != cols
	b.prevCols = cols
	if (cols > 1 && n%cols == 0) || changed {
		return false
	}
	mp := pp.picker // a copy: the page is not taken
	last, err := mp.pick(pageCtx{first: len(pp.pages) == pp.first, odd: len(pp.pages)%2 != 0, last: true})
	// FOP leaves out a sequence that follows one with such a last page
	if seq := b.s.e.lastSeq; err != nil || (seq != nil && seq != b.s) || colWidth(&outPage{pm: last}) == colWidth(p) {
		return false
	}
	if ln := alg.lastPage; ln != nil {
		if q := alg.seq.els[ln.position].pos; q != nil && q.brk && !restartable(q) {
			return false
		}
	}
	if b.redone && len(alg.seq.els) >= b.redoAt {
		return false // no headway: FOP would go on forever or drop content
	}
	return (b.flow.finished() && !b.redone) || (b.redone && n > 1)
}

// redoLastPage places everything before the last page and returns the element
// after which the layout starts again (PageBreaker.prepareToRedoLayout).
func (b *pageBreaker) redoLastPage(alg *pageBreaking, pl *partPlacer, n int) int {
	at := -1
	_, _, col, _ := b.pp.column(n - 1)
	if k := n - 1 - col; k > 0 && !b.redone {
		b.addParts(alg, pl, 0, k)
		at = alg.breaks[k-1].at
		b.breakTo(clsPage, false)
	}
	b.handled = true
	b.pp.setStart(b.num, b.page.span().cur, b.spanAll)
	if !b.redone {
		b.setLast(b.num)
		b.page = b.pp.page(b.num, false)
		b.lastAt = b.pp.lastAt
	} else {
		b.setLast(b.num + 1)
		if b.lastAt >= 0 {
			b.pp.discard(b.lastAt)
		}
		b.page = b.pp.page(b.num, false)
	}
	b.redone, b.redoAt = true, len(alg.seq.els)
	return at
}

// nextLC is the context of the first column of the next page.
func (b *pageBreaker) nextLC() *lctx {
	if b.redone { // FOP does not turn the page before the layout then
		return b.lc()
	}
	p := b.pp.page(b.num+1, false)
	lc := b.lc()
	lc.refW, lc.refH, lc.pctH, lc.fnW, lc.pageNum = pt(colWidth(p)), p.pm.bodyRect().h, p.pm.bodyRect().h, p.pm.bodyRect().w, p.num
	return lc
}

// place chooses between plain placement, column balancing and a last page with
// a master of its own (PageBreaker.doPhase3).
func (b *pageBreaker) place(alg *pageBreaking, pl *partPlacer, n int) {
	lastDiffers := b.pp.picker.uses("last") || (b.pp.picker.uses("only") && b.onFirstPage(n-1))
	if !b.balance && !(b.flow.finished() && lastDiffers && !b.redone) {
		b.addParts(alg, pl, 0, n)
		return
	}
	// lay out everything before the last page, then start again on it
	_, _, col, _ := b.pp.column(n - 1)
	restart := n - 1 - col
	from := 0
	if restart > 0 {
		b.addParts(alg, pl, 0, restart)
		if from = alg.seq.firstBox(alg.breaks[restart-1].at + 1); from > 0 {
			b.breakTo(clsPage, false)
		}
	}
	b.handled = true
	b.pp.setStart(b.num, b.page.span().cur, b.spanAll)
	alg.seq.ignoreStart = from
	pl2 := &partPlacer{seq: alg.seq, lastBreak: pl.lastBreak}
	again := b.algorithm(alg.seq)
	if b.balance {
		again.balance = len(b.page.span().flows)
		again.considerShort = true
		b.addParts(again, pl2, 0, again.find(from, true))
		return
	}
	spans := b.pp.page(b.num, false).spans
	b.setLast(b.num)
	b.pp.page(b.num, false).spans = spans
	parts := again.find(from, true)
	if parts <= len(b.page.span().flows) && again.ipdDiff == 0 {
		b.page = b.pp.page(b.num, false)
		b.addParts(again, pl2, 0, parts)
		return
	}
	// the content does not fit the last page: one more page follows
	b.setLast(b.num + 1)
	b.addParts(alg, pl, restart, n-restart)
	if again.ipdDiff == 0 && b.num == b.pp.startPage {
		b.newPage(true)
	}
}

func (b *pageBreaker) onFirstPage(part int) bool {
	_, page, _, _ := b.pp.column(max(part, 0))
	return b.pp.startPage+page == b.pp.first
}

func (b *pageBreaker) setLast(num int) {
	if needsBlank(b.s.ps.Props["force-page-count"], b.pp.first, num) {
		num++
	}
	b.pp.lastNum = num
}

// addParts places parts from..from+n-1 of the sequence on the pages.
func (b *pageBreaker) addParts(alg *pageBreaking, pl *partPlacer, from, n int) {
	seq := alg.seq
	for i := from; i < from+n && i < len(alg.breaks); i++ {
		pb := alg.breaks[i]
		cls := seq.startOn
		if i > 0 {
			cls = clsColumn
			if e := seq.els[max(pl.lastBreak, 0)]; e.isPenalty() && e.pen != kInfinite {
				cls = e.cls
			}
		}
		if !b.handled {
			if !b.firstPart {
				b.breakTo(cls, pl.start > pb.at)
			}
			b.pp.setStart(b.num, b.page.span().cur, b.spanAll)
		}
		b.handled, b.firstPart = false, false

		as, ok := pl.place(pb, b.page.pm.body.displayAlign)
		if ok {
			s := b.page.span()
			var kids []fkid
			kids, s.used[s.cur] = stack(as, s.used[s.cur])
			s.flows[s.cur] = append(s.flows[s.cur], kids...)
			if len(as) > 0 {
				b.page.full = true
			}
		} else {
			b.page.full = true
		}
		b.addNotes(alg, pb, as)
		s := b.page.span()
		s.h = 0
		for _, u := range s.used {
			s.h = max(s.h, u)
		}
	}
}

func (b *pageBreaker) addNotes(alg *pageBreaking, pb partBreak, as []area) {
	p := b.page
	add := func(els []*elem, from, to int) {
		if from > to {
			return
		}
		notifyConditionals(els, from, to, -1)
		var ps []*pos
		for _, e := range els[from : to+1] {
			if e.pos != nil && e.pos.lm != nil {
				ps = append(ps, e.pos)
			}
		}
		if len(ps) == 0 {
			return
		}
		for _, a := range ps[0].lm.areas(ps, 0) {
			p.notes = append(p.notes, a)
			p.notesH += a.sb + a.h + a.sa
		}
	}
	head, foot := repeatedNotes(as)
	for _, l := range head {
		add(l, 0, len(l)-1)
	}
	for i := pb.fnFirstL; i <= pb.fnLastL && i < len(alg.fnLists); i++ {
		l := alg.fnLists[i]
		from, to := 0, len(l)-1
		if i == pb.fnFirstL {
			from = pb.fnFirstE
		}
		if i == pb.fnLastL {
			to = pb.fnLastE
		}
		add(l, from, to)
	}
	for _, l := range foot {
		add(l, 0, len(l)-1)
	}
	if len(p.notes) > 0 {
		p.sep, p.sepH = b.separator()
	}
}

// repeatedNotes finds the footnotes of repeated table headers and footers.
func repeatedNotes(as []area) (head, foot [][]*elem) {
	var walk func(v vitem)
	walk = func(v vitem) {
		switch t := v.(type) {
		case *tableFrag:
			for _, c := range t.in {
				walk(c)
			}
			head, foot = append(head, t.notes...), append(foot, t.late...)
		case *frag:
			for _, k := range t.kids {
				walk(k.it)
			}
		}
	}
	for _, a := range as {
		walk(a.it)
	}
	return
}
