package xmldom

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func text(t *testing.T, src string) string {
	t.Helper()
	d, err := ParseString(src)
	if err != nil {
		t.Fatalf("%.60q: %v", src, err)
	}
	return d.StringValue()
}

func TestInternalEntities(t *testing.T) {
	dtd := `<!DOCTYPE r [<!ENTITY co "ACME &amp; &sub;"><!ENTITY sub 'Sons&#160;&#x41;'><!-- <!ENTITY no "x"> --><!ENTITY nbsp "&#160;">]>`
	if got, want := text(t, dtd+`<r>&co;|&nbsp;|&copy;|&lt;</r>`), "ACME & Sons\u00a0A|\u00a0|\u00a9|<"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	d, err := ParseString(dtd + `<r a="&sub;"/>`)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.DocumentElement().Attr("a"); got != "Sons\u00a0A" {
		t.Errorf("attribute = %q", got)
	}
}

func TestHostileInput(t *testing.T) {
	laughs := `<!DOCTYPE r [<!ENTITY a "` + strings.Repeat("x", 1000) + `">`
	for c := 'b'; c < 'j'; c++ {
		laughs += `<!ENTITY ` + string(c) + ` "` + strings.Repeat("&"+string(c-1)+";", 10) + `">`
	}
	for name, src := range map[string]string{
		"billion laughs": laughs + `]><r>&i;</r>`,
		"many refs":      `<!DOCTYPE r [<!ENTITY a "` + strings.Repeat("x", 10000) + `">]><r>` + strings.Repeat("&a;", 10000) + `</r>`,
		"recursion":      `<!DOCTYPE r [<!ENTITY a "&b;"><!ENTITY b "&a;">]><r>&a;</r>`,
		"external":       `<!DOCTYPE r [<!ENTITY a SYSTEM "file:///etc/passwd">]><r>&a;</r>`,
		"nesting":        strings.Repeat("<a>", 1000000),
	} {
		if _, err := ParseString(src); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestUTF16(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-16"?><r>Привет 😀</r>`
	var le, be []byte
	for _, u := range utf16.Encode([]rune(src)) {
		le = append(le, byte(u), byte(u>>8))
		be = append(be, byte(u>>8), byte(u))
	}
	for _, in := range []string{string(le), string(be), "\xff\xfe" + string(le), "\xfe\xff" + string(be)} {
		if got := text(t, in); got != "Привет 😀" {
			t.Errorf("got %q", got)
		}
	}
}

func TestSerializeRoundTrip(t *testing.T) {
	src := `<a xmlns="u" xmlns:p="v"><p:b x="1 &quot;&lt;&#10;"/><c>t<d/>u &amp; v</c></a>`
	d, err := ParseString(src)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := ParseString(d.String())
	if err != nil {
		t.Fatal(err)
	}
	if d.String() != d2.String() {
		t.Errorf("%s\n%s", d, d2)
	}
	if v := d2.DocumentElement().Children[0].Attr("x"); v != "1 \"<\n" {
		t.Errorf("attribute = %q", v)
	}
}
