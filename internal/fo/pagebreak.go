package fo

import (
	"math"

	"github.com/ProDGG/fop-go/internal/cancel"
)

// Port of Apache FOP's PageBreakingAlgorithm and
// BalancingColumnBreakingAlgorithm on top of BreakingAlgorithm. A "line" of the
// algorithm is a column of a page.

// blockSeq is AbstractBreaker.BlockSequence.
type blockSeq struct {
	els         []*elem
	ignoreStart int
	ignoreEnd   int
	startOn     int
}

func (s *blockSeq) firstBox(i int) int {
	if i < 0 || i >= len(s.els) {
		return len(s.els)
	}
	for i < len(s.els) && !s.els[i].isBox() {
		i++
	}
	return i
}

type pNode struct {
	position, line, fitness             int
	totalWidth, totalStretch, totalSh   int
	insertedFn, totalFn, fnList, fnElem int
	ratio                               float64
	availSh, availSt, difference        int
	demerits                            float64
	previous, next                      *pNode
	recovery                            int
}

// partBreak is AbstractBreaker.PageBreakPosition.
type partBreak struct {
	at                                   int
	ratio                                float64
	difference                           int
	fnFirstL, fnFirstE, fnLastL, fnLastE int
}

type pBest struct {
	demerits                   [4]float64
	node                       [4]*pNode
	ratio                      [4]float64
	sh, st, diff               [4]int
	ins, total, fnList, fnElem [4]int
	best                       int
}

func (b *pBest) reset() {
	for i := range b.demerits {
		b.demerits[i] = infDemerits
	}
	b.best = -1
}

type pageBreaking struct {
	stop                                *cancel.Checker
	seq                                 *blockSeq
	columns                             pageColumns // nil: a single part of height lineWidth
	width                               int
	autoH                               bool
	favorSingle, recover, considerShort bool
	sep                                 int // height of the footnote separator
	balance                             int // number of columns to balance, or 0
	ideal                               []int

	force                             bool
	totalWidth, totalStretch, totalSh int
	lines                             map[int][2]*pNode
	active                            int
	startLine, endLine                int
	best                              pBest
	lastShort, lastLong               *pNode
	lastDeactivated, lastRecovered    *pNode

	fnLists             [][]*elem
	fnLengths           []int
	totalFn, insertedFn int
	fnPending, newFn    bool
	firstNewFn          int
	fnList, fnElem      int
	keepCls             int
	beforeKeepSwitch    *pNode

	ipdDiff   int
	beforeIPD *pNode
	lastPage  *pNode
	breaks    []partBreak
}

// pageColumns gives the geometry of the columns a sequence is broken into.
type pageColumns interface {
	availableBPD(i int) int
	compareIPDs(i int) int
	endPage(i int) bool
}

const (
	splitFootnoteDemerits    = 5000
	deferredFootnoteDemerits = 10000
	maxRecoveryAttempts      = 5
)

func (b *pageBreaking) lineWidth(i int) int {
	if b.columns != nil {
		return b.columns.availableBPD(i)
	}
	return b.width
}

func (b *pageBreaking) node(position, line, fitness, tw, ts, tsh int, ratio float64, sh, st, diff int, dem float64, prev *pNode) *pNode {
	return &pNode{position: position, line: line, fitness: fitness, totalWidth: tw, totalStretch: ts, totalSh: tsh,
		insertedFn: b.insertedFn, totalFn: b.totalFn, fnList: b.fnList, fnElem: b.fnElem,
		ratio: ratio, availSh: sh, availSt: st, difference: diff, demerits: dem, previous: prev}
}

func (b *pageBreaking) addNode(line int, n *pNode) {
	if b.columns != nil && n.position < len(b.seq.els)-1 && line > 0 {
		b.ipdDiff = b.columns.compareIPDs(line - 1)
		if b.ipdDiff != 0 {
			if b.beforeIPD == nil || n.demerits < b.beforeIPD.demerits {
				b.beforeIPD = n
			}
			return
		}
	}
	if n.position == len(b.seq.els)-1 {
		b.ipdDiff = 0
	} else if line > 0 {
		b.lastPage = n
	}
	l := b.lines[line]
	n.next = nil
	if l[1] != nil {
		l[1].next = n
	} else {
		l[0] = n
		b.endLine = line + 1
	}
	l[1] = n
	b.lines[line] = l
	b.active++
}

