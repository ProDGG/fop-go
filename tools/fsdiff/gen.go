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
	style []string // declarations
	text  string
	kids  []*node
}

type document struct {
	page  []string // @page declarations
	boxes []string // @page margin boxes
	css   []string // rules
	body  *node
}

func (d *document) String() string {
	var sb strings.Builder
	sb.WriteString("<html><head><style>\n@page { ")
	sb.WriteString(strings.Join(append(append([]string{}, d.page...), d.boxes...), " "))
	sb.WriteString(" }\nbody, pre { font-family: Arial }\n")
	for _, r := range d.css {
		sb.WriteString(r + "\n")
	}
	sb.WriteString("</style></head>\n")
	d.body.write(&sb)
	sb.WriteString("</html>\n")
	return sb.String()
}

func (n *node) write(sb *strings.Builder) {
	if n.tag == "" {
		sb.WriteString(n.text)
		return
	}
	sb.WriteString("<" + n.tag)
	for _, a := range n.attrs {
		sb.WriteString(" " + a)
	}
	if len(n.style) > 0 {
		sb.WriteString(` style="` + strings.Join(n.style, "; ") + `"`)
	}
	if len(n.kids) == 0 {
		sb.WriteString("/>")
		return
	}
	sb.WriteString(">")
	for _, k := range n.kids {
		k.write(sb)
	}
	sb.WriteString("</" + n.tag + ">")
}

// reductions lists simplifications. Each call applies one and returns how to
// take it back, or nil when it no longer applies.
func (d *document) reductions() []func() func() {
	var res []func() func()
	dropString := func(l *[]string) {
		for _, s := range append([]string{}, *l...) {
			res = append(res, func() func() {
				old := *l
				for i := range old {
					if old[i] == s {
						*l = append(append([]string{}, old[:i]...), old[i+1:]...)
						return func() { *l = old }
					}
				}
				return nil
			})
		}
	}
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
			switch k.tag {
			case "table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "colgroup", "col", "ul", "ol", "li":
				// unwrapping would leave misplaced content behind
			case "":
				res = append(res, func() func() {
					old := k.text
					w := strings.Fields(old)
					if len(w) < 2 {
						return nil
					}
					k.text = strings.Join(w[:len(w)/2], " ")
					return func() { k.text = old }
				})
			default:
				res = append(res, func() func() { return replace(k.kids) })
			}
			walk(k)
		}
		dropString(&n.style)
		dropString(&n.attrs)
	}
	walk(d.body)
	dropString(&d.css)
	dropString(&d.boxes)
	dropString(&d.page)
	return res
}

type generator struct {
	*rand.Rand
	on   map[string]bool
	left int // nodes that may still be created
}

var features = map[string]bool{
	"float": true, "position": true, "table": true, "list": true, "inline-block": true, "pagebreak": true,
	"overflow": true, "image": true, "marginbox": true, "generated": true, "border": true, "background": true,
	"align": true, "size": true, "text": true,
}

func featureNames() []string {
	var l []string
	for k := range features {
		l = append(l, k)
	}
	sort.Strings(l)
	return l
}

func newGenerator(seed int64, only string) *generator {
	g := &generator{Rand: rand.New(rand.NewSource(seed)), on: map[string]bool{}}
	g.left = 4 + g.Intn(22)
	if only != "" {
		for _, f := range strings.Split(only, ",") {
			g.on[f] = true
		}
		return g
	}
	for _, f := range featureNames() { // a few features per document keep mismatches readable
		g.on[f] = g.Intn(100) < 40
	}
	return g
}

func (g *generator) pick(l ...string) string { return l[g.Intn(len(l))] }
func (g *generator) p(pct int) bool          { return g.Intn(100) < pct }

func (g *generator) length() string {
	switch g.Intn(6) {
	case 0:
		return "0"
	case 1:
		return fmt.Sprintf("%dpt", 1+g.Intn(20))
	case 2:
		return fmt.Sprintf("%.1fem", float64(g.Intn(20))/10)
	case 3:
		return fmt.Sprintf("%dmm", 1+g.Intn(8))
	}
	return fmt.Sprintf("%dpx", 1+g.Intn(30))
}

func (g *generator) size() string {
	switch g.Intn(4) {
	case 0:
		return "auto"
	case 1:
		return fmt.Sprintf("%dpx", 20+g.Intn(300))
	case 2:
		return fmt.Sprintf("%dpt", 10+g.Intn(150))
	}
	return fmt.Sprintf("%d%%", 5+g.Intn(100))
}

func (g *generator) color() string {
	return g.pick("red", "#0a0", "#1234cc", "rgb(10,20,30)", "silver")
}

