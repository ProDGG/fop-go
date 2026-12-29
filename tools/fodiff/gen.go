package main

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
)

// node is an element or (tag == "") a text of a generated document.
type node struct {
	tag   string
	attrs []string // name="value"
	text  string
	kids  []*node
}

type document struct {
	masters *node // fo:layout-master-set
	seqs    []*node
}

const foNS = `xmlns:fo="http://www.w3.org/1999/XSL/Format"`

func (d *document) String() string {
	var sb strings.Builder
	sb.WriteString("<fo:root " + foNS + ">\n")
	d.masters.write(&sb)
	for _, s := range d.seqs {
		sb.WriteString("\n")
		s.write(&sb)
	}
	sb.WriteString("\n</fo:root>\n")
	return sb.String()
}

func (n *node) write(sb *strings.Builder) {
	if n.tag == "" {
		sb.WriteString(n.text)
		return
	}
	sb.WriteString("<fo:" + n.tag)
	for _, a := range n.attrs {
		sb.WriteString(" " + a)
	}
	if len(n.kids) == 0 {
		sb.WriteString("/>")
		return
	}
	sb.WriteString(">")
	for _, k := range n.kids {
		k.write(sb)
	}
	sb.WriteString("</fo:" + n.tag + ">")
}

// reductions lists simplifications. Each call applies one and returns how to
// take it back, or nil when it no longer applies. Documents FOP refuses are
// taken back by the caller.
func (d *document) reductions() []func() func() {
	var res []func() func()
	var walk func(n *node)
	walk = func(n *node) {
		for _, k := range append([]*node{}, n.kids...) {
			replace := func(with []*node) func() {
				old := n.kids
				for i := range old {
					if old[i] == k {
						n.kids = append(append(append([]*node{}, old[:i]...), with...), old[i+1:]...)
						return func() { n.kids = old }
					}
				}
				return nil
			}
			res = append(res, func() func() { return replace(nil) })
			if k.tag == "" {
				for _, keep := range []func(w []string) []string{
					func(w []string) []string { return w[:len(w)/2] }, func(w []string) []string { return w[1:] },
				} {
					res = append(res, func() func() {
						old := k.text
						w := strings.Fields(old)
						if len(w) < 2 {
							return nil
						}
						k.text = strings.Join(keep(w), " ")
						return func() { k.text = old }
					})
				}
			} else if len(k.kids) > 0 && mayUnwrap(n, k) {
				res = append(res, func() func() { return replace(k.kids) })
			}
			walk(k)
		}
		for _, s := range append([]string{}, n.attrs...) {
			if strings.HasPrefix(s, "font-family") {
				continue // the default fonts are another subject
			}
			res = append(res, func() func() {
				old := n.attrs
				for i := range old {
					if old[i] == s {
						n.attrs = append(append([]string{}, old[:i]...), old[i+1:]...)
						return func() { n.attrs = old }
					}
				}
				return nil
			})
		}
	}
	for _, s := range append([]*node{}, d.seqs...) {
		res = append(res, func() func() {
			old := d.seqs
			if len(old) < 2 {
				return nil
			}
			for i := range old {
				if old[i] == s {
					d.seqs = append(append([]*node{}, old[:i]...), old[i+1:]...)
					return func() { d.seqs = old }
				}
			}
			return nil
		})
		walk(s)
	}
	walk(d.masters)
	return res
}

type generator struct {
	*rand.Rand
	on    map[string]bool
	left  int // nodes that may still be created
	inFn  bool
	count int
}

var features = []string{"align", "border", "break", "columns", "container", "footnote", "image", "indent", "inline", "keep", "leader",
	"list", "masters", "space", "static", "stretch", "table", "tableborder", "text"}

