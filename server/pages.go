package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

//go:embed logo.svg
var defaultLogo []byte

const breathMillis = 5000 // one breath of the logo

// logoMime tells PNG and SVG data apart; "" for anything else.
func logoMime(b []byte) string {
	if bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return "image/png"
	}
	head := b
	if len(head) > 1024 {
		head = head[:1024]
	}
	t := bytes.TrimSpace(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")))
	if (bytes.HasPrefix(t, []byte("<svg")) || bytes.HasPrefix(t, []byte("<?xml"))) && bytes.Contains(b, []byte("<svg")) {
		return "image/svg+xml"
	}
	return ""
}

// pages renders the two pages. The base style is fixed by the configuration, so its hash goes into the CSP once;
// the waiting page adds a small second style that locks the animations to the clock (and so has its own hash).
// pageConfig is the look of the pages (a settings group).
type pageConfig struct {
	Title, Lang, Accent, Background, Text, Font, Landing, Refused string
	Waiting                                                       []string
	LineSeconds                                                   int
	Logo                                                          []byte // PNG or SVG; nil for the built-in mark
}

type pages struct {
	pc       pageConfig
	logo     string // data: URI
	baseCSS  string
	baseHash string
	lineMs   int
	lines    []string
}

func newPages(pc pageConfig) *pages {
	logo, mime := defaultLogo, "image/svg+xml"
	if pc.Logo != nil {
		logo, mime = pc.Logo, logoMime(pc.Logo)
	}
	p := &pages{
		pc:    pc,
		logo:  "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(logo),
		lines: pc.Waiting, lineMs: pc.LineSeconds * 1000,
	}
	p.baseCSS = p.buildStyle()
	p.baseHash = cspHash(p.baseCSS)
	return p
}

// pressScript submits the landing form on Space from anywhere on the page, even after a click moved the focus off the
// button. The submit listener lets only one press through, including the button's own activation; pageshow re-arms
// it when the browser restores the page from its back/forward cache.
const pressScript = `(function(){var s=0,f=document.forms[0];` +
	`addEventListener("pageshow",function(){s=0});` +
	`addEventListener("submit",function(e){if(s)e.preventDefault();s=1},true);` +
	`addEventListener("keydown",function(e){if(e.key!==" "&&e.code!=="Space"||e.ctrlKey||e.metaKey||e.altKey||e.isComposing)return;` +
	`e.preventDefault();if(e.repeat||s)return;if(f.requestSubmit)f.requestSubmit();else{s=1;f.submit()}},true)})()`

var pressScriptHash = cspHash(pressScript)

func cspHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// buildStyle composes the style of both pages from the configured colours, font and line count.
func (p *pages) buildStyle() string {
	c := p.pc
	var b strings.Builder
	b.WriteString(`:root{color-scheme:dark}`)
	b.WriteString(`html,body{height:100%;margin:0;background:` + c.Background + `}`)
	b.WriteString(`body{display:flex;align-items:center;justify-content:center;font:10px/1.8 ` + c.Font + `;text-transform:uppercase;letter-spacing:.24em;color:` + c.Text + `;-webkit-text-size-adjust:100%}`)
	b.WriteString(`main{display:flex;flex-direction:column;align-items:center;max-width:100%}`)
	b.WriteString(`img{display:block;width:112px;height:auto;max-height:112px;margin-bottom:40px}`)
	b.WriteString(`form,div{margin:0}`)
	b.WriteString(`button,.t{font:inherit;color:inherit;letter-spacing:inherit;text-transform:inherit;padding:14px 24px}`)
	b.WriteString(`button{appearance:none;-webkit-appearance:none;background:none;border:0;border-radius:8px;cursor:pointer;-webkit-tap-highlight-color:transparent}`)
	b.WriteString(`button:focus-visible{outline:0;color:` + c.Accent + `}`)
	// the press answers at once, and the pages hand over to one another instead of swapping: where cross-document view
	// transitions exist the mark glides to its place on the next page while the rest crossfades; elsewhere nothing changes
	b.WriteString(`button{transition:transform .14s cubic-bezier(.23,1,.32,1),color .14s}button:active{transform:scale(.96);color:` + c.Accent + `}`)
	b.WriteString(`@view-transition{navigation:auto}img{view-transition-name:mark}`)
	b.WriteString(`::view-transition-group(root){animation-duration:.18s;animation-timing-function:cubic-bezier(.23,1,.32,1)}`)
	b.WriteString(`::view-transition-group(mark){animation-duration:.3s;animation-timing-function:cubic-bezier(.77,0,.175,1)}`)
	b.WriteString(`.c{display:flex;gap:14px;margin:0 0 8px}`)
	b.WriteString(`.g{display:grid;grid-template-columns:repeat(3,6px);gap:3px}`)
	b.WriteString(`.g i{display:block;width:6px;height:6px;border-radius:50%;background:` + c.Accent + `;opacity:.16}`)
	b.WriteString(`.g i.o{opacity:1}`)
	b.WriteString(`.t{display:grid;text-align:center;min-height:1.8em;max-width:90vw}`)
	b.WriteString(`.l{grid-area:1/1;opacity:0}`)
	b.WriteString(`.w{animation:b ` + strconv.Itoa(breathMillis) + `ms ease-in-out infinite}`)
	b.WriteString(`@keyframes b{0%,100%{opacity:.3}50%{opacity:1}}`)
	n := len(p.lines)
	if n == 1 {
		b.WriteString(`.l{opacity:1}`)
	} else {
		f := 100 / float64(n)
		b.WriteString(`.l{animation:s ` + strconv.Itoa(n*p.lineMs) + `ms linear infinite}`)
		fmt.Fprintf(&b, `@keyframes s{0%%{opacity:0}%.3f%%{opacity:1}%.3f%%{opacity:1}%.3f%%{opacity:0}100%%{opacity:0}}`, f*0.12, f*0.88, f)
	}
	// the refused page: the dots light and fade on their own schedules (the dynamic style gives each one its own), and
	// the one line stays
	b.WriteString(`@keyframes q{0%,52%{opacity:.16}62%,72%{opacity:1}84%,100%{opacity:.16}}`)
	b.WriteString(`.d i{animation:q 12s ease-in-out infinite}`)
	b.WriteString(`.l.r{animation:none;opacity:1}`)
	b.WriteString(`@media (prefers-reduced-motion:reduce){.w{animation:none;opacity:.8}.l{animation:none}.l:first-child{opacity:1}.d i{animation:none}button:active{transform:none}::view-transition-group(mark){animation:none}}`)
	return b.String()
}