func (g *generator) document() *document {
	d := &document{body: &node{tag: "body"}}
	d.page = append(d.page, g.pick("size: A4;", "size: A5 landscape;", "size: 300pt 200pt;", "size: 10cm 8cm;"))
	if g.p(60) {
		d.page = append(d.page, fmt.Sprintf("margin: %dpt %dpt;", 5+g.Intn(40), 5+g.Intn(40)))
	}
	if g.on["marginbox"] {
		for _, b := range []string{"top-left", "top-center", "top-right", "bottom-left", "bottom-center", "bottom-right", "left-middle", "right-top"} {
			if g.p(25) {
				content := g.pick(`"Page " counter(page)`, `counter(page) " / " counter(pages)`, `"header"`, `"two words"`)
				st := g.pick("", "font-size: 8pt;", "vertical-align: top;", "text-align: right;", "border-top: 1px solid red;", "font-family: Arial;")
				d.boxes = append(d.boxes, fmt.Sprintf("@%s { content: %s; %s }", b, content, st))
			}
		}
	}
	if g.on["generated"] {
		d.css = append(d.css, g.pick(
			`p:before { content: "- "; font-weight: bold }`, `span:after { content: "*" }`,
			`div:before { content: counter(c) ". "; counter-increment: c }`, `p:first-child { text-indent: 1em }`,
			`p:first-letter { font-size: 2em }`, `p:first-line { font-weight: bold }`, `h2:before { content: open-quote } h2:after { content: close-quote attr(class) }`,
			`tr:nth-child(even) { background-color: silver }`, `p:last-child { font-style: italic }`, `td + td { color: red }`, `div > p { padding-left: 4px }`,
			`li:before { content: counters(i, ".") " " } ol, ul { counter-reset: i } li { counter-increment: i }`, `* + p { margin-top: 0 }`))
	}
	if g.p(30) {
		d.body.style = append(d.body.style, g.pick("margin: 0", "font-size: 10pt", "font-size: 9px", "line-height: 1.5", "text-align: justify"))
	}
	for g.left > 0 {
		d.body.kids = append(d.body.kids, g.block(0))
	}
	return d
}

func (g *generator) words(max int) *node {
	w := strings.Fields("the quick brown fox jumps over a lazy dog Договор поставки № 123/45-А от 01.02.2024 г. сумма 1 234,56 тенге well-known co-operation (скобки) \"кавычки\" very-long-hyphenated-word abcdefghijklmnopqrstuvwxyzабвгдежзийклмн x")
	n := 1 + g.Intn(max)
	var l []string
	for i := 0; i < n; i++ {
		l = append(l, w[g.Intn(len(w))])
	}
	return &node{text: strings.Join(l, " ")}
}

func (g *generator) block(depth int) *node {
	g.left--
	n := &node{tag: g.pick("div", "div", "p", "p", "h2", "blockquote", "pre")}
	kind := g.Intn(10)
	switch {
	case g.on["table"] && kind < 4 && depth < 4:
		return g.table(depth)
	case g.on["list"] && kind == 4 && depth < 4:
		return g.list(depth)
	}
	g.boxStyle(n)
	if g.on["float"] && g.p(25) {
		n.style = append(n.style, "float: "+g.pick("left", "right"), "width: "+g.size())
	}
	if g.on["float"] && g.p(15) {
		n.style = append(n.style, "clear: "+g.pick("left", "right", "both"))
	}
	if g.on["position"] && g.p(25) {
		pos := g.pick("relative", "absolute", "relative", "absolute", "fixed")
		n.style = append(n.style, "position: "+pos)
		for _, s := range []string{"top", "left", "right", "bottom"} {
			if g.p(40) {
				n.style = append(n.style, s+": "+g.length())
			}
		}
		if g.p(20) {
			n.style = append(n.style, "z-index: "+g.pick("-1", "0", "2"))
		}
	}
	if n.tag == "div" || n.tag == "blockquote" {
		for i := 1 + g.Intn(3); i > 0 && g.left > 0 && depth < 5; i-- {
			if g.p(30) {
				g.inlines(n, 5)
			} else {
				n.kids = append(n.kids, g.block(depth+1))
			}
		}
		if g.p(50) {
			g.inlines(n, 12)
		}
		return n
	}
	g.inlines(n, 25)
	return n
}