func newGenerator(seed int64, only string) *generator {
	g := &generator{Rand: rand.New(rand.NewSource(seed)), on: map[string]bool{}}
	g.left = 3 + g.Intn(16)
	if only != "" {
		for _, f := range strings.Split(only, ",") {
			g.on[f] = true
		}
		return g
	}
	for _, f := range features {
		g.on[f] = g.Intn(100) < 35
	}
	return g
}

func featureNames() []string { l := append([]string{}, features...); sort.Strings(l); return l }

func (g *generator) pick(l ...string) string { return l[g.Intn(len(l))] }
func (g *generator) p(pct int) bool          { return g.Intn(100) < pct }

func attr(name string, format string, a ...any) string {
	return fmt.Sprintf(`%s="%s"`, name, fmt.Sprintf(format, a...))
}

func (n *node) set(name, format string, a ...any) {
	n.attrs = append(n.attrs, attr(name, format, a...))
}

func (g *generator) length(max int) string {
	switch g.Intn(5) {
	case 0:
		return fmt.Sprintf("%dmm", 1+g.Intn(max/3+1))
	case 1:
		return fmt.Sprintf("%.1fpt", float64(g.Intn(max*10))/10)
	}
	return fmt.Sprintf("%dpt", g.Intn(max+1))
}

func (g *generator) color() string { return g.pick("red", "#0a0", "blue", "silver", "black") }

func (g *generator) document() *document {
	d := &document{masters: &node{tag: "layout-master-set"}}
	master := func(name string) *node {
		m := &node{tag: "simple-page-master"}
		m.set("master-name", "%s", name)
		w, h := 200+g.Intn(250), 120+g.Intn(240)
		m.set("page-width", "%dpt", w)
		m.set("page-height", "%dpt", h)
		m.set("margin", "%dpt", 10+g.Intn(15))
		b := &node{tag: "region-body"}
		if g.on["static"] {
			b.set("margin-top", "20pt")
			b.set("margin-bottom", "20pt")
		}
		if g.on["columns"] {
			b.set("column-count", "%d", 2+g.Intn(2))
			if g.p(50) {
				b.set("column-gap", "%dpt", 5+g.Intn(15))
			}
		}
		m.kids = append(m.kids, b)
		if g.on["static"] {
			for _, r := range []string{"region-before", "region-after"} {
				n := &node{tag: r}
				n.set("extent", "15pt")
				if g.p(30) {
					n.set("display-align", "%s", g.pick("before", "center", "after"))
				}
				m.kids = append(m.kids, n)
			}
		}
		return m
	}
	name := "p"
	if g.on["masters"] {
		d.masters.kids = append(d.masters.kids, master("a"), master("b"))
		sm := &node{tag: "page-sequence-master"}
		sm.set("master-name", "p")
		alt := &node{tag: "repeatable-page-master-alternatives"}
		c1 := &node{tag: "conditional-page-master-reference", attrs: []string{`master-reference="a"`, g.pick(`page-position="first"`, `odd-or-even="odd"`, `page-position="last"`)}}
		c2 := &node{tag: "conditional-page-master-reference", attrs: []string{`master-reference="b"`}}
		alt.kids = []*node{c1, c2}
		sm.kids = []*node{alt}
		d.masters.kids = append(d.masters.kids, sm)
	} else {
		d.masters.kids = append(d.masters.kids, master("p"))
	}
	for i := 0; i < 1+g.Intn(5)/4; i++ {
		s := &node{tag: "page-sequence"}
		s.set("master-reference", "%s", name)
		s.set("font-family", "Liberation Sans")
		s.set("font-size", "%spt", g.pick("8", "10", "10", "12"))
		if g.on["static"] {
			for _, r := range []string{"xsl-region-before", "xsl-region-after"} {
				b := &node{tag: "block", kids: []*node{{text: g.pick("Page ", "стр. ", "")}, {tag: "page-number"}}}
				b.set("text-align", "%s", g.pick("start", "center", "end"))
				s.kids = append(s.kids, &node{tag: "static-content", attrs: []string{attr("flow-name", "%s", r)}, kids: []*node{b}})
			}
		}
		if g.on["footnote"] && g.p(60) {
			b := &node{tag: "block", kids: []*node{{tag: "leader", attrs: []string{`leader-pattern="rule"`, `leader-length="50%"`}}}}
			if g.p(40) {
				b = &node{tag: "block", attrs: []string{`border-top="0.5pt solid black"`}}
			}
			if g.p(50) {
				b.set(g.pick("space-before", "space-after"), "%dpt", 1+g.Intn(6))
			}
			s.kids = append(s.kids, &node{tag: "static-content", attrs: []string{`flow-name="xsl-footnote-separator"`}, kids: []*node{b}})
		}
		flow := &node{tag: "flow", attrs: []string{`flow-name="xsl-region-body"`}}
		if g.p(20) {
			flow.set("text-align", "%s", g.pick("justify", "center", "end"))
		}
		if i > 0 {
			g.left = 3 + g.Intn(8)
		}
		for g.left > 0 {
			flow.kids = append(flow.kids, g.block(0))
		}
		s.kids = append(s.kids, flow)
		d.seqs = append(d.seqs, s)
	}
	return d
}

