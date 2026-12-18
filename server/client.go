package main

import (
	"regexp"
	"strings"
	"sync"
)

// client is what a User-Agent says, in words for the approval screen: browser, operating system and device, each
// empty when the header does not say. Tools and crawlers are named by Browser and carry no system or device. The header
// is attacker-controlled: it is cut before any pattern runs, and only names from the lists below come out, never text
// taken from the header itself (except the name of an unlisted ...bot).
type client struct {
	Browser *string `json:"browser"`
	System  *string `json:"system"`
	Device  *string `json:"device"`
}

const maxUAParse = 512

type namedPattern struct {
	re   *regexp.Regexp
	name string
}

func patterns(l ...[2]string) []namedPattern {
	out := make([]namedPattern, len(l))
	for i, p := range l {
		out[i] = namedPattern{regexp.MustCompile(p[0]), p[1]}
	}
	return out
}

var (
	toolPatterns = patterns(
		[2]string{`(?i)\bcurl/`, "curl"}, [2]string{`(?i)\bwget/`, "Wget"}, [2]string{`(?i)\bpython-requests/`, "python-requests"},
		[2]string{`(?i)\bpython-urllib`, "python-urllib"}, [2]string{`(?i)\baiohttp/`, "aiohttp"}, [2]string{`(?i)\bhttpx/`, "httpx"},
		[2]string{`(?i)\bGo-http-client/`, "Go-http-client"}, [2]string{`(?i)\bokhttp/`, "okhttp"}, [2]string{`(?i)\baxios/`, "axios"},
		[2]string{`(?i)\bnode-fetch\b|\bundici\b`, "Node.js"}, [2]string{`(?i)\blibwww-perl/`, "libwww-perl"},
		[2]string{`(?i)\bPostmanRuntime/`, "Postman"}, [2]string{`^Java/`, "Java"}, [2]string{`(?i)\bApache-HttpClient/`, "Apache HttpClient"},
		[2]string{`(?i)\bScrapy/`, "Scrapy"}, [2]string{`(?i)\bzgrab\b`, "zgrab"}, [2]string{`(?i)\bmasscan\b`, "masscan"},
		[2]string{`(?i)\bNmap\b`, "Nmap"}, [2]string{`(?i)\bnuclei\b`, "Nuclei"}, [2]string{`(?i)\bSecurityScanner\b|\bCensysInspect\b`, "Censys"},
	)
	browserPatterns = patterns(
		[2]string{`\bEdg(?:e|A|iOS)?/`, "Edge"}, [2]string{`\bOPR/|\bOpera\b`, "Opera"}, [2]string{`\bSamsungBrowser/`, "Samsung Internet"},
		[2]string{`\bVivaldi/`, "Vivaldi"}, [2]string{`\bFirefox/|\bFxiOS/`, "Firefox"}, [2]string{`\bDuckDuckGo/`, "DuckDuckGo"},
		[2]string{`\b(?:Chrome|CriOS|Chromium)/`, "Chrome"}, [2]string{`\bSafari/`, "Safari"}, [2]string{`\bMSIE |\bTrident/`, "Internet Explorer"},
	)
	crawlerRe = regexp.MustCompile(`(?i)\b([A-Za-z][\w-]*?(?:bot|crawler|spider))\b`)
	iosRe     = regexp.MustCompile(`\b(iPhone|iPad|iPod)\b`)
	iosVerRe  = regexp.MustCompile(`\bOS (\d+)[_.]`)
	androidRe = regexp.MustCompile(`\bAndroid(?: (\d+))?`)
	mobileRe  = regexp.MustCompile(`\bMobile\b`)
	crosRe    = regexp.MustCompile(`\bCrOS\b`)
	winRe     = regexp.MustCompile(`\bWindows\b`)
	macRe     = regexp.MustCompile(`\bMacintosh\b|\bMac OS X\b`)
	linuxRe   = regexp.MustCompile(`\bLinux\b|\bX11\b`)
)

func sp(s string) *string { return &s }

// uaCache remembers parsed user agents: the same few browsers knock again and again, and the state call parses up to
// 250 of them. It is bounded; when full, an arbitrary half goes.
var uaCache = struct {
	sync.Mutex
	m map[string]client
}{m: map[string]client{}}

const uaCacheSize = 1024

func clientOf(userAgent string) client {
	if len(userAgent) > maxUAParse {
		userAgent = strings.ToValidUTF8(userAgent[:maxUAParse], "")
	}
	uaCache.Lock()
	c, ok := uaCache.m[userAgent]
	uaCache.Unlock()
	if ok {
		return c
	}
	c = parseClient(userAgent)
	uaCache.Lock()
	if len(uaCache.m) >= uaCacheSize {
		n := 0
		for k := range uaCache.m {
			delete(uaCache.m, k)
			if n++; n >= uaCacheSize/2 {
				break
			}
		}
	}
	uaCache.m[userAgent] = c
	uaCache.Unlock()
	return c
}

func parseClient(userAgent string) client {
	var c client
	if strings.TrimSpace(userAgent) == "" {
		return c
	}
	for _, p := range toolPatterns {
		if p.re.MatchString(userAgent) {
			c.Browser = sp(p.name)
			return c
		}
	}
	if m := crawlerRe.FindStringSubmatch(userAgent); m != nil {
		name := m[1]
		if len(name) > 32 {
			name = name[:32] // the one piece of text taken from the header: keep it short
		}
		c.Browser = sp(strings.ToUpper(name[:1]) + name[1:])
		return c
	}
	for _, p := range browserPatterns {
		if p.re.MatchString(userAgent) {
			c.Browser = sp(p.name)
			break
		}
	}
	if m := iosRe.FindStringSubmatch(userAgent); m != nil {
		c.System, c.Device = sp("iOS"), sp(m[1])
		if v := iosVerRe.FindStringSubmatch(userAgent); v != nil {
			c.System = sp("iOS " + v[1])
		}
		return c
	}
	if m := androidRe.FindStringSubmatch(userAgent); m != nil {
		c.System = sp("Android")
		if m[1] != "" {
			c.System = sp("Android " + m[1])
		}
		c.Device = sp("Android tablet")
		if mobileRe.MatchString(userAgent) {
			c.Device = sp("Android phone")
		}
		return c
	}
	switch {
	case crosRe.MatchString(userAgent):
		c.System = sp("ChromeOS")
	case winRe.MatchString(userAgent):
		c.System = sp("Windows")
	case macRe.MatchString(userAgent):
		c.System, c.Device = sp("macOS"), sp("Mac")
	case linuxRe.MatchString(userAgent):
		c.System = sp("Linux")
	}
	return c
}

// label is the client in a few words for a notification: browser, then the device (or the system when there is no
// device): "Safari, iPhone". Empty when nothing is known.
func (c client) label() string {
	var parts []string
	if c.Browser != nil {
		parts = append(parts, *c.Browser)
	}
	if c.Device != nil {
		parts = append(parts, *c.Device)
	} else if c.System != nil {
		parts = append(parts, *c.System)
	}
	return strings.Join(parts, ", ")
}
