package qr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The published byte-mode capacities of QR codes at error correction level M, versions 1 to 40.
var publishedCapacity = []int{14, 26, 42, 62, 84, 106, 122, 152, 180, 213, 251, 287, 331, 362, 412, 450, 504, 560, 624, 666,
	711, 779, 857, 911, 997, 1059, 1125, 1190, 1264, 1370, 1452, 1538, 1628, 1722, 1809, 1911, 1989, 2099, 2213, 2331}

func TestTablesAreConsistent(t *testing.T) {
	for v := 1; v <= 40; v++ {
		e := ecM[v]
		if got := dataCodewords(v) + (e[1]+e[3])*e[0]; got != rawCodewords(v) {
			t.Errorf("version %d: data + error correction = %d codewords, geometry says %d", v, got, rawCodewords(v))
		}
		if Capacity(v) != publishedCapacity[v-1] {
			t.Errorf("version %d: capacity %d, published %d", v, Capacity(v), publishedCapacity[v-1])
		}
	}
}

// The data codewords of "HELLO WORLD" in a 1-M symbol and their ten error correction codewords, from the
// widely published worked example of the standard.
func TestReedSolomonKnownVector(t *testing.T) {
	data := []byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17}
	want := []byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}
	got := rsRemainder(data, rsGenerator(10))
	if string(got) != string(want) {
		t.Fatalf("error correction codewords %v, want %v", got, want)
	}
}

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789:/?&=%.-_"

func generated(n, seed int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(alphabet[(i*7+seed*13+i*i)%len(alphabet)])
	}
	return b.String()
}

func hashOf(m [][]bool) string {
	var b strings.Builder
	for y, r := range m {
		if y > 0 {
			b.WriteByte('\n')
		}
		for _, v := range r {
			if v {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
	}
	h := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(h[:])
}

// Golden matrices made by an independent encoder (python-qrcode) with the mask pinned; the same codes were also
// decoded with a separate decoder (Apple CoreImage) when the vectors were made.
func TestMatchesReferenceEncoder(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Text string `json:"text"`
			Gen  *struct {
				Len  int `json:"len"`
				Seed int `json:"seed"`
			} `json:"gen"`
			Version int    `json:"version"`
			Mask    int    `json:"mask"`
			SHA     string `json:"sha256"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) < 100 {
		t.Fatalf("only %d golden cases", len(f.Cases))
	}
	defer func() { forcedMask = -1 }()
	for _, c := range f.Cases {
		text := c.Text
		if c.Gen != nil {
			text = generated(c.Gen.Len, c.Gen.Seed)
		}
		forcedMask = c.Mask
		m, err := Encode(text)
		if err != nil {
			t.Fatal(err)
		}
		if len(m) != 17+4*c.Version {
			t.Fatalf("len %d: version %d, want %d", len(text), (len(m)-17)/4, c.Version)
		}
		if got := hashOf(m); got != c.SHA {
			t.Errorf("len %d version %d mask %d: matrix differs from the reference", len(text), c.Version, c.Mask)
		}
	}
}

func TestFindersAndTiming(t *testing.T) {
	m, err := Encode("knockie://pair?u=https%3A%2F%2Fknock.example.com&t=7WQ3H6N2K9XTA4B8VYZ0C1DFGM")
	if err != nil {
		t.Fatal(err)
	}
	n := len(m)
	if n != 37 {
		t.Fatalf("size %d, want 37 (version 5)", n)
	}
	for _, o := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		for dy := 0; dy < 7; dy++ {
			for dx := 0; dx < 7; dx++ {
				ring := dx == 0 || dx == 6 || dy == 0 || dy == 6
				core := dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4
				if m[o[1]+dy][o[0]+dx] != (ring || core) {
					t.Fatalf("finder at %v is wrong at %d,%d", o, dx, dy)
				}
			}
		}
	}
	for i := 8; i < n-8; i++ {
		if m[6][i] != (i%2 == 0) || m[i][6] != (i%2 == 0) {
			t.Fatalf("timing pattern broken at %d", i)
		}
	}
	if !m[n-8][8] {
		t.Fatal("dark module missing")
	}
}

func TestTooLongAndBoundary(t *testing.T) {
	if _, err := Encode(strings.Repeat("a", 2332)); err != ErrTooLong {
		t.Fatalf("2332 bytes: %v, want ErrTooLong", err)
	}
	m, err := Encode(strings.Repeat("a", 2331))
	if err != nil || len(m) != 177 {
		t.Fatalf("2331 bytes: size %d err %v, want version 40", len(m), err)
	}
	if m, _ := Encode(strings.Repeat("a", 14)); len(m) != 21 {
		t.Fatal("14 bytes must fit version 1")
	}
	if m, _ := Encode(strings.Repeat("a", 15)); len(m) != 25 {
		t.Fatal("15 bytes must need version 2")
	}
}

func TestTerminalRendering(t *testing.T) {
	m, _ := Encode("hi")
	out := Terminal(m)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if want := (len(m) + 8 + 1) / 2; len(lines) != want {
		t.Fatalf("%d lines, want %d", len(lines), want)
	}
	if !strings.Contains(out, "\u2580") {
		t.Fatal("no half blocks")
	}
	if p := Plain(m); strings.Count(p, "\n") != len(m)+8 {
		t.Fatal("plain rendering has the wrong height")
	}
}