var vocabulary = strings.Fields("the quick brown fox jumps over a lazy dog Договор поставки № 123/45-А от 01.02.2024 г. сумма 1 234,56 тенге well-known co-operation (скобки) \"кавычки\" very-long-hyphenated-word abcdefghijklmnopqrst x lorem ipsum dolor sit amet")

func (g *generator) words(max int) *node {
	n := 1 + g.Intn(max)
	var l []string
	for i := 0; i < n; i++ {
		l = append(l, vocabulary[g.Intn(len(vocabulary))])
	}
	return &node{text: strings.Join(l, " ")}
}

// common adds properties that apply to every block-level object.
func (g *generator) common(n *node) {
	if g.on["space"] {
		for _, s := range []string{"space-before", "space-after"} {
			if g.p(35) {
				if g.on["stretch"] && g.p(50) {
					o := 4 + g.Intn(10)
					n.set(s+".minimum", "%dpt", o-g.Intn(5))
					n.set(s+".optimum", "%dpt", o)
					n.set(s+".maximum", "%dpt", o+g.Intn(12))
				} else {
					n.set(s, "%s", g.length(20))
				}
				if g.p(20) {
					n.set(s+".conditionality", "retain")
				}
				if g.p(15) {
					n.set(s+".precedence", "%s", g.pick("force", "1", "2"))
				}
			}
		}
	}
	if g.on["keep"] {
		if g.p(15) {
			n.set("keep-with-next"+g.pick("", ".within-page", ".within-column"), "%s", g.pick("always", "always", "5"))
		}
		if g.p(10) {
			n.set("keep-with-previous"+g.pick("", ".within-page", ".within-column"), "always")
		}
		if g.p(20) {
			n.set("keep-together"+g.pick("", ".within-page", ".within-column"), "%s", g.pick("always", "always", "3"))
		}
	}
	if g.on["break"] && !g.inFn {
		if g.p(8) {
			n.set("break-before", "%s", g.pick("page", "page", "column", "odd-page", "even-page"))
		}
		if g.p(8) {
			n.set("break-after", "%s", g.pick("page", "page", "column", "odd-page", "even-page"))
		}
	}
}

func (g *generator) box(n *node) {
	if g.on["border"] {
		if g.p(35) {
			side := g.pick("border", "border-before", "border-after", "border-start")
			style := g.pick("solid", "solid", "dashed", "double")
			w := g.pick("0.5pt", "1pt", "3pt")
			if side == "border" {
				n.set(side, "%s %s %s", w, style, g.color())
			} else {
				n.set(side+"-style", "%s", style)
				n.set(side+"-width", "%s", w)
				n.set(side+"-color", "%s", g.color())
				if g.p(20) {
					n.set(side+"-width.conditionality", "retain")
				}
			}
		}
		if g.p(35) {
			n.set(g.pick("padding", "padding-before", "padding-after", "padding-start"), "%s", g.length(10))
		}
		if g.p(20) {
			n.set("background-color", "%s", g.color())
		}
	}
	if g.on["indent"] {
		if g.p(25) {
			n.set(g.pick("start-indent", "end-indent", "margin-left", "margin-right", "margin"), "%s", g.length(20))
		}
	}
}

