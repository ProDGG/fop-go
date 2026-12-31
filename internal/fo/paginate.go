package fo

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ProDGG/fop-go/internal/font"
	"github.com/ProDGG/fop-go/internal/pdf"
)

type seqRun struct {
	e       *Engine
	ps      *Node
	masters map[string]*pageMaster
	seqs    map[string]*seqMaster
	statics map[string]*Node
	doc     *pdf.Document
	links   *[]pendingLink
	pageFmt string
	carry   map[string]*Node
	lastNum string

	nextInitial string // initial-page-number of the next page-sequence
	hasNext     bool
}

// initialPageNumber mirrors AbstractPageSequence.initPageNumber.
func initialPageNumber(v string, endPrev int) int {
	v = strings.TrimSpace(v)
	switch v {
	case "", "auto", "auto-odd", "auto-even":
		start := endPrev + 1
		if v == "auto-odd" && start%2 == 0 {
			start++
		} else if v == "auto-even" && start%2 != 0 {
			start++
		}
		return start
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return n
	}
	return 1
}

// Render lays out the FO tree and returns the PDF document.
func Render(root *Node, opts Options) (*pdf.Document, error) {
	if opts.Fonts == nil {
		opts.Fonts = font.NewManager()
	}
	if opts.Fonts.Warn == nil && opts.Warn != nil {
		opts.Fonts.Warn = opts.Warn
	}
	if opts.PxPerPt <= 0 {
		opts.PxPerPt = 1
	}
	e := &Engine{opts: opts, fonts: opts.Fonts, warned: map[string]bool{}, styles: map[*Node]*textStyle{}, links: map[*Node]*linkTarget{},
		images: map[string]*imageData{}, pxPt: opts.PxPerPt, kerning: !opts.NoKerning}
	e.checkText(root)
	var doc *pdf.Document
	for pass := 0; pass < 6; pass++ {
		e.ids = map[string]idInfo{}
		e.cited = false
		e.cites = map[string]bool{}
		var err error
		doc, err = e.renderOnce(root)
		if err != nil {
			return nil, err
		}
		if !e.cited {
			return doc, nil
		}
		if sameIDs(e.ids, e.prevIDs) {
			for id := range e.cites {
				if _, ok := e.ids[id]; !ok {
					e.warn("page-number-citation: ref-id %q not found", strings.TrimSuffix(id, "\x00last"))
				}
			}
			return doc, nil
		}
		e.prevIDs = e.ids
	}
	e.warn("page number references did not stabilise after several layout passes")
	return doc, nil
}

// checkText warns about text that is not shown (see blockOnly).
func (e *Engine) checkText(n *Node) {
	if n.lostText {
		e.warn("text directly in fo:%s is ignored: it has to be in a fo:block", n.Name)
	}
	for _, c := range n.Children {
		e.checkText(c)
	}
}

func sameIDs(a, b map[string]idInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w.pageNum != v.pageNum {
			return false
		}
	}
	return true
}

