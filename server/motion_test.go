package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The motion of the console and of the gate's pages keeps to a few rules that make it feel right and keep it cheap: no
// transition of "all", nothing grows from scale(0), no ease-in on the way in, only the properties that do not trigger
// layout (height is for the disclosures and the reveals), a gentler variant for reduced motion, and no hover movement
// without a pointer that hovers.
func TestConsoleMotionKeepsItsRules(t *testing.T) {
	css, _ := os.ReadFile("ui/app.css")
	js, _ := os.ReadFile("ui/app.js")
	for name, src := range map[string]string{"app.css": string(css), "app.js": string(js)} {
		for _, bad := range []string{"transition:all", "transition: all", "scale(0)", "scale(0,", "ease-in ", "ease-in;", "ease-in)", "ease-in,"} {
			if strings.Contains(src, bad) {
				t.Errorf("%s: %q", name, bad)
			}
		}
	}
	s := string(css)
	if !strings.Contains(s, "@media (prefers-reduced-motion:reduce){") || !strings.Contains(s, ".pop,.toast{transform:none!important}") {
		t.Error("reduced motion: the moving surfaces stop moving")
	}
	// every duration of the stylesheet is at most 300 ms (the skeleton's pulse and the countdown ring are not UI motion)
	for _, m := range regexp.MustCompile(`(?:transition|animation)[^;}]*?(\d*\.?\d+)(ms|s)\b`).FindAllStringSubmatch(s, -1) {
		v := m[1]
		if strings.Contains(m[0], "skel") || strings.Contains(m[0], "pulse") || strings.Contains(m[0], "stroke-dashoffset") || strings.Contains(m[0], "fresh") {
			continue
		}
		n := atof(v)
		if m[2] == "s" {
			n *= 1000
		}
		if n > 300 {
			t.Errorf("a UI duration over 300 ms: %s", m[0])
		}
	}
	j := string(js)
	for _, want := range []string{"function morph(", "function reveal(", "function toggleDetails(", "function skeleton(", "calmMotion", "prefers-reduced-motion"} {
		if !strings.Contains(j, want) {
			t.Errorf("the motion section lacks %s", want)
		}
	}
	// animated properties in the script: transform and opacity, plus height for the two disclosures; never the ones that
	// trigger layout and paint
	for i, line := range strings.Split(j, "\n") {
		if !strings.Contains(line, "animate(") && !strings.Contains(line, "frames(") && !strings.Contains(line, ".animate([") {
			continue
		}
		if m := regexp.MustCompile(`\{ ?(width|left|top|right|bottom|margin\w*|padding\w*|background\w*|color|filter): `).FindString(line); m != "" {
			t.Errorf("app.js:%d animates %s", i+1, m)
		}
	}
}

func atof(s string) float64 {
	n, frac, div, seenDot := 0.0, 0.0, 1.0, false
	for _, c := range s {
		switch {
		case c == '.':
			seenDot = true
		case seenDot:
			div *= 10
			frac = frac*10 + float64(c-'0')
		default:
			n = n*10 + float64(c-'0')
		}
	}
	return n + frac/div
}

// The gate's pages hand over to one another: where cross-document view transitions exist the mark glides to its place on
// the next page and the rest crossfades, the press answers at once, and reduced motion keeps the crossfade only. Only
// the landing page has a script (the Space key), admitted by its hash.
func TestGatePagesHandOverAndAnswerThePress(t *testing.T) {
	e := newEnv(t)
	p := e.rt.st.eff().Pages
	for name, d := range map[string]pageData{
		"landing": {Host: "stats.example.com", Action: "#"},
		"waiting": {Host: "stats.example.com", Code: "47", ReqID: "3b241101-e2bb-4255-8caf-4136c566a962"},
		"refused": {Host: "stats.example.com", Denied: true, ReqID: "3b241101-e2bb-4255-8caf-4136c566a962"},
	} {
		body, csp := p.render(d, time.Unix(1_700_000_000, 0))
		page := string(body)
		for _, want := range []string{"@view-transition{navigation:auto}", "img{view-transition-name:mark}", "button:active{transform:scale(.96)", "::view-transition-group(mark){animation:none}"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s lacks %s", name, want)
			}
		}
		hasScript := strings.Contains(page, "<script")
		if name == "landing" {
			if !hasScript || !strings.Contains(csp, "script-src "+pressScriptHash) || strings.Contains(csp, "unsafe") {
				t.Errorf("landing: the press script must be admitted by its hash only: %s", csp)
			}
		} else if hasScript || strings.Contains(csp, "script-src") {
			t.Errorf("%s: no script", name)
		}
		if strings.Contains(page, "transition:all") || strings.Contains(page, "ease-in ") {
			t.Errorf("%s: motion rules", name)
		}
	}
}
