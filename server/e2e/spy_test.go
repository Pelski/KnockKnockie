//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"
)

// gateSpy stands where the proxy expects the gate, records what the proxy handed over, and forwards to the real gate
// unchanged. It is how the e2e shows what each real proxy tells the gate about a path.
type gateSpy struct {
	mu   sync.Mutex
	seen []spied
	c    *http.Client
	to   string
}

type spied struct {
	method, target string      // the request to the gate: its method and request target
	header         http.Header // what the proxy sent (X-Forwarded-Uri, X-Original-URL, ...)
}

func newGateSpy(t *testing.T, addr, backend string) *gateSpy {
	g := &gateSpy{to: backend, c: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("spy listen %s: %v", addr, err)
	}
	srv := &http.Server{Handler: g}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return g
}

func (g *gateSpy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.seen = append(g.seen, spied{r.Method, r.RequestURI, r.Header.Clone()})
	g.mu.Unlock()
	req, _ := http.NewRequest(r.Method, "http://"+g.to+r.RequestURI, bytes.NewReader(body))
	req.Header = r.Header.Clone()
	req.Host = r.Host
	res, err := g.c.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	for k, v := range res.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}

func (g *gateSpy) mark() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.seen)
}

func (g *gateSpy) since(i int) []spied {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]spied{}, g.seen[i:]...)
}

// uri is the path-and-query the gate was told about: the first of the headers it reads.
func (s spied) uri() string {
	for _, h := range []string{"X-Forwarded-Uri", "X-KK-Uri"} {
		if v := s.header.Get(h); v != "" {
			return v
		}
	}
	if v := s.header.Get("X-Original-URL"); v != "" {
		if i := strings.Index(v, "://"); i >= 0 {
			if j := strings.Index(v[i+3:], "/"); j >= 0 {
				return v[i+3+j:]
			}
		}
	}
	return ""
}

// rawSend sends one request with a request line exactly as given (a Go client would clean or refuse several of these
// targets, and drops everything after a "#"). Behind a proxy it goes to the proxy; in direct mode the test plays the
// proxy through visitor.send.
func (v *visitor) rawSend(method, target string, extra map[string]string) result {
	v.s.t.Helper()
	s := v.s
	if s.proxyURL == "" {
		return v.send(method, target, extra, nil)
	}
	u := strings.TrimPrefix(s.proxyURL, "http://")
	conn, err := net.DialTimeout("tcp", u, 5*time.Second)
	if err != nil {
		s.t.Fatal(err)
	}
	defer conn.Close()
	var b strings.Builder
	b.WriteString(method + " " + target + " HTTP/1.1\r\nHost: " + v.host + "\r\nUser-Agent: " + v.ua + "\r\nConnection: close\r\n")
	if c := v.cookieHeader(); c != "" {
		b.WriteString("Cookie: " + c + "\r\n")
	}
	for k, val := range extra {
		b.WriteString(k + ": " + val + "\r\n")
	}
	if method == "POST" {
		b.WriteString("Content-Length: 0\r\n")
	}
	b.WriteString("\r\n")
	conn.Write([]byte(b.String()))
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufioReader(conn), nil)
	if err != nil {
		return result{Code: 0, Header: http.Header{}}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	res := result{Code: resp.StatusCode, Header: resp.Header, Body: string(body)}
	res.Upstream = strings.HasPrefix(res.Body, "upstream: ")
	v.absorb(res)
	return res
}

// resolved reads a path the way a plain router would: percent-decoded once, dot segments resolved, case folded.
func resolved(p string) string {
	if i := strings.IndexAny(p, "?"); i >= 0 {
		p = p[:i]
	}
	d := p
	if x, ok := unescape(p); ok {
		d = x
	}
	d = strings.ReplaceAll(d, "\\", "/")
	if i := strings.IndexAny(d, ";#"); i >= 0 { // a parameter or a fragment: some servers cut it, the rest is still resolved
		if strings.Contains(d[i:], "/") {
			d = d[:i] + d[i+strings.Index(d[i:], "/"):]
		} else {
			d = d[:i]
		}
	}
	return strings.ToLower(path.Clean("/" + d))
}

func unescape(s string) (string, bool) {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b = append(b, s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		h, ok1 := hexv(s[i+1])
		l, ok2 := hexv(s[i+2])
		if !ok1 || !ok2 {
			return "", false
		}
		b = append(b, h<<4|l)
		i += 2
	}
	return string(b), true
}

func hexv(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func bufioReader(c net.Conn) *bufio.Reader { return bufio.NewReader(c) }