// clockStyle locks the animations to the wall clock: a negative delay equal to the time already elapsed in the cycle,
// so a reload (the waiting page refreshes every 2 s) carries on instead of starting over.
func (p *pages) clockStyle(now time.Time) string {
	ms := now.UnixMilli()
	var b strings.Builder
	fmt.Fprintf(&b, `.w{animation-delay:-%.3fs}`, float64(ms%breathMillis)/1000)
	if n := len(p.lines); n > 1 && p.lineMs > 0 {
		cycle := int64(n * p.lineMs)
		at := ms % cycle
		for i := 0; i < n; i++ {
			// line i is at the start of its slot when the cycle is at i*lineMs
			elapsed := ((at-int64(i*p.lineMs))%cycle + cycle) % cycle
			fmt.Fprintf(&b, `.l:nth-child(%d){animation-delay:-%.3fs}`, i+1, float64(elapsed)/1000)
		}
	}
	return b.String()
}

type pageData struct {
	Host   string
	Denied bool   // the refused page: the request was refused; ReqID seeds the scatter
	Code   string // waiting page when set
	ReqID  string // waiting page: seeds the dots
	Action string // press target of the landing page
	// Preview: the console shows the page in a frame; it carries no script there, so a key press in the console
	// cannot submit the preview's form.
	Preview bool
}

// render returns the page and the Content-Security-Policy that admits exactly its styles.
func (p *pages) render(d pageData, now time.Time) (body []byte, csp string) {
	c := p.pc
	waiting := d.Code != ""
	title := strings.ReplaceAll(c.Title, "{host}", d.Host)
	var b strings.Builder
	b.WriteString(`<!doctype html>` + "\n" + `<html lang="` + html.EscapeString(c.Lang) + `"><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="dark"><meta name="robots" content="noindex,nofollow">`)
	if waiting {
		b.WriteString(`<meta http-equiv="refresh" content="2">`)
	}
	if d.Denied { // a refusal can be taken back: the page notices without anyone doing anything
		b.WriteString(`<meta http-equiv="refresh" content="12">`)
	}
	b.WriteString(`<title>` + html.EscapeString(title) + `</title><style>` + p.baseCSS + `</style>`)
	styles := p.baseHash
	if d.Denied {
		dyn := scatterStyle(d.ReqID, now.UnixMilli())
		b.WriteString(`<style>` + dyn + `</style>`)
		styles += " " + cspHash(dyn)
	}
	if waiting {
		dyn := p.clockStyle(now)
		b.WriteString(`<style>` + dyn + `</style>`)
		styles += " " + cspHash(dyn)
	}
	b.WriteString(`</head>` + "\n" + `<body><main><img`)
	if waiting {
		b.WriteString(` class="w"`)
	}
	b.WriteString(` alt="" src="` + p.logo + `" width="112">`)
	if d.Denied {
		b.WriteString(`<div class="t"><span class="l r">` + html.EscapeString(c.Refused) + `</span></div>`)
		lit := scatterLit(d.ReqID)
		b.WriteString(`<div class="c d" aria-hidden="true">`)
		for sq := 0; sq < 2; sq++ {
			b.WriteString(`<div class="g">`)
			for i := 0; i < 9; i++ {
				if lit[sq*9+i] {
					b.WriteString(`<i class="o"></i>`)
				} else {
					b.WriteString(`<i></i>`)
				}
			}
			b.WriteString(`</div>`)
		}
		b.WriteString(`</div>`)
	} else if waiting {
		b.WriteString(`<div class="t">`)
		for _, l := range p.lines {
			b.WriteString(`<span class="l">` + html.EscapeString(l) + `</span>`)
		}
		b.WriteString(`</div>`)
		cells := dotCells(d.ReqID, d.Code)
		b.WriteString(`<div class="c" role="img" aria-label="` + html.EscapeString(d.Code) + `">`)
		for _, lit := range cells {
			on := [9]bool{}
			for _, i := range lit {
				on[i] = true
			}
			b.WriteString(`<div class="g">`)
			for i := 0; i < 9; i++ {
				if on[i] {
					b.WriteString(`<i class="o"></i>`)
				} else {
					b.WriteString(`<i></i>`)
				}
			}
			b.WriteString(`</div>`)
		}
		b.WriteString(`</div>`)
	} else {
		b.WriteString(`<form method="post" action="` + html.EscapeString(d.Action) + `"><button autofocus>` + html.EscapeString(c.Landing) + `</button></form>`)
	}
	b.WriteString(`</main>`)
	landing := !d.Denied && !waiting && !d.Preview
	if landing {
		b.WriteString(`<script>` + pressScript + `</script>`)
	}
	b.WriteString(`</body></html>` + "\n")
	csp = "default-src 'none'; img-src data:; style-src " + styles + "; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	if landing {
		csp += "; script-src " + pressScriptHash
	}
	return []byte(b.String()), csp
}