func (g *generator) boxStyle(n *node) {
	add := func(s string) { n.style = append(n.style, s) }
	if g.p(30) {
		add(g.pick("margin", "margin-top", "margin-bottom", "margin-left", "margin-top: -5px; margin-right") + ": " + g.length())
	}
	if g.on["size"] && g.p(10) {
		add(g.pick("margin-left: auto; margin-right: auto; width: 100px", "box-sizing: border-box; width: 90px; padding: 10px", "margin: 0 auto; width: 50%"))
	}
	if g.p(30) {
		add(g.pick("padding", "padding-left", "padding-bottom", "padding-top") + ": " + g.length())
	}
	if g.on["size"] {
		if g.p(25) {
			add("width: " + g.size())
		}
		if g.p(15) {
			add(g.pick("height", "min-height", "max-height", "max-width", "min-width") + ": " + strings.Replace(g.size(), "auto", "50px", 1))
		}
	}
	if g.on["border"] && g.p(40) {
		add(g.pick("border", "border-top", "border-bottom", "border-left") + ": " + g.pick("1px", "2px", "0.5pt", "thin") + " " + g.pick("solid", "solid", "dashed", "dotted", "double", "groove", "ridge", "inset", "outset") + " " + g.color())
	}
	if g.on["background"] && g.p(35) {
		add("background-color: " + g.color())
	}
	if g.on["background"] && g.on["image"] && g.p(20) {
		add("background-image: url(data:image/png;base64," + pngData + "); background-repeat: " + g.pick("repeat", "no-repeat", "repeat-x", "repeat-y") +
			"; background-position: " + g.pick("0 0", "right bottom", "50% 50%", "10px 5px") +
			g.pick("", "", "; background-size: 20px auto", "; background-size: 50% 30%", "; background-size: cover", "; background-size: contain"))
	}
	if g.on["align"] && g.p(35) {
		add("text-align: " + g.pick("left", "right", "center", "justify"))
	}
	if g.on["text"] {
		if g.p(30) {
			add(g.pick("font-size: 8pt", "font-size: 14px", "font-size: 1.3em", "font-size: 80%", "font-size: small", "line-height: 1.2", "line-height: 20px",
				"text-indent: 15px", "letter-spacing: 1px", "white-space: nowrap", "white-space: pre-wrap", "text-transform: uppercase", "font-style: italic",
				"text-decoration: underline", "word-wrap: break-word", "font-weight: bold", "color: red", "word-spacing: 3px", "white-space: pre-line",
				"text-transform: capitalize", "font-variant: small-caps", "text-decoration: line-through", "text-decoration: overline", "font-size: larger",
				"font-size: 1.1ex", "line-height: 150%", "line-height: 1.8em", "font: italic bold 11pt/1.3 Arial", "visibility: hidden", "text-indent: 5%",
				"-fs-text-decoration-extent: block; text-decoration: underline"))
		}
	}
	if g.on["overflow"] && g.p(20) {
		add("overflow: hidden")
	}
	if g.on["pagebreak"] && g.p(20) {
		add(g.pick("page-break-before: always", "page-break-after: always", "page-break-inside: avoid", "page-break-after: avoid", "orphans: 3", "widows: 4"))
	}
}

const pngData = "iVBORw0KGgoAAAANSUhEUgAAAAoAAAAFCAIAAADzBuo/AAAAXElEQVR4nBXMQRUAIRRCUWpYgxrWoIY1qPFrvBo2mZEl94AklrDYIuKIihGIKySzjM02McfUjMFc/xxWcNgh4YSGCYSbn8sqLruknNIyhXL7M6z3xH4DzusZXi58flNQknUkoXgAAAAASUVORK5CYII="

func (g *generator) inlines(n *node, max int) {
	n.kids = append(n.kids, g.words(max))
	for i := g.Intn(3); i > 0; i-- {
		g.left--
		k := &node{tag: g.pick("span", "b", "i", "span", "small", "a", "sup", "sub", "u")}
		switch {
		case g.p(12):
			n.kids = append(n.kids, &node{tag: "br"}, g.words(max))
			continue
		case g.on["image"] && g.p(35):
			k = &node{tag: "img", attrs: []string{`src="data:image/png;base64,` + pngData + `"`}}
			if g.p(50) {
				k.style = append(k.style, g.pick("width: 30px", "height: 12pt", "width: 20%", "vertical-align: middle", "display: block", "width: 15px; height: 40px"))
			}
			n.kids = append(n.kids, k, g.words(max))
			continue
		case g.on["inline-block"] && g.p(35):
			k.tag = "div"
			k.style = append(k.style, "display: inline-block")
			if g.p(50) {
				k.style = append(k.style, "width: "+strings.Replace(g.size(), "auto", "40px", 1))
			}
			g.boxStyle(k)
		default:
			if g.p(40) {
				k.style = append(k.style, g.pick("vertical-align: top", "vertical-align: bottom", "vertical-align: middle", "vertical-align: 3px", "font-size: 1.5em", "padding: 2px",
					"margin: 0 5px", "border: 1px solid red", "background-color: silver", "position: relative; top: 3px", "white-space: nowrap", "font-size: 6pt", "display: block", "line-height: 30px"))
			}
		}
		k.kids = append(k.kids, g.words(max/2+1))
		if g.p(20) {
			k.kids = append(k.kids, &node{tag: "b", kids: []*node{g.words(3)}})
		}
		sep := " "
		if g.p(25) {
			sep = ""
		}
		w := g.words(max)
		w.text = sep + w.text
		n.kids = append(n.kids, k, w)
	}
}

