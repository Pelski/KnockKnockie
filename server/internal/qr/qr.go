// Package qr is a small QR code encoder: byte mode, error correction level M, versions 1 to 40, standard library
// only. It exists so the server can draw the pairing link in a terminal.
package qr

import (
	"errors"
	"fmt"
	"strings"
)

// ecM describes level M per version: error correction codewords per block, then (blocks, data codewords per block)
// for the first and second group of blocks.
var ecM = [41][5]int{
	{},
	{10, 1, 16, 0, 0}, {16, 1, 28, 0, 0}, {26, 1, 44, 0, 0}, {18, 2, 32, 0, 0}, {24, 2, 43, 0, 0},
	{16, 4, 27, 0, 0}, {18, 4, 31, 0, 0}, {22, 2, 38, 2, 39}, {22, 3, 36, 2, 37}, {26, 4, 43, 1, 44},
	{30, 1, 50, 4, 51}, {22, 6, 36, 2, 37}, {22, 8, 37, 1, 38}, {24, 4, 40, 5, 41}, {24, 5, 41, 5, 42},
	{28, 7, 45, 3, 46}, {28, 10, 46, 1, 47}, {26, 9, 43, 4, 44}, {26, 3, 44, 11, 45}, {26, 3, 41, 13, 42},
	{26, 17, 42, 0, 0}, {28, 17, 46, 0, 0}, {28, 4, 47, 14, 48}, {28, 6, 45, 14, 46}, {28, 8, 47, 13, 48},
	{28, 19, 46, 4, 47}, {28, 22, 45, 3, 46}, {28, 3, 45, 23, 46}, {28, 21, 45, 7, 46}, {28, 19, 47, 10, 48},
	{28, 2, 46, 29, 47}, {28, 10, 46, 23, 47}, {28, 14, 46, 21, 47}, {28, 14, 46, 23, 47}, {28, 12, 47, 26, 48},
	{28, 6, 47, 34, 48}, {28, 29, 46, 14, 47}, {28, 13, 46, 32, 47}, {28, 40, 47, 7, 48}, {28, 18, 47, 31, 48},
}

// ErrTooLong is returned when the text does not fit in version 40.
var ErrTooLong = errors.New("qr: text too long")

func dataCodewords(v int) int {
	e := ecM[v]
	return e[1]*e[2] + e[3]*e[4]
}

// rawCodewords is the number of codewords (data and error correction) a version holds, from its geometry.
func rawCodewords(v int) int {
	n := (16*v+128)*v + 64
	if v >= 2 {
		a := v/7 + 2
		n -= (25*a-10)*a - 55
		if v >= 7 {
			n -= 36
		}
	}
	return n / 8
}

// Capacity is the longest byte string version v holds at level M.
func Capacity(v int) int {
	bits := dataCodewords(v)*8 - 4
	if v < 10 {
		bits -= 8
	} else {
		bits -= 16
	}
	return bits / 8
}

// Encode returns the module matrix (true = dark) of the smallest version that holds text.
func Encode(text string) ([][]bool, error) {
	v := 0
	for c := 1; c <= 40; c++ {
		if len(text) <= Capacity(c) {
			v = c
			break
		}
	}
	if v == 0 {
		return nil, ErrTooLong
	}
	return encodeVersion(text, v), nil
}

type bitBuf struct {
	b []byte
	n int
}

func (w *bitBuf) put(val uint, bits int) {
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if val>>uint(i)&1 == 1 {
			w.b[w.n/8] |= 0x80 >> uint(w.n%8)
		}
		w.n++
	}
}

func encodeVersion(text string, v int) [][]bool {
	var w bitBuf
	w.put(0b0100, 4)
	if v < 10 {
		w.put(uint(len(text)), 8)
	} else {
		w.put(uint(len(text)), 16)
	}
	for i := 0; i < len(text); i++ {
		w.put(uint(text[i]), 8)
	}
	capBits := dataCodewords(v) * 8
	w.put(0, min(4, capBits-w.n))
	for w.n%8 != 0 {
		w.put(0, 1)
	}
	for pad := byte(0xEC); len(w.b) < dataCodewords(v); pad ^= 0xEC ^ 0x11 {
		w.b = append(w.b, pad)
	}
	return render(v, interleave(v, w.b))
}