func (e *Engine) renderOnce(root *Node) (doc *pdf.Document, err error) {
	defer func() {
		if r := recover(); r != nil {
			pl, ok := r.(pageLimit)
			if !ok {
				panic(r) // reported as an internal error by the fop package
			}
			doc, err = nil, pl.err
		}
	}()
	masters, seqs, err := e.parseMasters(root)
	if err != nil {
		return nil, err
	}
	doc = pdf.NewDocument()
	doc.Compress = e.opts.Compress
	doc.Stop = e.opts.Stop
	var links []pendingLink
	endPrev := 0 // ending page number of the previous sequence (FOP: Root.endingPageNumberOfPreviousSequence)
	title := ""
	nseq := 0
	var seqNodes []*Node
	for _, c := range root.Children {
		if c.Name == "page-sequence" {
			seqNodes = append(seqNodes, c)
		}
	}
	for si, c := range seqNodes {
		nseq++
		sr := &seqRun{e: e, ps: c, masters: masters, seqs: seqs, doc: doc, links: &links,
			statics: map[string]*Node{}, carry: map[string]*Node{}}
		for _, sc := range c.FindAll("static-content") {
			sr.statics[sc.Props["flow-name"]] = sc
		}
		sr.pageFmt = c.Props["format"]
		if si+1 < len(seqNodes) {
			sr.nextInitial = strings.TrimSpace(seqNodes[si+1].Props["initial-page-number"])
			sr.hasNext = true
		}
		start := initialPageNumber(c.Props["initial-page-number"], endPrev)
		if title == "" {
			if t := c.Find("title"); t != nil {
				title = strings.Join(strings.Fields(t.TextContent()), " ")
			}
		}
		n, err := sr.run(start)
		if err != nil {
			return nil, err
		}
		endPrev = n - 1
	}
	if nseq == 0 {
		return nil, fmt.Errorf("fo: document contains no fo:page-sequence")
	}
	// resolve links
	for _, l := range links {
		t := l.target
		switch {
		case t.destID != "":
			if info, ok := e.ids[t.destID]; ok {
				l.page.AddDestLink(l.x, l.y, l.w, l.h, info.page, info.y)
			} else {
				e.warn("link destination %q not found", t.destID)
			}
		case t.uri != "":
			l.page.AddURILink(l.x, l.y, l.w, l.h, t.uri)
		}
	}
	// bookmarks
	var buildBM func(n *Node) []*pdf.Outline
	buildBM = func(n *Node) []*pdf.Outline {
		var out []*pdf.Outline
		for _, b := range n.FindAll("bookmark") {
			o := &pdf.Outline{Page: -1, Open: b.Props["starting-state"] != "hide"}
			if t := b.Find("bookmark-title"); t != nil {
				o.Title = strings.Join(strings.Fields(t.TextContent()), " ")
			}
			if info, ok := e.ids[b.Props["internal-destination"]]; ok {
				o.Page, o.Y = info.page, info.y
			}
			o.Children = buildBM(b)
			out = append(out, o)
		}
		return out
	}
	for _, bt := range root.FindAll("bookmark-tree") {
		doc.Outlines = append(doc.Outlines, buildBM(bt)...)
	}
	doc.Info.Title = firstNonEmpty(e.opts.Title, title)
	doc.Info.Author = e.opts.Author
	doc.Info.Subject = e.opts.Subject
	doc.Info.Keywords = e.opts.Keywords
	doc.Info.Creator = firstNonEmpty(e.opts.Creator, "fop-go")
	doc.Info.Producer = firstNonEmpty(e.opts.Producer, "fop-go (Go implementation of XSL-FO to PDF)")
	doc.Info.Created = time.Now()
	return doc, nil
}

func flowID(ps *Node) string {
	if f := ps.Find("flow"); f != nil {
		return f.Props["id"]
	}
	return ""
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

var errTooManyPages = errors.New("fo: too many pages (infinite pagination loop?)")

// run lays out the page-sequence and returns the number of the next page.
func (s *seqRun) run(startNum int) (next int, err error) {
	ps := s.ps
	ref := ps.Props["master-reference"]
	if ref == "" {
		return 0, fmt.Errorf("fo:page-sequence without master-reference")
	}
	picker := masterPicker{masters: s.masters}
	if sm, ok := s.seqs[ref]; ok {
		picker.sm = sm
	} else if pm, ok := s.masters[ref]; ok {
		picker.single = pm
	} else {
		return 0, fmt.Errorf("fo:page-sequence refers to unknown master %q", ref)
	}
	if ps.Find("flow") == nil {
		s.e.warn("fo:page-sequence has no fo:flow")
	}
	defer func() {
		if r := recover(); r != nil {
			le, ok := r.(layoutError)
			if !ok {
				panic(r)
			}
			err = le.err
		}
	}()
	b := s.layoutPages(startNum, picker, false)
	if b == nil { // there are more pages than page-position="only" allows
		b = s.layoutPages(startNum, picker, true)
	}
	s.lastNum = fmtPage(b.num, s.pageFmt)
	b.finishPage()
	for fpc := s.forcePageCount(); needsBlank(fpc, startNum, b.num) || (fpc != "no-force" && b.num < b.pp.lastNum); {
		b.newPage(true)
		b.finishPage()
	}
	for _, id := range []string{ps.Props["id"], flowID(ps)} {
		if id != "" {
			s.e.ids[id+"\x00last"] = idInfo{pageNum: s.lastNum}
		}
	}
	return b.num + 1, nil
}

func (s *seqRun) layoutPages(startNum int, picker masterPicker, skipOnly bool) (b *pageBreaker) {
	flow := s.ps.Find("flow")
	root := newBlock()
	root.kind, root.node = lkPlain, flow
	pp := &pageProvider{s: s, first: startNum, picker: picker, lastNum: -1, lastAt: -1, hasOnly: picker.uses("only"), skipOnly: skipOnly}
	b = &pageBreaker{s: s, pp: pp, num: startNum - 1, firstPart: true, fnm: map[*Node]*footnoteBody{}, flow: &flowGen{items: flowItems(flow), root: root}}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(onlyPageError); !ok {
				panic(r)
			}
			b = nil
		}
	}()
	b.newPage(false)
	b.run()
	return b
}

