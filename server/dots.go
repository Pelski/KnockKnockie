package main

import "crypto/sha256"

// dotCells says which of the nine cells (0..8, row-major) are lit for each digit of a request's code.
// The cells are shuffled (Fisher-Yates, driven by SHA-256 of "<requestId>:<digitIndex>") and the first d are lit, so
// the picture is fixed per request. The waiting page and the apps use this exact algorithm.
func dotCells(requestID, code string) [][]int {
	out := make([][]int, 0, len(code))
	for i := 0; i < len(code); i++ {
		d := int(code[i] - '0')
		if d < 0 || d > 9 {
			d = 0
		}
		seed := sha256.Sum256([]byte(requestID + ":" + itoa(i)))
		cells := [9]int{0, 1, 2, 3, 4, 5, 6, 7, 8}
		for k := 8; k >= 1; k-- {
			j := int(seed[k]) % (k + 1)
			cells[k], cells[j] = cells[j], cells[k]
		}
		out = append(out, append([]int{}, cells[:d]...))
	}
	return out
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}

// scatter derives, per request, the pattern of the refused page: for each of the 18 dots (two squares of nine) a cycle
// length of 7-15 s and a phase inside it, so the dots light and fade on schedules of their own, and a sparse static
// pattern (about four dots) for visitors who ask for reduced motion. It depends on the request id only, so a reload
// shows the same page; it carries nothing of the code.
func scatter(requestID string) (cycle [18]int, phase [18]int, lit [18]bool) {
	for i := 0; i < 18; i++ {
		s := sha256.Sum256([]byte(requestID + "|scatter|" + itoa(i)))
		cycle[i] = 70 + int(s[0])*80/256                 // tenths of a second: 7.0 - 14.9 s
		phase[i] = (int(s[1])<<8 | int(s[2])) % cycle[i] // tenths of a second
		lit[i] = s[3]%9 < 2                              // about two in nine
	}
	return
}

func scatterLit(requestID string) [18]bool {
	_, _, lit := scatter(requestID)
	return lit
}

// scatterStyle is the per-dot part of the refused page's style: one rule per dot. The phase follows the clock, so the
// page that reloads itself every few seconds carries on where the last one was instead of starting over.
func scatterStyle(requestID string, nowMs int64) string {
	cycle, phase, _ := scatter(requestID)
	var b []byte
	for i := 0; i < 18; i++ {
		b = append(b, ".g:nth-child("...)
		b = append(b, itoa(i/9+1)...)
		b = append(b, ") i:nth-child("...)
		b = append(b, itoa(i%9+1)...)
		b = append(b, "){animation-duration:"...)
		b = append(b, tenths(cycle[i])...)
		b = append(b, "s;animation-delay:-"...)
		b = append(b, tenths(int((nowMs/100+int64(phase[i]))%int64(cycle[i])))...)
		b = append(b, "s}"...)
	}
	return string(b)
}

// tenths writes a count of tenths of a second as seconds with one decimal.
func tenths(n int) string { return itoa(n/10) + "." + itoa(n%10) }