// interleave splits the data into blocks, appends Reed-Solomon codewords and interleaves them.
func interleave(v int, data []byte) []byte {
	e := ecM[v]
	nBlocks := e[1] + e[3]
	gen := rsGenerator(e[0])
	blocks := make([][]byte, 0, nBlocks)
	ecs := make([][]byte, 0, nBlocks)
	k := 0
	for i := 0; i < nBlocks; i++ {
		n := e[2]
		if i >= e[1] {
			n = e[4]
		}
		blk := data[k : k+n]
		k += n
		blocks = append(blocks, blk)
		ecs = append(ecs, rsRemainder(blk, gen))
	}
	out := make([]byte, 0, rawCodewords(v))
	for i := 0; i < max(e[2], e[4]); i++ {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := 0; i < e[0]; i++ {
		for _, b := range ecs {
			out = append(out, b[i])
		}
	}
	return out
}

// ---- Reed-Solomon over GF(256), polynomial 0x11D ----

var gfExp [512]byte
var gfLog [256]int

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[gfLog[a]+gfLog[b]]
}

// rsGenerator returns the generator polynomial of the given degree without its leading 1 coefficient.
func rsGenerator(degree int) []byte {
	g := make([]byte, degree)
	g[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := 0; j < degree; j++ {
			g[j] = gfMul(g[j], root)
			if j+1 < degree {
				g[j] ^= g[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return g
}

func rsRemainder(data, gen []byte) []byte {
	rem := make([]byte, len(gen))
	for _, b := range data {
		f := b ^ rem[0]
		copy(rem, rem[1:])
		rem[len(rem)-1] = 0
		for i, c := range gen {
			rem[i] ^= gfMul(c, f)
		}
	}
	return rem
}

// ---- the matrix ----

type matrix struct {
	size int
	mod  [][]bool
	fn   [][]bool // function modules: not data, never masked
}

func newMatrix(v int) *matrix {
	n := 17 + 4*v
	m := &matrix{size: n, mod: make([][]bool, n), fn: make([][]bool, n)}
	for i := range m.mod {
		m.mod[i] = make([]bool, n)
		m.fn[i] = make([]bool, n)
	}
	return m
}

func (m *matrix) set(x, y int, dark bool) {
	m.mod[y][x] = dark
	m.fn[y][x] = true
}

func alignPositions(v int) []int {
	if v == 1 {
		return nil
	}
	n := v/7 + 2
	step := 26
	if v != 32 {
		step = (v*4 + n*2 + 1) / (n*2 - 2) * 2
	}
	pos := make([]int, n)
	pos[0] = 6
	for i, p := n-1, v*4+10; i >= 1; i, p = i-1, p-step {
		pos[i] = p
	}
	return pos
}

func (m *matrix) finder(cx, cy int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			x, y := cx+dx, cy+dy
			if x < 0 || y < 0 || x >= m.size || y >= m.size {
				continue
			}
			d := max(abs(dx), abs(dy))
			m.set(x, y, d != 2 && d != 4)
		}
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

func (m *matrix) formatBits(mask int) {
	data := 0<<3 | mask // level M is 00
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>uint(i)&1 == 1 }
	for i := 0; i <= 5; i++ {
		m.set(8, i, bit(i))
	}
	m.set(8, 7, bit(6))
	m.set(8, 8, bit(7))
	m.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		m.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		m.set(m.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		m.set(8, m.size-15+i, bit(i))
	}
	m.set(8, m.size-8, true)
}

func (m *matrix) versionBits(v int) {
	if v < 7 {
		return
	}
	rem := v
	for i := 0; i < 12; i++ {
		rem = rem<<1 ^ (rem>>11)*0x1F25
	}
	bits := v<<12 | rem
	for i := 0; i < 18; i++ {
		b := bits>>uint(i)&1 == 1
		a, c := m.size-11+i%3, i/3
		m.set(a, c, b)
		m.set(c, a, b)
	}
}

func masked(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

// forcedMask is for tests: it pins the mask instead of choosing by penalty.
var forcedMask = -1

func render(v int, codewords []byte) [][]bool {
	m := newMatrix(v)
	for i := 0; i < m.size; i++ {
		m.set(6, i, i%2 == 0)
		m.set(i, 6, i%2 == 0)
	}
	m.finder(3, 3)
	m.finder(m.size-4, 3)
	m.finder(3, m.size-4)
	pos := alignPositions(v)
	for i, cy := range pos {
		for j, cx := range pos {
			if i == 0 && j == 0 || i == 0 && j == len(pos)-1 || i == len(pos)-1 && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					m.set(cx+dx, cy+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	m.formatBits(0) // reserve the area; rewritten below with the chosen mask
	m.versionBits(v)

	// data, zigzag from the bottom right, two columns at a time, skipping the vertical timing column
	i := 0
	for right := m.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < m.size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				y := vert
				if (right+1)&2 == 0 {
					y = m.size - 1 - vert
				}
				if !m.fn[y][x] && i < len(codewords)*8 {
					m.mod[y][x] = codewords[i>>3]>>(7-uint(i&7))&1 == 1
					i++
				}
			}
		}
	}

	best, bestPenalty := 0, -1
	for mask := 0; mask < 8; mask++ {
		if forcedMask >= 0 && mask != forcedMask {
			continue
		}
		m.applyMask(mask)
		m.formatBits(mask)
		if p := m.penalty(); bestPenalty < 0 || p < bestPenalty {
			best, bestPenalty = mask, p
		}
		m.applyMask(mask) // undo
	}
	m.applyMask(best)
	m.formatBits(best)
	return m.mod
}

func (m *matrix) applyMask(mask int) {
	for y := 0; y < m.size; y++ {
		for x := 0; x < m.size; x++ {
			if !m.fn[y][x] && masked(mask, x, y) {
				m.mod[y][x] = !m.mod[y][x]
			}
		}
	}
}

// penalty scores a masked matrix by the four rules of the standard.
func (m *matrix) penalty() int {
	n := m.size
	score := 0
	line := func(get func(i int) bool) {
		run := 1
		for i := 1; i < n; i++ {
			if get(i) == get(i-1) {
				run++
				continue
			}
			if run >= 5 {
				score += 3 + run - 5
			}
			run = 1
		}
		if run >= 5 {
			score += 3 + run - 5
		}
		// 1:1:3:1:1 finder-like pattern with four light modules on either side
		for i := 0; i+11 <= n; i++ {
			a, b := true, true
			p1 := [11]bool{true, false, true, true, true, false, true, false, false, false, false}
			p2 := [11]bool{false, false, false, false, true, false, true, true, true, false, true}
			for k := 0; k < 11; k++ {
				c := get(i + k)
				a = a && c == p1[k]
				b = b && c == p2[k]
			}
			if a {
				score += 40
			}
			if b {
				score += 40
			}
		}
	}
	for y := 0; y < n; y++ {
		line(func(i int) bool { return m.mod[y][i] })
	}
	for x := 0; x < n; x++ {
		line(func(i int) bool { return m.mod[i][x] })
	}
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if m.mod[y][x] {
				dark++
				if x+1 < n && y+1 < n && m.mod[y][x+1] && m.mod[y+1][x] && m.mod[y+1][x+1] {
					score += 3
				}
			} else if x+1 < n && y+1 < n && !m.mod[y][x+1] && !m.mod[y+1][x] && !m.mod[y+1][x+1] {
				score += 3
			}
		}
	}
	total := n * n
	k := abs(dark*20-total*10) / total
	score += k * 10
	return score
}

// Terminal draws the matrix with a quiet zone of four modules for a terminal. Two rows of modules share one line of
// half blocks, coloured explicitly (black on white), so the code scans the same on dark and light themes.
func Terminal(m [][]bool) string {
	const quiet = 4
	n := len(m)
	at := func(x, y int) bool { // dark?
		x, y = x-quiet, y-quiet
		return x >= 0 && y >= 0 && x < n && y < n && m[y][x]
	}
	var b strings.Builder
	total := n + 2*quiet
	for y := 0; y < total; y += 2 {
		for x := 0; x < total; x++ {
			top, bottom := at(x, y), at(x, y+1)
			fg, bg := "97", "107" // light
			if top {
				fg = "30"
			}
			if bottom {
				bg = "40"
			}
			b.WriteString("\x1b[" + fg + ";" + bg + "m\u2580")
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}

// Plain draws the matrix as text: "##" per dark module, two spaces per light one, quiet zone included.
func Plain(m [][]bool) string {
	const quiet = 4
	n := len(m)
	var b strings.Builder
	for y := -quiet; y < n+quiet; y++ {
		for x := -quiet; x < n+quiet; x++ {
			if x >= 0 && y >= 0 && x < n && y < n && m[y][x] {
				b.WriteString("##")
			} else {
				b.WriteString("  ")
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// SVG renders a matrix as a self-contained SVG image (black modules on white, with the four-module quiet zone the
// standard asks for). It contains no script and no external reference, so it is safe to show as an image.
func SVG(m [][]bool) string {
	const quiet = 4
	n := len(m) + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n, n, n)
	for y, row := range m {
		x := 0
		for x < len(row) {
			if !row[x] {
				x++
				continue
			}
			start := x
			for x < len(row) && row[x] {
				x++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start+quiet, y+quiet, x-start, x-start)
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}
