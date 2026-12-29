package fo

import (
	"math"
	"strconv"
	"strings"
)

// Block-progression element lists, ported from Apache FOP's layout managers:
// KnuthBox/Glue/Penalty, the unresolved SpaceElement, BorderElement,
// PaddingElement and BreakElement, Keep, and the SpaceResolver that turns the
// latter into the former. Lengths are integer millipoints, as in FOP.

type ekind uint8

const (
	eBox ekind = iota
	eGlue
	ePen
	eSpace
	eBorder
	ePadding
	eBreak
)

// break classes, by priority
const (
	clsAuto = iota
	clsLine
	clsColumn
	clsPage
	clsEven
	clsOdd
	clsAny   // start of a new sequence anywhere
	clsAll   // start of a span="all" area
	clsNone  // end of it
	clsUnset // the penalty at the end of a sequence
)

func compareBreaks(a, b int) int {
	pri := func(c int) int {
		switch c {
		case clsColumn:
			return 1
		case clsPage:
			return 2
		case clsEven, clsOdd:
			return 3
		}
		return 0
	}
	if pri(a) < pri(b) {
		return b
	}
	return a
}

// mom is FOP's MinOptMax.
type mom struct{ min, opt, max int }

func fixedMom(v int) mom     { return mom{v, v, v} }
func (m mom) plus(o mom) mom { return mom{m.min + o.min, m.opt + o.opt, m.max + o.max} }
func (m mom) nonZero() bool  { return m.min != 0 || m.max != 0 }
func (m mom) stretch() int   { return m.max - m.opt }
func (m mom) shrink() int    { return m.opt - m.min }
func (m *mom) eff(r float64) int {
	if m == nil {
		return 0
	}
	if r > 0 {
		return m.opt + int(r*float64(m.stretch()))
	}
	return m.opt + int(r*float64(m.shrink()))
}

// pos tells which layout object an element belongs to (FOP: Position).
type pos struct {
	lm    child
	inner *pos
	idx   int // order of the positions of one layout object; 0 = not numbered

	line *lineBox  // a line
	res  *resolver // resolved spaces around a break (brk) or without one
	brk  bool

	step *listStep     // list item
	tc   *tablePos     // table rows
	hf   *tableHF      // table header or footer
	hfp  *tableHFBreak // break inside a table body
}

type elem struct {
	kind   ekind
	w      int // box, glue; penalty: width added when the break is taken
	st, sh int
	pen    int
	cls    int
	pos    *pos
	aux    bool

	fns     []*footnoteBody // footnotes cited in the box
	fnLists [][]*elem       // their elements

	filler     bool // added to reach an explicit height of a table cell
	contentLen int  // width of the penalty a filler replaces

	// unresolved elements
	len         mom
	cond        bool // conditionality="discard"
	first, last bool
	after       bool // belongs to the after edge
	force       bool
	prec        int
	own         *block
	bm, am      []*elem // borders and padding repeated after/before the break
}

func (e *elem) isBox() bool      { return e.kind == eBox }
func (e *elem) isGlue() bool     { return e.kind == eGlue }
func (e *elem) isPenalty() bool  { return e.kind == ePen }
func (e *elem) unresolved() bool { return e.kind >= eSpace }
func (e *elem) forced() bool     { return (e.kind == ePen || e.kind == eBreak) && e.pen <= -kInfinite }
func (e *elem) lm() child {
	if e.pos == nil {
		return nil
	}
	return e.pos.lm
}

func contentLength(l []*elem) int {
	n := 0
	for _, e := range l {
		if e.kind == eBox || e.kind == eGlue {
			n += e.w
		}
	}
	return n
}

func endsWithForced(l []*elem) bool   { return len(l) == 0 || l[len(l)-1].forced() }
func startsWithForced(l []*elem) bool { return len(l) > 0 && l[0].forced() }

// previousBreak is ElementListUtils.determinePreviousBreak.
func previousBreak(l []*elem, start int) int {
	i := start - 1
	for ; i >= 0; i-- {
		if l[i].isPenalty() && l[i].pen < kInfinite {
			break
		}
	}
	return i
}

// ---------- keeps ----------

// keepv is FOP's Keep.
type keepv struct {
	strength int // 0 auto, MaxInt always
	cls      int
}

var keepAuto = keepv{}

func (k keepv) auto() bool { return k.strength == 0 }

func (k keepv) penalty() int {
	switch k.strength {
	case 0:
		return 0
	case math.MaxInt:
		return kInfinite
	}
	return kInfinite - 1
}

func (k keepv) cmp(o keepv) keepv {
	if k.strength == math.MaxInt && k.strength > o.strength {
		return k
	}
	if o.strength == math.MaxInt && o.strength > k.strength {
		return o
	}
	pri := func(c int) int {
		switch c {
		case clsLine:
			return 0
		case clsColumn:
			return 1
		case clsPage:
			return 2
		}
		return 3
	}
	pk, po := pri(k.cls), pri(o.cls)
	if pk == po {
		if k.strength >= o.strength {
			return k
		}
		return o
	}
	if pk < po {
		return k
	}
	return o
}

