package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

var styleRe = regexp.MustCompile(`(?s)<style>(.*?)</style>`)

func TestRefusedPageScattersDotsAndShowsTheRefusalLine(t *testing.T) {
	e := newEnv(t, func(c *config) { c.PageRefused = "Nope <b>today</b>." })
	p := e.rt.st.eff().Pages
	id := "3b241101-e2bb-4255-8caf-4136c566a962"
	body, csp := p.render(pageData{Host: "stats.example.com", Denied: true, ReqID: id}, time.Unix(1_700_000_000, 0))
	page := string(body)
	if !strings.Contains(page, "Nope &lt;b&gt;today&lt;/b&gt;.") || strings.Contains(page, "<b>") {
		t.Errorf("the refusal line is shown, escaped: %s", page)
	}
	for _, not := range []string{"<form", "autofocus", "Someone has been asked", "Press space"} {
		if strings.Contains(page, not) {
			t.Errorf("the refused page must not contain %q", not)
		}
	}
	if n := len(regexp.MustCompile(`<i[ >]`).FindAllString(page, -1)); n != 18 {
		t.Errorf("two squares of nine dots, got %d", n)
	}
	if strings.Count(page, `<div class="g">`) != 2 || !strings.Contains(page, `class="c d" aria-hidden="true"`) {
		t.Errorf("the scatter is two squares, hidden from assistive technology: %s", page)
	}
	// every style of the page is admitted by its CSP, and nothing else is
	styles := styleRe.FindAllStringSubmatch(page, -1)
	if len(styles) != 2 {
		t.Fatalf("a base and a per-request style, got %d", len(styles))
	}
	for _, s := range styles {
		if !strings.Contains(csp, cspHash(s[1])) {
			t.Errorf("style not admitted by the CSP: %.60s", s[1])
		}
	}
	if strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("csp: %s", csp)
	}
	// every dot has its own schedule: 18 rules, durations of 7-15 s, a phase inside the cycle
	rules := regexp.MustCompile(`animation-duration:(\d+)\.(\d)s;animation-delay:-(\d+)\.(\d)s`).FindAllStringSubmatch(styles[1][1], -1)
	if len(rules) != 18 {
		t.Fatalf("one rule per dot, got %d", len(rules))
	}
	cycles := map[string]bool{}
	for _, r := range rules {
		cycle := atoi(r[1])*10 + atoi(r[2])
		phase := atoi(r[3])*10 + atoi(r[4])
		if cycle < 70 || cycle >= 150 || phase >= cycle {
			t.Errorf("schedule %v", r[0])
		}
		cycles[r[1]+r[2]] = true
	}
	if len(cycles) < 8 {
		t.Errorf("the dots must not share one rhythm: %d distinct cycles", len(cycles))
	}
	// reduced motion: no animation, a static sparse pattern (some dots lit, most not)
	if !strings.Contains(p.baseCSS, "@media (prefers-reduced-motion:reduce){") || !strings.Contains(p.baseCSS, ".d i{animation:none}") {
		t.Error("the scatter stops for reduced motion")
	}
	if lit := strings.Count(page, `<i class="o">`); lit < 1 || lit > 8 {
		t.Errorf("a sparse static pattern, got %d lit", lit)
	}
	// the pattern depends on the request only, and says nothing of any code
	if !strings.Contains(page, `<meta http-equiv="refresh" content="12">`) || strings.Contains(page, `content="2"`) {
		t.Error("the refused page reloads itself slowly, so that a refusal taken back is noticed")
	}
	same, _ := p.render(pageData{Host: "stats.example.com", Denied: true, ReqID: id}, time.Unix(1_700_000_000, 0))
	if string(same) != page {
		t.Error("the same request at the same time must give the same page")
	}
	// later, the dots carry on where they were: same pattern, schedules shifted by the clock, never restarted
	later, _ := p.render(pageData{Host: "stats.example.com", Denied: true, ReqID: id}, time.Unix(1_700_000_012, 0))
	if string(later) == page || strings.Count(string(later), `<i class="o">`) != strings.Count(page, `<i class="o">`) {
		t.Error("a reload shows the same static pattern with the clock-locked schedules moved on")
	}
	other, _ := p.render(pageData{Host: "stats.example.com", Denied: true, ReqID: "another"}, time.Unix(1_700_000_000, 0))
	if string(other) == page {
		t.Error("another request must scatter differently")
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// The refusal line is a setting like the others: it has a default, a document that predates it keeps the current
// one, and a new one shows on the refused page.
func TestRefusedLineIsASetting(t *testing.T) {
	e := newEnv(t)
	_, doc, _ := e.rt.st.set.current()
	if doc.Page.Refused != "Not this time." {
		t.Fatalf("default: %q", doc.Page.Refused)
	}
	e.setDoc(func(d *settingsDoc) { d.Page.Refused = "Not today." })
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	e.decide(r.ID, "deny", 0)
	if got := b.nav("/"); !strings.Contains(got.Body, "Not today.") {
		t.Errorf("the new line: %s", got.Body)
	}
	e.setDoc(func(d *settingsDoc) { d.Page.Refused = "" })
	if _, doc, _ := e.rt.st.set.current(); doc.Page.Refused != "Not today." {
		t.Errorf("an empty value keeps the current line, got %q", doc.Page.Refused)
	}
	if errs, err := e.rt.st.set.put(func() string { et, _, _ := e.rt.st.set.current(); return et }(), func() settingsDoc {
		_, d, _ := e.rt.st.set.current()
		d.Page.Refused = strings.Repeat("x", 201)
		return d
	}()); err == nil && len(errs) == 0 {
		t.Error("an overlong line must be refused")
	}
}