func (g *generator) blockText(n *node) {
	if g.on["align"] && g.p(40) {
		n.set("text-align", "%s", g.pick("justify", "justify", "center", "end", "start"))
		if g.p(20) {
			n.set("text-align-last", "%s", g.pick("justify", "center", "end"))
		}
	}
	if g.on["text"] {
		if g.p(25) {
			n.set("font-size", "%s", g.pick("7pt", "14pt", "120%", "1.5em", "smaller"))
		}
		if g.p(20) {
			n.set("line-height", "%s", g.pick("1", "1.5", "14pt", "120%", "normal"))
		}
		if g.p(15) {
			n.set("text-indent", "%s", g.pick("10pt", "1em", "-5pt"))
		}
		if g.p(15) {
			n.set(g.pick("orphans", "widows"), "%d", 1+g.Intn(4))
		}
		if g.p(10) {
			n.set("line-stacking-strategy", "%s", g.pick("font-height", "max-height", "line-height"))
		}
		if g.p(8) {
			n.set("white-space-collapse", "false")
		}
		if g.p(8) {
			n.set("linefeed-treatment", "%s", g.pick("preserve", "ignore"))
		}
		if g.p(8) {
			n.set("wrap-option", "no-wrap")
		}
	}
}

func (g *generator) block(depth int) *node {
	g.left--
	if depth < 4 {
		switch k := g.Intn(10); {
		case g.on["table"] && k < 3:
			return g.table(depth)
		case g.on["list"] && k == 3:
			return g.list(depth)
		case g.on["container"] && k == 4:
			return g.container(depth)
		}
	}
	n := &node{tag: "block"}
	g.common(n)
	g.box(n)
	g.blockText(n)
	if g.p(25) && depth < 4 && g.left > 0 {
		if g.p(40) {
			g.inlines(n, 12)
		}
		for i := 1 + g.Intn(3); i > 0 && g.left > 0; i-- {
			n.kids = append(n.kids, g.block(depth+1))
		}
		if g.p(40) {
			g.inlines(n, 12)
		}
		return n
	}
	max := 40
	if g.p(15) {
		max = 120
	}
	g.inlines(n, max)
	return n
}

const pngData = "iVBORw0KGgoAAAANSUhEUgAAAAoAAAAFCAIAAADzBuo/AAAAXElEQVR4nBXMQRUAIRRCUWpYgxrWoIY1qPFrvBo2mZEl94AklrDYIuKIihGIKySzjM02McfUjMFc/xxWcNgh4YSGCYSbn8sqLruknNIyhXL7M6z3xH4DzusZXi58flNQknUkoXgAAAAASUVORK5CYII="