// keepOf reads a keep property with its components.
func keepOf(n *Node, name string) keepv {
	subs := []struct {
		sub string
		cls int
	}{{".within-page", clsPage}, {".within-column", clsColumn}, {".within-line", clsLine}}
	if inherited[name] {
		// the nearest object with any of the components decides
	up:
		for ; n != nil; n = n.Parent {
			if v, ok := n.Props[name]; ok && v != "inherit" {
				break
			}
			for _, c := range subs {
				if _, ok := n.Props[name+c.sub]; ok {
					break up
				}
			}
		}
	}
	if n == nil {
		return keepAuto
	}
	k := keepAuto
	for _, c := range subs {
		v := strings.TrimSpace(n.Props[name+c.sub])
		if v == "" {
			v = strings.TrimSpace(n.Props[name])
		}
		switch v {
		case "", "auto":
			continue
		case "always":
			k = keepv{math.MaxInt, c.cls}
		default:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				k = keepv{int(f), c.cls}
				if k.strength == 0 {
					k.strength = -1 // a number is not auto, whatever its value
				}
			}
		}
	}
	return k
}

// keepsLine reports whether keep-together.within-line="always" is in effect: no
// line break inside the text.
func keepsLine(n *Node) bool {
	const name = "keep-together"
	for ; n != nil; n = n.Parent {
		v, ok := n.Props[name+".within-line"]
		if !ok {
			v, ok = n.Props[name]
		}
		if ok && v != "inherit" {
			return strings.TrimSpace(v) == "always"
		}
		for _, c := range []string{".within-page", ".within-column"} {
			if _, ok := n.Props[name+c]; ok {
				return false
			}
		}
	}
	return false
}

// ---------- space resolution ----------

type resolver struct {
	first, second, none    []*elem
	firstL, secondL, noneL []*mom
}

func lensOf(l []*elem) []*mom {
	res := make([]*mom, len(l))
	for i, e := range l {
		m := e.len
		res[i] = &m
	}
	return res
}

func newResolver(first []*elem, brk *elem, second []*elem, isFirst, isLast bool) *resolver {
	r := &resolver{}
	r.none = append(append([]*elem{}, first...), second...)
	r.noneL = lensOf(r.none)
	r.first, r.second = append([]*elem{}, first...), append([]*elem{}, second...)
	if brk != nil {
		r.first = append(append([]*elem{}, brk.am...), first...)
		r.second = append(append([]*elem{}, brk.bm...), second...)
	}
	r.firstL, r.secondL = lensOf(r.first), lensOf(r.second)
	if brk != nil {
		discardAtBreak(r.first, r.firstL, true)
		resolveSpaces(r.first, r.firstL)
		discardAtBreak(r.second, r.secondL, false)
		resolveSpaces(r.second, r.secondL)
		resolveSpaces(r.none, r.noneL)
		return r
	}
	if isFirst {
		discardAtBreak(r.second, r.secondL, false)
	}
	if isLast {
		discardAtBreak(r.first, r.firstL, true)
	}
	if len(r.first) > 0 {
		r.first, r.second = r.second, r.first
		r.firstL, r.secondL = r.secondL, r.firstL
	}
	resolveSpaces(r.second, r.secondL)
	return r
}

// discardAtBreak drops conditional borders and padding, and (rule 1 of XSL 1.1
// section 4.3.1) the conditional spaces next to a break.
func discardAtBreak(l []*elem, lens []*mom, reverse bool) {
	at := func(i int) int {
		if reverse {
			return len(l) - 1 - i
		}
		return i
	}
	for i, e := range l {
		if (e.kind == eBorder || e.kind == ePadding) && e.cond && !e.first && !e.last {
			lens[i] = nil
		}
	}
	for i := range l {
		k := at(i)
		if lens[k] == nil {
			continue
		}
		if l[k].kind != eSpace || !l[k].cond {
			break
		}
		lens[k] = nil
	}
}

// resolveSpaces applies rules 2 and 3 to every run of adjacent spaces.
func resolveSpaces(l []*elem, lens []*mom) {
	for i := 0; i < len(l); i++ {
		start := i
		for i < len(l) && l[i].kind == eSpace {
			i++
		}
		if i > start {
			resolveRun(l[start:i], lens[start:i])
		}
	}
}

