package fop

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ProDGG/fop-go/internal/font"
	"github.com/ProDGG/fop-go/xmldom"
	"github.com/ProDGG/fop-go/xpath"
)

// The fuzz targets only look for panics and hangs; errors are fine.
//
//	go test -run xxx -fuzz FuzzHTML -fuzztime 1m -fuzzminimizetime 1x .

func fuzzOpts() Options {
	return Options{NoSystemFonts: true, NoCompress: true, MaxPages: 50}
}

// within fails the test when f takes unreasonably long.
func within(t *testing.T, f func()) {
	t.Helper()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		f()
	}()
	select {
	case r := <-done:
		if r != nil {
			t.Fatalf("panic: %v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("hang")
	}
}

func FuzzXML(f *testing.F) {
	for _, s := range []string{`<a b="1"><!--c--><?p i?>t<![CDATA[x]]></a>`, `<!DOCTYPE a [<!ENTITY e "v">]><a>&e;&amp;</a>`, `<p:a xmlns:p="u"/>`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if d, err := xmldom.ParseBytes(b); err == nil {
			_ = xmldom.Serialize(io.Discard, d, true)
		}
	})
}

func FuzzXPath(f *testing.F) {
	for _, s := range []string{`//a[@b='1'][position()<last()]/..`, `concat(substring('abc',2),count(*|@*))`, `format-number(1234.5,'#,##0.00')`, `ancestor-or-self::node()[1]`, `-(1 div 0) * 2 mod 3`} {
		f.Add(s)
	}
	doc, _ := xmldom.ParseString(`<r><a b="1">x</a><a b="2"><c/></a></r>`)
	f.Fuzz(func(t *testing.T, s string) {
		if strings.ContainsAny(s, `"<&`) {
			return
		}
		xsl := `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/"><o><xsl:value-of select="` + s + `"/></o></xsl:template></xsl:stylesheet>`
		within(t, func() {
			_, _ = Transform(strings.NewReader(doc.String()), strings.NewReader(xsl), Options{})
			_, _ = xpath.Compile(s, nil)
		})
	})
}

func FuzzHTML(f *testing.F) {
	f.Add(`td{border:1px solid red;padding:2px} table{border-collapse:collapse;width:100%}`, `<table><thead><tr><th>a</th></tr></thead><tr><td rowspan="2" colspan="3">b</td><td>c</td></tr><tr><td>d</td></tr></table>`)
	f.Add(`@page{size:A4 landscape;margin:1cm;@bottom-right{content:counter(page) "/" counter(pages)}} .f{float:left;width:30%}`, `<div class="f">x</div><p>text <b>bold</b></p><ul><li>1</li></ul>`)
	f.Add(`.a{position:absolute;top:1px;right:2px;z-index:-1} .r{position:relative;overflow:hidden} p:before{content:"x"}`, `<div class="r"><div class="a">q</div></div><p style="page-break-after:always">z</p>`)
	f.Fuzz(func(t *testing.T, css, body string) {
		if len(css)+len(body) > 4000 {
			return
		}
		if _, err := xmldom.ParseString("<body>" + body + "</body>"); err != nil {
			return
		}
		doc, err := xmldom.ParseString("<html><head><style><![CDATA[" + strings.ReplaceAll(css, "]]>", "") + "]]></style></head><body>" + body + "</body></html>")
		if err != nil {
			return
		}
		within(t, func() {
			if err := RenderFODocument(doc, io.Discard, fuzzOpts()); err != nil && strings.Contains(err.Error(), "internal error") {
				panic(err)
			}
		})
	})
}

func FuzzFO(f *testing.F) {
	f.Add(`<fo:block space-before="1pt" text-align="justify" border="1pt solid red">hello world</fo:block>`)
	f.Add(`<fo:table table-layout="fixed" width="100%"><fo:table-column column-width="50%"/><fo:table-body><fo:table-row keep-together="always"><fo:table-cell number-rows-spanned="2"><fo:block>a</fo:block></fo:table-cell></fo:table-row></fo:table-body></fo:table>`)
	f.Add(`<fo:list-block provisional-distance-between-starts="1cm"><fo:list-item><fo:list-item-label end-indent="label-end()"><fo:block>1</fo:block></fo:list-item-label><fo:list-item-body start-indent="body-start()"><fo:block>x<fo:leader leader-pattern="dots"/><fo:page-number/></fo:block></fo:list-item-body></fo:list-item></fo:list-block>`)
	f.Add(`<fo:block-container absolute-position="absolute" top="1pt" height="10pt" reference-orientation="90"><fo:block><fo:footnote><fo:inline>1</fo:inline><fo:footnote-body><fo:block>n</fo:block></fo:footnote-body></fo:footnote></fo:block></fo:block-container>`)
	f.Add(`<fo:block><fo:instream-foreign-object><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><path d="M0 0L5 5A3 3 0 0 1 9 9z" fill="red" transform="rotate(3)"/></svg></fo:instream-foreign-object></fo:block>`)
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 4000 {
			return
		}
		doc, err := xmldom.ParseString(foHead + body + foTail)
		if err != nil {
			return
		}
		within(t, func() {
			if err := RenderFODocument(doc, io.Discard, fuzzOpts()); err != nil && strings.Contains(err.Error(), "internal error") {
				panic(err)
			}
		})
	})
}

func FuzzFont(f *testing.F) {
	f.Add([]byte("\x00\x01\x00\x00\x00\x01"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if ft, err := font.Parse(b); err == nil {
			ft.Kern(1, 2)
			ft.Subset([]uint16{0, 1, 2})
		}
	})
}
