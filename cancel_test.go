package fop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// countdown is a context that is cancelled when it is asked for the nth time.
type countdown struct {
	context.Context
	left int
	done chan struct{}
}

func newCountdown(n int) *countdown {
	return &countdown{context.Background(), n, make(chan struct{})}
}

func (c *countdown) Done() <-chan struct{} { return c.done }

func (c *countdown) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

const cancelXSL = `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:template match="/"><html><head><style>@page { size: A4; @top-center { content: element(h) } } #h { position: running(h) } td { border: 1px solid red }</style></head>
<body style="font-family: Arial"><div id="h">head</div><img src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='20' height='20'%3E%3Ccircle cx='9' cy='9' r='8'/%3E%3C/svg%3E"/>
<table><xsl:for-each select="//i[not(@k = preceding::i/@k)]"><tr><td><xsl:value-of select="."/></td><td><b>some</b> words that need several lines</td></tr></xsl:for-each></table></body></html></xsl:template></xsl:stylesheet>`

func cancelXML(n int) string {
	var sb strings.Builder
	sb.WriteString("<r>")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "<i k='%d'>value %d</i>", i, i)
	}
	return sb.String() + "</r>"
}

// TestCancelEverywhere stops a rendering at every place that looks at the
// context (at some of them, when there are many).
func TestCancelEverywhere(t *testing.T) {
	features, err := os.ReadFile("examples/features/features.fo")
	if err != nil {
		t.Fatal(err)
	}
	dates := regexp.MustCompile(`/(CreationDate|ModDate) \([^)]*\)`)
	for name, render := range map[string]func(w *bytes.Buffer, o Options) error{
		"fo": func(w *bytes.Buffer, o Options) error {
			o.BaseDir = "examples/features"
			return RenderFO(bytes.NewReader(features), w, o)
		},
		"html": func(w *bytes.Buffer, o Options) error {
			return Render(strings.NewReader(cancelXML(120)), strings.NewReader(cancelXSL), w, o)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var want, got bytes.Buffer
			if err := render(&want, opts()); err != nil {
				t.Fatal(err)
			}
			const all = 1 << 30
			count := newCountdown(all)
			o := opts()
			o.Context = count
			if err := render(&got, o); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(dates.ReplaceAll(want.Bytes(), nil), dates.ReplaceAll(got.Bytes(), nil)) {
				t.Error("a context that is never cancelled changes the document")
			}
			checks := all - count.left
			if checks < 50 {
				t.Fatalf("only %d checks", checks)
			}
			for n := 0; n < checks; n += max(1, checks/40) {
				var out bytes.Buffer
				o.Context = newCountdown(n)
				o.Warn = func(s string) { t.Errorf("check %d of %d: warning %q", n, checks, s) }
				err := render(&out, o)
				if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "internal error") {
					t.Fatalf("check %d of %d: error %v", n, checks, err)
				}
				if out.Len() > 0 {
					t.Fatalf("check %d of %d: %d bytes written", n, checks, out.Len())
				}
			}
		})
	}
}

func TestCancelTimeout(t *testing.T) {
	xsl := `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">` // takes 2^60 steps
	xsl += `<xsl:template match="/"><xsl:call-template name="f"><xsl:with-param name="n" select="60"/></xsl:call-template></xsl:template>
<xsl:template name="f"><xsl:param name="n"/><xsl:if test="$n &gt; 0"><xsl:call-template name="f"><xsl:with-param name="n" select="$n - 1"/></xsl:call-template>
<xsl:call-template name="f"><xsl:with-param name="n" select="$n - 1"/></xsl:call-template></xsl:if></xsl:template></xsl:stylesheet>`
	tpl := NewTemplates(fstest.MapFS{
		"slow.xsl": {Data: []byte(xsl)},
		"ok.xsl":   {Data: []byte(cancelXSL)},
	}, opts())
	cause := errors.New("client went away")
	ctx, cancel := context.WithTimeoutCause(context.Background(), 20*time.Millisecond, cause)
	defer cancel()
	start := time.Now()
	var out bytes.Buffer
	err := tpl.RenderContext(ctx, "slow.xsl", strings.NewReader("<r/>"), &out)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, cause) {
		t.Errorf("error %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("returned after %v", d)
	}
	// a cancelled call leaves the shared fonts and stylesheets usable
	for n := 0; n < 40; n += 3 {
		if err := tpl.RenderContext(newCountdown(n), "ok.xsl", strings.NewReader(cancelXML(3)), &out); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	out.Reset()
	if err := tpl.Render("ok.xsl", strings.NewReader(cancelXML(3)), &out); err != nil || out.Len() == 0 {
		t.Errorf("%d bytes, error %v", out.Len(), err)
	}
}

func TestCancelRemoteImage(t *testing.T) {
	asked := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done() // never answers
	}))
	defer srv.Close()
	for _, xsl := range []string{
		`<html><body><img src="` + srv.URL + `/a.png"/></body></html>`,
		foHead + `<fo:block><fo:external-graphic src="` + srv.URL + `/a.png"/></fo:block>` + foTail,
	} {
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-asked; cancel() }()
		o := opts()
		o.AllowRemote, o.Context = true, ctx
		start := time.Now()
		if err := RenderFO(strings.NewReader(xsl), &bytes.Buffer{}, o); !errors.Is(err, context.Canceled) {
			t.Errorf("error %v", err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("returned after %v", d)
		}
		cancel()
	}
}