func (g *generator) inlines(n *node, max int) {
	n.kids = append(n.kids, g.words(max))
	for i := g.Intn(3); i > 0; i-- {
		sep := " "
		if g.p(20) {
			sep = ""
		}
		var k *node
		switch r := g.Intn(10); {
		case g.on["footnote"] && !g.inFn && r < 5:
			k = g.footnote()
		case g.on["image"] && r == 5:
			k = &node{tag: "external-graphic", attrs: []string{`src="url(data:image/png;base64,` + pngData + `)"`}}
			if g.p(60) {
				k.set(g.pick("content-width", "content-height", "width", "height"), "%dpt", 5+g.Intn(40))
			}
			if g.p(30) {
				k.set("vertical-align", "%s", g.pick("middle", "top", "bottom", "text-top", "text-bottom"))
			}
		case g.on["leader"] && r == 6:
			k = &node{tag: "leader"}
			k.set("leader-pattern", "%s", g.pick("dots", "rule", "space"))
			if g.p(50) {
				k.set("leader-length", "%s", g.pick("30pt", "20%", "2cm"))
			}
		case g.on["inline"] && r > 6:
			k = &node{tag: "inline", kids: []*node{g.words(6)}}
			k.attrs = append(k.attrs, g.pick(`font-weight="bold"`, `font-style="italic"`, `font-size="120%"`, `font-size="6pt"`, `baseline-shift="super"`,
				`baseline-shift="sub"`, `text-decoration="underline"`, `color="red"`, `background-color="silver"`, `border="0.5pt solid red"`, `padding="2pt"`,
				`letter-spacing="1pt"`, `word-spacing="3pt"`, `text-transform="uppercase"`, `vertical-align="top"`, `font-family="Liberation Serif"`, `line-height="20pt"`,
				`keep-together.within-line="always"`, `space-start="5pt"`))
		default:
			continue
		}
		w := g.words(max)
		w.text = sep + w.text
		n.kids = append(n.kids, &node{text: " "}, k, w)
	}
}

func (g *generator) footnote() *node {
	g.count++
	in := &node{tag: "inline", kids: []*node{{text: fmt.Sprint(g.count)}}}
	if g.p(50) {
		in.attrs = append(in.attrs, `baseline-shift="super"`, `font-size="6pt"`)
	}
	body := &node{tag: "footnote-body"}
	if g.p(50) {
		body.set("font-size", "7pt")
	}
	g.inFn = true
	for i := 1 + g.Intn(6)/4; i > 0; i-- {
		b := &node{tag: "block"}
		if g.p(40) {
			g.common(b)
		}
		if g.p(30) {
			g.box(b)
		}
		b.kids = append(b.kids, &node{text: fmt.Sprintf("%d) ", g.count)}, g.words(30))
		body.kids = append(body.kids, b)
	}
	g.inFn = false
	return &node{tag: "footnote", kids: []*node{in, body}}
}

func (g *generator) list(depth int) *node {
	n := &node{tag: "list-block"}
	g.common(n)
	g.box(n)
	if g.p(60) {
		n.set("provisional-distance-between-starts", "%dpt", 15+g.Intn(25))
	}
	if g.p(40) {
		n.set("provisional-label-separation", "%dpt", 2+g.Intn(6))
	}
	for i := 1 + g.Intn(4); i > 0; i-- {
		g.left--
		it := &node{tag: "list-item"}
		g.common(it)
		if g.p(15) {
			g.box(it)
		}
		label := &node{tag: "list-item-label", attrs: []string{`end-indent="label-end()"`}, kids: []*node{{tag: "block", kids: []*node{{text: g.pick("•", "1.", "a)", "–")}}}}}
		body := &node{tag: "list-item-body", attrs: []string{`start-indent="body-start()"`}}
		for k := 1 + g.Intn(5)/4; k > 0; k-- {
			body.kids = append(body.kids, g.block(depth+1))
		}
		it.kids = []*node{label, body}
		n.kids = append(n.kids, it)
	}
	return n
}

func (g *generator) container(depth int) *node {
	n := &node{tag: "block-container"}
	g.common(n)
	g.box(n)
	if g.p(40) {
		n.set(g.pick("height", "block-progression-dimension", "width", "inline-progression-dimension"), "%s", g.pick("30pt", "60pt", "90pt", "80%"))
	}
	if g.p(15) {
		n.set("overflow", "hidden")
	}
	if g.p(20) {
		n.set("display-align", "%s", g.pick("center", "after"))
	}
	for i := 1 + g.Intn(2); i > 0; i-- {
		n.kids = append(n.kids, g.block(depth+1))
	}
	return n
}