func (b *pageBreaking) removeNode(line int, n *pNode) {
	l := b.lines[line]
	if l[0] != n {
		p := l[0]
		for p != nil && p.next != n {
			p = p.next
		}
		if p == nil {
			return
		}
		p.next = n.next
		if p.next == nil {
			l[1] = p
		}
		b.lines[line] = l
	} else {
		l[0] = n.next
		if n.next == nil {
			l[1] = nil
		}
		b.lines[line] = l
		for b.startLine < b.endLine && b.lines[b.startLine][0] == nil {
			b.startLine++
		}
	}
	b.active--
}

func (b *pageBreaking) compareNodes(x, y *pNode) *pNode {
	if x == nil {
		return y
	}
	if y == nil {
		return x
	}
	if b.columns != nil {
		ex, ey := b.columns.endPage(x.line-1), b.columns.endPage(y.line-1)
		if ex != ey {
			if ex {
				return x
			}
			return y
		}
	}
	if y.position > x.position || (y.position == x.position && y.demerits < x.demerits) {
		return y
	}
	return x
}

// find runs the algorithm from element start on and returns the number of parts.
func (b *pageBreaking) find(start int, force bool) int {
	b.force = force
	b.lines = map[int][2]*pNode{}
	b.fnElem = -1
	b.best.reset()
	prev := start
	if fb := b.seq.firstBox(start); fb < len(b.seq.els) {
		prev = fb - 1
	}
	b.addNode(0, b.node(max(prev, 0), 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, nil))
	lastForced := b.lines[0][0]
	prevBox := false
	for i := start; i < len(b.seq.els); i++ {
		b.stop.Tick()
		e := b.seq.els[i]
		b.handle(e, i, prevBox)
		prevBox = e.isBox()
		if b.active > 0 {
			continue
		}
		if b.ipdDiff != 0 {
			n := b.beforeIPD
			b.collect(n, n.line+1)
			return n.line
		}
		if !b.force {
			return 0
		}
		if b.lastDeactivated != nil && b.lastDeactivated != lastForced {
			if b.lastDeactivated.ratio > 0 {
				b.lastShort = b.lastDeactivated
			} else {
				b.lastLong = b.lastDeactivated
			}
		}
		if b.lastShort == nil || lastForced.position == b.lastShort.position {
			lastForced = b.recoverOverflow()
		} else {
			lastForced = b.lastShort
			b.lastRecovered = nil
		}
		i = b.restart(lastForced, i)
	}
	for i := b.startLine; i < b.endLine; i++ {
		for n := b.lines[i][0]; n != nil; n = n.next {
			if n.insertedFn < b.totalFn {
				b.footnotePages(n)
			}
		}
	}
	var bestN *pNode
	for i := b.startLine; i < b.endLine; i++ {
		for n := b.lines[i][0]; n != nil; n = n.next {
			if !(b.favorSingle && n.line > 1 && bestN != nil && abs(bestN.difference) < bestN.availSh) {
				bestN = b.compareNodes(bestN, n)
			}
			if n != bestN {
				b.removeNode(i, n)
			}
		}
	}
	if bestN == nil {
		return 0
	}
	b.collect(bestN, bestN.line)
	return bestN.line
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (b *pageBreaking) handle(e *elem, i int, prevBox bool) {
	switch e.kind {
	case eBox:
		b.totalWidth += e.w
		if len(e.fnLists) > 0 {
			b.addFootnotes(e.fnLists)
		}
	case eGlue:
		if prevBox {
			b.consider(e, i)
		}
		b.totalWidth += e.w
		b.totalStretch += e.st
		b.totalSh += e.sh
	case ePen:
		if e.pen < kInfinite || e.cls == clsPage || e.cls == clsColumn {
			b.consider(e, i)
		}
	}
}

func (b *pageBreaking) addFootnotes(lists [][]*elem) {
	if !b.fnPending {
		b.fnPending = true
		b.fnLists, b.fnLengths, b.totalFn = nil, nil, 0
	}
	if !b.newFn {
		b.newFn = true
		b.firstNewFn = len(b.fnLists)
	}
	for _, l := range lists {
		n := contentLength(l)
		b.fnLists = append(b.fnLists, l)
		b.totalFn += n
		if k := len(b.fnLengths); k > 0 {
			n += b.fnLengths[k-1]
		}
		b.fnLengths = append(b.fnLengths, n)
	}
}

func (b *pageBreaking) restart(n *pNode, cur int) int {
	n.demerits = 0
	b.addNode(n.line, n)
	b.startLine, b.endLine = n.line, n.line+1
	b.totalWidth, b.totalStretch, b.totalSh = n.totalWidth, n.totalStretch, n.totalSh
	b.lastShort, b.lastLong = nil, nil
	i := n.position
	for i+1 < len(b.seq.els) && !b.seq.els[i+1].isBox() {
		i++
	}
	b.newFn = false
	if b.fnPending {
		for j := min(cur, len(b.seq.els)-1); j >= n.position; j-- {
			if k := len(b.fnLists) - len(b.seq.els[j].fnLists); k >= 0 {
				b.fnLists, b.fnLengths = b.fnLists[:k], b.fnLengths[:k]
			}
		}
		if len(b.fnLists) == 0 {
			b.fnPending = false
		}
		b.fnElem, b.fnList, b.totalFn, b.insertedFn = n.fnElem, n.fnList, n.totalFn, n.insertedFn
	}
	return i
}

func (b *pageBreaking) recoverOverflow() *pNode {
	if b.columns != nil && b.columns.compareIPDs(b.lastLong.line-1) != 0 {
		return b.lastLong
	}
	if !b.recover {
		return b.lastLong
	}
	if b.lastRecovered == nil {
		b.lastRecovered = b.lastLong
	}
	long := b.lastLong
	n := b.recoverTooLong(long)
	n.recovery = long.previous.recovery + 1
	if n.recovery > maxRecoveryAttempts {
		n = b.lastRecovered
		b.lastRecovered = nil
		b.startLine, b.endLine = n.line, n.line
	}
	return n
}

func (b *pageBreaking) recoverTooLong(long *pNode) *pNode {
	if b.beforeKeepSwitch == nil || b.keepCls == clsAuto || b.columns == nil {
		if long.previous.previous == nil && !b.seq.els[0].isPenalty() {
			b.seq.els = append([]*elem{{kind: ePen}}, b.seq.els...)
		}
		p := long.previous
		return b.node(p.position, p.line+1, 1, 0, 0, 0, 0, 0, 0, 0, 0, p)
	}
	n := b.beforeKeepSwitch
	b.beforeKeepSwitch = nil
	for !b.columns.endPage(n.line - 1) {
		n = b.node(n.position, n.line+1, 1, 0, 0, 0, 0, 0, 0, 0, 0, n) // an empty column
	}
	return n
}

func (b *pageBreaking) canEnd(e *elem, line int) bool {
	if !e.isPenalty() {
		return true
	}
	if b.columns == nil || e.pen <= 0 || e.cls == clsAuto {
		return true
	}
	if e.cls == clsPage {
		return e.pen < kInfinite || !b.columns.endPage(line-1)
	}
	return e.pen < kInfinite
}

func (b *pageBreaking) consider(e *elem, idx int) {
	if e.isPenalty() {
		switch e.cls {
		case clsPage, clsColumn:
			if b.keepCls != e.cls {
				b.beforeKeepSwitch = b.lastShort
			}
			b.keepCls = e.cls
		case clsAuto:
			b.keepCls = clsAuto
		}
	}
	b.lastDeactivated, b.lastLong = nil, nil
	for line := b.startLine; line < b.endLine; line++ {
		for n := b.lines[line][0]; n != nil; n = n.next {
			if n.position == idx {
				continue
			}
			diff := b.difference(n, e, idx)
			if !b.canEnd(e, b.endLine) {
				break
			}
			r := b.ratio(n, diff)
			sh, st := b.totalSh-n.totalSh, b.totalStretch-n.totalStretch
			if r < -1 || e.forced() {
				b.removeNode(line, n)
				b.lastDeactivated = b.compareNodes(b.lastDeactivated, n)
			}
			fit := computeFitness(r)
			dem := b.computeDemerits(n, e, fit, r)
			if r >= -1 && r <= 1 && dem < b.best.demerits[fit] {
				b.record(dem, n, r, sh, st, diff, fit)
				b.lastShort = nil
			}
			if b.force && (r <= -1 || r > 1) {
				tw, ts, tsh := b.totalsAfter(idx)
				if r <= -1 {
					if b.lastLong == nil || dem < b.lastLong.demerits {
						b.lastLong = b.node(idx, line+1, fit, tw, ts, tsh, r, sh, st, diff, dem, n)
					}
				} else if b.lastShort == nil || dem <= b.lastShort.demerits {
					if b.considerShort {
						b.record(dem, n, r, sh, st, diff, fit)
					}
					b.lastShort = b.node(idx, line+1, fit, tw, ts, tsh, r, sh, st, diff, dem, n)
				}
			}
		}
		b.addBreaks(line, idx)
	}
	b.newFn = false
}

func (b *pageBreaking) record(dem float64, n *pNode, r float64, sh, st, diff, fit int) {
	t := &b.best
	t.demerits[fit], t.node[fit], t.ratio[fit], t.sh[fit], t.st[fit], t.diff[fit] = dem, n, r, sh, st, diff
	if t.best == -1 || dem < t.demerits[t.best] {
		t.best = fit
	}
	t.ins[fit], t.total[fit], t.fnList[fit], t.fnElem[fit] = b.insertedFn, b.totalFn, b.fnList, b.fnElem
}

// totalsAfter are the totals at the start of the part following a break at idx.
func (b *pageBreaking) totalsAfter(idx int) (w, st, sh int) {
	w, st, sh = b.totalWidth, b.totalStretch, b.totalSh
	for i := idx; i < len(b.seq.els); i++ {
		e := b.seq.els[i]
		if e.isBox() || (e.forced() && i != idx) {
			break
		}
		if e.isGlue() {
			w, st, sh = w+e.w, st+e.st, sh+e.sh
		}
	}
	return
}

func (b *pageBreaking) addBreaks(line, idx int) {
	t := &b.best
	if t.best == -1 {
		return
	}
	tw, ts, tsh := b.totalsAfter(idx)
	limit := t.demerits[t.best] + kFlaggedPen
	for i := 0; i <= 3; i++ {
		if t.demerits[i] != infDemerits && t.demerits[i] <= limit {
			n := b.node(idx, line+1, i, tw, ts, tsh, t.ratio[i], t.sh[i], t.st[i], t.diff[i], t.demerits[i], t.node[i])
			n.insertedFn, n.totalFn, n.fnList, n.fnElem = t.ins[i], t.total[i], t.fnList[i], t.fnElem[i]
			b.addNode(line+1, n)
		}
	}
	t.reset()
}

func (b *pageBreaking) difference(n *pNode, e *elem, idx int) int {
	w := b.totalWidth - n.totalWidth
	if e.isPenalty() {
		w += e.w
	}
	avail := b.lineWidth(n.line)
	if b.fnPending {
		if all := b.totalFn - n.insertedFn; all > 0 {
			w += b.sep
			fits := w+all <= avail
			split := 0
			if !fits {
				defer_ := b.noBreakBetween(n.position, idx) && b.deferred(n.fnList, n.fnElem, n.insertedFn)
				if defer_ || b.newFn {
					split = b.footnoteSplit(n.fnList, n.fnElem, n.insertedFn, avail-w, defer_)
				}
			}
			if split > 0 {
				w += split
				b.insertedFn = n.insertedFn + split
			} else {
				w += all
				b.insertedFn = n.insertedFn + all
				b.fnList = len(b.fnLists) - 1
				b.fnElem = len(b.fnLists[b.fnList]) - 1
			}
		}
	}
	d := avail - w
	if b.autoH && d < 0 {
		return 0
	}
	return d
}

func (b *pageBreaking) noBreakBetween(from, to int) bool {
	els := b.seq.els
	i := from + 1
	for i < len(els) && !els[i].isBox() {
		i++
	}
	for ; i < to; i++ {
		if (els[i].isGlue() && els[i-1].isBox()) || (els[i].isPenalty() && els[i].pen < kInfinite) {
			break
		}
	}
	return i == to
}

func (b *pageBreaking) deferred(list, el, inserted int) bool {
	return (b.newFn && b.firstNewFn != 0 && (list < b.firstNewFn-1 || el < len(b.fnLists[list])-1)) || inserted < b.totalFn
}

// footnoteSplit returns how much of the pending footnotes fits into avail and
// records where they are cut.
func (b *pageBreaking) footnoteSplit(list, el, prevLen, avail int, canDefer bool) int {
	if avail <= 0 {
		return 0
	}
	split := 0
	added := false
	if el == len(b.fnLists[list])-1 {
		list++
		el = 0
	} else {
		el++
	}
	if len(b.fnLists)-1 > list {
		if !canDefer && b.newFn && b.firstNewFn > 0 {
			split = b.fnLengths[b.firstNewFn-1] - prevLen
			list, el = b.firstNewFn, 0
		}
		for list < len(b.fnLengths) && b.fnLengths[list]-prevLen <= avail {
			split = b.fnLengths[list] - prevLen
			added = true
			list++
			el = 0
		}
	}
	if list >= len(b.fnLists) {
		return 0
	}
	els := b.fnLists[list]
	next := el
	prevSplit, prevIdx, idx := 0, -1, -1
	for split <= avail {
		if added {
			prevSplit, prevIdx = split, idx
		}
		if next >= len(els) {
			break
		}
		box := false
	scan:
		for next < len(els) {
			e := els[next]
			next++
			switch e.kind {
			case eBox:
				split += e.w
				box = true
				if split > prevSplit {
					added = true
				}
			case eGlue:
				if box {
					idx = next - 1
					// the glue is dropped at the break but counts when the note goes on
					split += 0
					break scan
				}
				split += e.w
			default:
				if e.pen < kInfinite {
					idx = next - 1
					break scan
				}
				box = false
			}
		}
	}
	if !added {
		return 0
	}
	if prevSplit > 0 {
		if prevIdx != -1 {
			b.fnList, b.fnElem = list, prevIdx
		} else {
			b.fnList = list - 1
			b.fnElem = len(b.fnLists[list-1]) - 1
		}
	}
	return prevSplit
}

func (b *pageBreaking) ratio(n *pNode, diff int) float64 {
	switch {
	case diff > 0:
		if m := b.totalStretch - n.totalStretch; m > 0 {
			return float64(diff) / float64(m)
		}
		return infiniteRatio
	case diff < 0:
		if m := b.totalSh - n.totalSh; m > 0 {
			return float64(diff) / float64(m)
		}
		return -infiniteRatio
	}
	return 0
}

func (b *pageBreaking) computeDemerits(n *pNode, e *elem, fit int, r float64) float64 {
	if b.balance > 0 {
		return b.balancedDemerits(n)
	}
	f := math.Abs(r)
	f = 1 + 100*f*f*f
	dem := f * f
	if e.isPenalty() {
		p := float64(e.pen)
		if p >= 0 {
			f += p
			dem = f * f
		} else if !e.forced() {
			dem = f*f - p*p
		}
	}
	if abs(fit-n.fitness) > 1 {
		dem += kFlaggedPen
	}
	if b.fnPending {
		if k := len(b.fnLists) - 1 - b.fnList; k > 0 {
			dem += float64(k * deferredFootnoteDemerits)
		}
		if b.fnList < len(b.fnLists) && b.fnElem < len(b.fnLists[b.fnList])-1 {
			dem += splitFootnoteDemerits
		}
	}
	return dem + n.demerits
}

// footnotePages adds pages for the footnotes left over at the end.
func (b *pageBreaking) footnotePages(last *pNode) {
	b.insertedFn, b.fnList, b.fnElem = last.insertedFn, last.fnList, last.fnElem
	avail := b.lineWidth(last.line)
	prev := last
	fresh := false
	for b.insertedFn < b.totalFn {
		split := 0
		if b.totalFn-b.insertedFn > avail {
			split = b.footnoteSplit(b.fnList, b.fnElem, b.insertedFn, avail, true)
			if split == 0 && !fresh {
				n := b.node(last.position, prev.line+1, 1, b.insertedFn-prev.insertedFn, 0, 0, 0, 0, 0, 0, 0, prev)
				b.addNode(n.line, n)
				b.removeNode(prev.line, prev)
				prev = n
				avail = b.lineWidth(n.line)
				fresh = true
				continue
			}
		}
		fresh = false
		if split > 0 {
			avail -= split
			b.insertedFn += split
			continue
		}
		b.insertedFn = b.totalFn
		b.fnList = len(b.fnLists) - 1
		b.fnElem = len(b.fnLists[b.fnList]) - 1
	}
	n := b.node(last.position, prev.line+1, 1, b.totalFn-prev.insertedFn, 0, 0, 0, 0, 0, 0, 0, prev)
	b.addNode(n.line, n)
	b.removeNode(prev.line, prev)
}

// collect follows the chosen nodes back and fills b.breaks.
func (b *pageBreaking) collect(n *pNode, total int) {
	for ; n.line > 0 && n.previous != nil; n = n.previous {
		diff, r := n.difference, n.ratio
		notLast := n.line < total
		switch {
		case r < 0:
			diff = 0
		case r <= 1 && notLast:
			diff = 0
		case r > 1:
			r = 1
			diff -= n.availSt
		default:
			r = 0
		}
		p := n.previous
		fl, fe := p.fnList, p.fnElem
		if len(b.fnLists) > 0 && fl < len(b.fnLists) && fe == len(b.fnLists[fl])-1 {
			fl, fe = fl+1, 0
		} else {
			fe++
		}
		b.breaks = append([]partBreak{{at: n.position, ratio: r, difference: diff,
			fnFirstL: fl, fnFirstE: fe, fnLastL: n.fnList, fnLastE: n.fnElem}}, b.breaks...)
	}
}

// ---------- column balancing ----------

func (b *pageBreaking) balancedDemerits(n *pNode) float64 {
	if b.ideal == nil {
		b.ideal = b.idealBreaks(n.position)
	}
	var trail []int
	for p := n; p != nil; p = p.previous {
		trail = append([]int{p.position}, trail...)
	}
	if len(trail) > len(b.ideal) {
		return infDemerits
	}
	for i, at := range trail {
		if at != 0 && at != b.ideal[i] {
			return infDemerits
		}
	}
	return float64(b.balance + 1 - len(trail))
}

type colRange struct{ from, to int }

func (b *pageBreaking) legal(i int, prevBox bool) bool {
	e := b.seq.els[i]
	return (e.isPenalty() && e.pen < kInfinite) || (prevBox && e.isGlue())
}

func (b *pageBreaking) colLength(c colRange) int {
	if c.from > c.to {
		return 0
	}
	n := contentLength(b.seq.els[c.from : c.to+1])
	if e := b.seq.els[c.to]; e.isPenalty() {
		n += e.w
	}
	return n
}

func (b *pageBreaking) idealBreaks(start int) []int {
	same := func(x, y []colRange) bool {
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if x[i] != y[i] {
				return false
			}
		}
		return true
	}
	var pp, p []colRange
	cur := []colRange{{start, len(b.seq.els) - 1}}
	for i := 0; i < 1000; i++ {
		b.stop.Tick()
		pp, p = p, cur
		total := 0
		for _, c := range cur {
			total += b.colLength(c)
		}
		cur = b.initialBreaks(start, total/b.balance)
		if same(cur, p) || same(cur, pp) {
			break
		}
	}
	b.shiftBreaks(cur)
	res := []int{start}
	for i, c := range cur {
		if i < len(cur)-1 {
			res = append(res, c.to)
		}
	}
	return res
}