func (g *generator) list(depth int) *node {
	n := &node{tag: g.pick("ul", "ol")}
	if g.p(40) {
		n.style = append(n.style, g.pick("list-style-type: square", "list-style-type: circle", "list-style-type: lower-roman", "list-style-type: upper-alpha", "list-style-type: none", "list-style-type: lower-latin", "list-style-type: decimal-leading-zero",
			"list-style-image: url(data:image/png;base64,"+pngData+")", "list-style-position: inside", "padding-left: 10px", "margin: 0"))
	}
	for i := 1 + g.Intn(4); i > 0; i-- {
		g.left--
		li := &node{tag: "li"}
		if g.p(20) {
			g.boxStyle(li)
		}
		if g.p(20) && g.left > 0 {
			li.kids = append(li.kids, g.block(depth+1))
		} else {
			g.inlines(li, 10)
		}
		n.kids = append(n.kids, li)
	}
	return n
}

func (g *generator) table(depth int) *node {
	t := &node{tag: "table"}
	add := func(n *node, s string) { n.style = append(n.style, s) }
	if g.p(50) {
		add(t, "border-collapse: collapse")
	} else if g.p(50) {
		add(t, "border-spacing: "+g.length())
	}
	if g.p(60) {
		add(t, "width: "+g.pick("100%", "80%", "250px", "100pt"))
	}
	if g.p(20) {
		add(t, "table-layout: fixed")
	}
	if g.p(20) {
		add(t, "margin: "+g.length())
	}
	if g.on["border"] && g.p(50) {
		add(t, "border: 1px solid "+g.color())
	}
	if g.on["pagebreak"] && g.p(25) {
		add(t, g.pick("page-break-inside: avoid", "-fs-table-paginate: paginate"))
	}
	if g.p(15) {
		t.kids = append(t.kids, &node{tag: "caption", kids: []*node{g.words(6)}})
	}
	cols := 1 + g.Intn(5)
	if g.p(20) {
		cg := &node{tag: "colgroup"}
		for i := 0; i < cols; i++ {
			c := &node{tag: "col"}
			if g.p(60) {
				add(c, "width: "+g.pick("10%", "30%", "40px", "80px"))
			}
			cg.kids = append(cg.kids, c)
		}
		t.kids = append(t.kids, cg)
	}
	border := ""
	if g.on["border"] && g.p(70) {
		border = "border: " + g.pick("1px", "2px", "0.5pt") + " " + g.pick("solid", "solid", "dashed", "double") + " " + g.color()
	}
	pad := ""
	if g.p(50) {
		pad = "padding: " + g.length()
	}
	section := func(tag, cell string, rows int) {
		s := &node{tag: tag}
		for r := 0; r < rows; r++ {
			tr := &node{tag: "tr"}
			if g.on["pagebreak"] && g.p(20) {
				add(tr, "page-break-inside: avoid")
			}
			if g.on["background"] && g.p(15) {
				add(tr, "background-color: "+g.color())
			}
			for c := 0; c < cols; c++ {
				if g.p(10) {
					continue
				}
				g.left--
				td := &node{tag: cell}
				if g.p(12) {
					td.attrs = append(td.attrs, fmt.Sprintf(`colspan="%d"`, 2+g.Intn(2)))
					c++
				}
				if g.p(12) {
					td.attrs = append(td.attrs, fmt.Sprintf(`rowspan="%d"`, 2+g.Intn(2)))
				}
				if border != "" && g.p(85) {
					add(td, border)
				}
				if pad != "" {
					add(td, pad)
				}
				if g.p(20) {
					add(td, "width: "+g.pick("10%", "25%", "50px", "50%", "auto"))
				}
				if g.p(15) {
					add(td, "vertical-align: "+g.pick("top", "middle", "bottom", "baseline"))
				}
				if g.p(15) {
					g.boxStyle(td)
				}
				if g.p(10) && g.left > 0 && depth < 3 {
					td.kids = append(td.kids, g.block(depth+1))
				} else if g.p(93) {
					g.inlines(td, 6)
				}
				tr.kids = append(tr.kids, td)
			}
			s.kids = append(s.kids, tr)
		}
		t.kids = append(t.kids, s)
	}
	if g.p(35) {
		section("thead", "th", 1+g.Intn(2))
	}
	section("tbody", "td", 1+g.Intn(5))
	if g.p(15) {
		section("tfoot", "td", 1)
	}
	return t
}