func (g *generator) table(depth int) *node {
	t := &node{tag: "table"}
	g.common(t)
	t.set("table-layout", "fixed")
	t.set("width", "%s", g.pick("100%", "100%", "80%", "150pt"))
	collapse := g.p(50)
	if !collapse {
		t.set("border-collapse", "separate")
		if g.p(40) {
			t.set("border-spacing", "%dpt", 1+g.Intn(5))
		}
	}
	if g.on["tableborder"] && g.p(40) {
		t.set("border", "%s solid %s", g.pick("0.5pt", "1pt", "2pt"), g.color())
	}
	if g.p(20) {
		t.set("table-omit-header-at-break", "true")
	}
	if g.p(20) {
		t.set("table-omit-footer-at-break", "true")
	}
	cols := 1 + g.Intn(4)
	if g.p(70) {
		for i := 0; i < cols; i++ {
			t.kids = append(t.kids, &node{tag: "table-column", attrs: []string{attr("column-width", "%s", g.pick("proportional-column-width(1)", "proportional-column-width(2)", "40pt", "25%"))}})
		}
	}
	border, pad := "", ""
	if g.on["tableborder"] && g.p(80) {
		border = fmt.Sprintf("%s solid %s", g.pick("0.5pt", "1pt", "2pt"), g.color())
	}
	if g.p(50) {
		pad = g.length(6)
	}
	section := func(tag string, rows int) {
		s := &node{tag: tag}
		busy := make([]int, cols) // rows a spanning cell still covers
		for r := 0; r < rows; r++ {
			tr := &node{tag: "table-row"}
			if g.on["keep"] {
				if g.p(20) {
					tr.set("keep-together"+g.pick("", ".within-column"), "always")
				}
				if g.p(10) {
					tr.set(g.pick("keep-with-next", "keep-with-previous"), "always")
				}
			}
			if g.p(10) {
				tr.set("height", "%dpt", 15+g.Intn(30))
			}
			if g.on["border"] && g.p(15) {
				tr.set("background-color", "%s", g.color())
			}
			for c := 0; c < cols; c++ {
				if busy[c] > 0 {
					busy[c]--
					continue
				}
				g.left--
				td := &node{tag: "table-cell"}
				cs, rs := 1, 1
				if g.p(10) && c+1 < cols && busy[c+1] == 0 {
					cs = 2
					td.set("number-columns-spanned", "2")
				}
				if g.p(10) && r+1 < rows {
					rs = 2
					td.set("number-rows-spanned", "2")
				}
				for k := 0; k < cs; k++ {
					busy[c+k] = rs - 1
				}
				if border != "" && g.p(90) {
					td.set("border", "%s", border)
				}
				if pad != "" {
					td.set("padding", "%s", pad)
				}
				if g.p(15) {
					td.set("display-align", "%s", g.pick("center", "after"))
				}
				if g.p(12) && g.left > 0 && depth < 3 {
					td.kids = append(td.kids, g.block(depth+1))
				} else {
					b := &node{tag: "block"}
					if g.on["align"] && g.p(20) {
						b.set("text-align", "%s", g.pick("end", "center"))
					}
					g.inlines(b, 8)
					td.kids = append(td.kids, b)
				}
				tr.kids = append(tr.kids, td)
				c += cs - 1
			}
			if len(tr.kids) > 0 {
				s.kids = append(s.kids, tr)
			}
		}
		t.kids = append(t.kids, s)
	}
	if g.p(35) {
		section("table-header", 1)
	}
	if g.p(20) {
		section("table-footer", 1)
	}
	section("table-body", 1+g.Intn(6))
	return t
}

// mayUnwrap reports whether the children of k can take its place in n.
func mayUnwrap(n, k *node) bool {
	if n.tag == "block" || n.tag == "inline" {
		return true
	}
	for _, c := range k.kids {
		switch c.tag {
		case "block", "block-container", "table", "list-block":
		default:
			return false
		}
	}
	return true
}