func (b *pageBreaking) initialBreaks(start, avg int) []colRange {
	var res []colRange
	els := b.seq.els
	colStart, total, ideal := start, 0, avg
	prevLen, prevIdx := 0, start
	prevBox := false
	col := 1
	for i := start; i < len(els); i++ {
		e := els[i]
		if !b.legal(i, prevBox) {
			if !e.isPenalty() {
				total += e.w
			}
			prevBox = e.isBox()
			continue
		}
		at, n := i-1, total
		if e.isPenalty() {
			at, n = i, total+e.w
		}
		if n > ideal && col < b.balance {
			if n-ideal > ideal-prevLen {
				at, total = prevIdx, prevLen
			} else {
				total = n
			}
			res = append(res, colRange{colStart, at})
			i = b.seq.firstBox(at)
			colStart = i
			i--
			col++
			ideal += avg
		} else {
			prevLen, prevIdx = n, at
			prevBox = false
		}
	}
	return append(res, colRange{colStart, len(els) - 1})
}

// shiftBreaks moves content to earlier columns that are shorter than later ones.
func (b *pageBreaking) shiftBreaks(cols []colRange) {
	const slack = 4000
	for changes := true; changes; {
		changes = false
		cur := cols[len(cols)-1]
		curLen := b.colLength(cur)
		for i := len(cols) - 1; i > 0; i-- {
			prev := cols[i-1]
			prevLen := b.colLength(prev)
			if prevLen < curLen {
				at := cur.from
				prevBox := true
				for at < cur.to && !b.legal(at, prevBox) {
					at++
					prevBox = b.seq.els[at].isBox()
				}
				if at < cur.to {
					if prevBox {
						at--
					}
					from := b.seq.firstBox(at)
					n := b.colLength(colRange{prev.from, at})
					if n <= slack+curLen && at != prev.to {
						prev = colRange{prev.from, at}
						cols[i-1], cols[i] = prev, colRange{from, cur.to}
						prevLen = n
						changes = true
					}
				}
			}
			curLen, cur = prevLen, prev
		}
	}
}