func resolveRun(l []*elem, lens []*mom) {
	forcing := false
	n := 0
	for i, e := range l {
		if lens[i] != nil {
			n++
			forcing = forcing || e.force
		}
	}
	if n == 0 {
		return
	}
	if forcing {
		for i, e := range l {
			if !e.force {
				lens[i] = nil
			}
		}
		return
	}
	hp := math.MinInt
	for i, e := range l {
		if lens[i] != nil {
			hp = max(hp, e.prec)
		}
	}
	n = 0
	opt := math.MinInt
	for i, e := range l {
		if lens[i] == nil {
			continue
		}
		if e.prec != hp {
			lens[i] = nil
			continue
		}
		opt = max(opt, e.len.opt)
		n++
	}
	if n <= 1 {
		return
	}
	n = 0
	for i, e := range l {
		if lens[i] == nil {
			continue
		}
		if e.len.opt < opt {
			lens[i] = nil
		} else {
			n++
		}
	}
	if n <= 1 {
		return
	}
	lo, hi := math.MinInt, math.MaxInt
	for i, e := range l {
		if lens[i] == nil {
			continue
		}
		lo, hi = max(lo, e.len.min), min(hi, e.len.max)
		if n > 1 {
			lens[i] = nil
			n--
		} else {
			lens[i] = &mom{lo, lens[i].opt, hi}
		}
	}
}

func sumLens(l []*mom) mom {
	var s mom
	for _, m := range l {
		if m != nil {
			s = s.plus(*m)
		}
	}
	return s
}

func infPenalty() *elem { return &elem{kind: ePen, pen: kInfinite, aux: true} }
func momGlue(m mom) *elem {
	return &elem{kind: eGlue, w: m.opt, st: m.stretch(), sh: m.shrink(), aux: true}
}

func (r *resolver) generate(out []*elem, brk *elem, isLast bool) []*elem {
	before, after := sumLens(r.firstL), sumLens(r.secondL)
	var p *pos
	if brk != nil {
		if before.nonZero() {
			out = append(out, infPenalty(), momGlue(before))
			if brk.forced() {
				out = append(out, &elem{kind: eBox, aux: true})
			}
		}
		orig := brk.pos
		for orig != nil && orig.inner != nil {
			orig = orig.inner
		}
		out = append(out, &elem{kind: ePen, w: brk.w, pen: brk.pen, cls: brk.cls,
			pos: &pos{inner: orig, res: r, brk: true}})
		if brk.pen <= -kInfinite {
			return out
		}
		none := sumLens(r.noneL)
		both := before.plus(after)
		w, st, sh := none.opt-both.opt, none.stretch()-both.stretch(), none.shrink()-both.shrink()
		if w != 0 || st != 0 || sh != 0 {
			out = append(out, &elem{kind: eGlue, w: w, st: st, sh: sh, aux: true})
		}
	} else {
		p = &pos{res: r}
	}
	if after.nonZero() || p != nil {
		out = append(out, &elem{kind: eBox, pos: p, aux: true})
	}
	if after.nonZero() {
		out = append(out, infPenalty(), momGlue(after))
		if isLast {
			out = append(out, &elem{kind: eBox, aux: true})
		}
	}
	return out
}

// resolveElements replaces the unresolved elements of a complete list.
func resolveElements(in []*elem) []*elem {
	out := make([]*elem, 0, len(in)+8)
	first := true
	for i := 0; i < len(in); {
		if !in[i].unresolved() {
			out = append(out, in[i])
			first = false
			i++
			continue
		}
		var brk *elem
		var a, b []*elem
		for ; i < len(in) && in[i].unresolved(); i++ {
			if in[i].kind == eBreak {
				if brk != nil {
					break
				}
				brk = in[i]
			} else if brk == nil {
				a = append(a, in[i])
			} else {
				b = append(b, in[i])
			}
		}
		last := i >= len(in)
		if brk == nil && !last {
			a, b = b, a
		}
		out = newResolver(a, brk, b, first, last).generate(out, brk, last)
		first = false
	}
	return out
}

func notify(l []*elem, lens []*mom) {
	for i, e := range l {
		e.own.notifyLen(e, lens[i])
	}
}

// notifyConditionals tells the layout objects which spaces, borders and padding
// are in effect between two breaks (SpaceResolver.performConditionalsNotification).
func notifyConditionals(l []*elem, start, end, prevBreak int) {
	var before, after *pos
	if prevBreak > 0 && l[prevBreak].isPenalty() {
		if p := l[prevBreak].pos; p != nil && p.brk {
			before = p
			notify(p.res.second, p.res.secondL)
		}
	}
	if end > -1 && l[end].isPenalty() {
		if p := l[end].pos; p != nil && p.brk {
			after = p
			notify(p.res.first, p.res.firstL)
		}
	}
	for i := start; i <= end; i++ {
		p := l[i].pos
		if p == nil || p.res == nil {
			continue
		}
		if !p.brk {
			notify(p.res.second, p.res.secondL)
		} else if p != before && p != after {
			notify(p.res.none, p.res.noneL)
		}
	}
}