func (s *seqRun) renderPage(p *outPage, first bool) {
	pm, pnum := p.pm, p.num
	e := s.e
	if e.opts.MaxPages > 0 && len(s.doc.Pages) >= e.opts.MaxPages {
		panic(pageLimit{fmt.Errorf("%w: more than %d pages", pdf.ErrPageLimit, e.opts.MaxPages)})
	}
	e.opts.Stop.Check()
	pg := s.doc.NewPage(pm.w, pm.h)
	pageIdx := len(s.doc.Pages) - 1
	rc := &renderCtx{e: e, doc: s.doc, pg: pg, pageIdx: pageIdx, pageNum: fmtPage(pnum, s.pageFmt),
		pageW: pm.w, pageH: pm.h, links: s.links}
	if first {
		if id := s.ps.Props["id"]; id != "" {
			e.ids[id] = idInfo{page: pageIdx, pageNum: rc.pageNum, y: pm.h}
		}
	}
	br := pm.bodyRect()
	if pm.body.bg.A > 0 {
		rc.fillRect(br.x, br.y, br.w, br.h, pm.body.bg)
	}
	regions := []struct {
		r    *regionDef
		kind string
	}{{pm.before, "before"}, {pm.after, "after"}, {pm.start, "start"}, {pm.end, "end"}}
	for _, rg := range regions {
		if rg.r != nil && rg.r.bg.A > 0 {
			rr := pm.regionRect(rg.r, rg.kind)
			rc.fillRect(rr.x, rr.y, rr.w, rr.h, rg.r.bg)
		}
	}
	rc.region = br
	for _, sp := range p.spans {
		for i, fl := range sp.flows {
			for _, k := range fl {
				k.it.render(rc, br.x+pt(i*(sp.colW+sp.gap))+k.dx, br.y+pt(sp.top)+k.dy)
			}
		}
	}
	p.renderFootnotes(rc, br)
	// static content
	for _, rg := range regions {
		if rg.r == nil {
			continue
		}
		sc := s.statics[rg.r.name]
		if sc == nil {
			continue
		}
		rr := pm.regionRect(rg.r, rg.kind)
		lc := &lctx{e: e, refW: rr.w, refH: rr.h, pctH: rr.h, pageNum: pnum, pageFmt: s.pageFmt, markers: rc.markers, carry: s.carry}
		b := lc.plainBlock(sc)
		b.displayAlign = rg.r.displayAlign
		rc.region = rr
		kids, _ := stack(b.contain(mpt(rr.h), false).areas(), 0)
		for _, k := range kids {
			k.it.render(rc, rr.x+k.dx, rr.y+k.dy)
		}
	}
	for _, m := range rc.markers {
		s.carry[m.class] = m.node
	}
}

// forcePageCount resolves force-page-count="auto".
func (s *seqRun) forcePageCount() string {
	fpc := strings.TrimSpace(s.ps.Props["force-page-count"])
	if fpc == "" {
		fpc = "auto"
	}
	if fpc == "auto" && s.hasNext {
		switch ni := s.nextInitial; ni {
		case "", "auto":
			fpc = "no-force"
		case "auto-odd":
			fpc = "end-on-even"
		case "auto-even":
			fpc = "end-on-odd"
		default:
			n, err := strconv.Atoi(ni)
			if err != nil || n <= 0 {
				n = 1
			}
			if n%2 == 0 {
				fpc = "end-on-odd"
			} else {
				fpc = "end-on-even"
			}
		}
	}
	return fpc
}

// needsBlank reports whether a blank page has to follow page number last.
func needsBlank(forcePageCount string, first, last int) bool {
	n := last - first + 1
	switch forcePageCount {
	case "even":
		return n%2 != 0
	case "odd":
		return n%2 == 0
	case "end-on-even":
		return last%2 != 0
	case "end-on-odd":
		return last%2 == 0
	case "doubly-even":
		return n%4 != 0
	case "end-on-doubly-even":
		return last%4 != 0
	case "doubly-odd":
		return n%4 != 3
	case "end-on-doubly-odd":
		return last%4 != 3
	}
	return false
}

// pageLimit carries ErrPageLimit out of the page loop.
type pageLimit struct{ err error }
