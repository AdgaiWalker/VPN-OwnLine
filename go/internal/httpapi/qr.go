package httpapi

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"strings"
)

// Pure-Go QR Code (byte mode, error correction level M, versions 1..40).
// Implemented against ISO/IEC 18004 with zero external dependencies or host binaries,
// so /api/qr always encodes the current subscription URL accurately.

var (
	qrExpTable [512]byte
	qrLogTable [256]byte
)

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		qrExpTable[i] = byte(x)
		qrLogTable[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		qrExpTable[i] = qrExpTable[i-255]
	}
}

func qrGFMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return qrExpTable[int(qrLogTable[a])+int(qrLogTable[b])]
}

func qrRSGenerator(degree int) []byte {
	g := []byte{1}
	for i := 0; i < degree; i++ {
		ng := make([]byte, len(g)+1)
		f := qrExpTable[i]
		for j, c := range g {
			ng[j] ^= c
			ng[j+1] ^= qrGFMul(c, f)
		}
		g = ng
	}
	return g
}

func qrRSEncode(data []byte, ecLen int) []byte {
	gen := qrRSGenerator(ecLen)
	rem := make([]byte, ecLen)
	for _, d := range data {
		factor := d ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		if factor == 0 {
			continue
		}
		for j := 0; j < ecLen; j++ {
			rem[j] ^= qrGFMul(gen[j+1], factor)
		}
	}
	return rem
}

func qrDataCodewords(v int) int {
	total := 0
	for _, b := range qrRSBlocksM[v] {
		total += b[0] * b[2]
	}
	return total
}

func qrCountBits(v int) int {
	if v >= 10 {
		return 16
	}
	return 8
}

// qrPayloadCapacity is the maximum byte-mode payload for version v at level M.
func qrPayloadCapacity(v int) int {
	if v < 1 || v > 40 {
		return 0
	}
	return (qrDataCodewords(v)*8 - 4 - qrCountBits(v)) / 8
}

func qrChooseVersion(n int) (int, error) {
	for v := 1; v <= 40; v++ {
		if qrPayloadCapacity(v) >= n {
			return v, nil
		}
	}
	return 0, errors.New("qr payload exceeds maximum capacity")
}

func qrBitLen(x int) int {
	n := 0
	for x != 0 {
		n++
		x >>= 1
	}
	return n
}

func qrBCHTypeInfo(data int) int {
	d := data << 10
	for qrBitLen(d)-qrBitLen(0x537) >= 0 {
		d ^= 0x537 << uint(qrBitLen(d)-qrBitLen(0x537))
	}
	return ((data << 10) | d) ^ 0x5412
}

func qrBCHTypeNumber(v int) int {
	d := v << 12
	for qrBitLen(d)-qrBitLen(0x1f25) >= 0 {
		d ^= 0x1f25 << uint(qrBitLen(d)-qrBitLen(0x1f25))
	}
	return (v << 12) | d
}

func qrMaskBit(mask, r, c int) bool {
	switch mask {
	case 0:
		return (r+c)%2 == 0
	case 1:
		return r%2 == 0
	case 2:
		return c%3 == 0
	case 3:
		return (r+c)%3 == 0
	case 4:
		return (r/2+c/3)%2 == 0
	case 5:
		return (r*c)%2+(r*c)%3 == 0
	case 6:
		return ((r*c)%2+(r*c)%3)%2 == 0
	case 7:
		return ((r+c)%2+(r*c)%3)%2 == 0
	}
	return false
}

// qrEncodeMatrix builds the raw module boolean matrix (row-major, true = dark) without quiet zone.
func qrEncodeMatrix(payload []byte) ([][]bool, error) {
	v, err := qrChooseVersion(len(payload))
	if err != nil {
		return nil, err
	}
	size := 17 + 4*v
	dataCw := qrDataCodewords(v)

	// Bit stream: mode indicator (byte) + character count + payload + terminator + padding.
	bits := make([]bool, 0, dataCw*8)
	addBits := func(val uint32, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, (val>>uint(i))&1 == 1)
		}
	}
	addBits(0x4, 4)
	addBits(uint32(len(payload)), qrCountBits(v))
	for _, b := range payload {
		addBits(uint32(b), 8)
	}
	capBits := dataCw * 8
	terminator := 4
	if capBits-len(bits) < terminator {
		terminator = capBits - len(bits)
	}
	for i := 0; i < terminator; i++ {
		bits = append(bits, false)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, false)
	}
	codewords := make([]byte, 0, dataCw)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			b <<= 1
			if bits[i+j] {
				b |= 1
			}
		}
		codewords = append(codewords, b)
	}
	pad := []byte{0xEC, 0x11}
	for i := 0; len(codewords) < dataCw; i++ {
		codewords = append(codewords, pad[i%2])
	}

	// Split into RS blocks, compute EC, then interleave.
	type block struct {
		data []byte
		ec   []byte
	}
	blocks := make([]block, 0)
	pos := 0
	maxData := 0
	ecLen := 0
	for _, spec := range qrRSBlocksM[v] {
		count, total, dlen := spec[0], spec[1], spec[2]
		ecLen = total - dlen
		for i := 0; i < count; i++ {
			d := append([]byte(nil), codewords[pos:pos+dlen]...)
			pos += dlen
			blocks = append(blocks, block{data: d, ec: qrRSEncode(d, ecLen)})
			if dlen > maxData {
				maxData = dlen
			}
		}
	}
	final := make([]byte, 0, dataCw+len(blocks)*ecLen)
	for i := 0; i < maxData; i++ {
		for _, b := range blocks {
			if i < len(b.data) {
				final = append(final, b.data[i])
			}
		}
	}
	for i := 0; i < ecLen; i++ {
		for _, b := range blocks {
			final = append(final, b.ec[i])
		}
	}

	// Function module layout.
	mod := make([][]bool, size)
	fn := make([][]bool, size)
	for y := range mod {
		mod[y] = make([]bool, size)
		fn[y] = make([]bool, size)
	}
	setFn := func(x, y int, dark bool) {
		if x < 0 || y < 0 || x >= size || y >= size {
			return
		}
		mod[y][x] = dark
		fn[y][x] = true
	}
	abs := func(n int) int {
		if n < 0 {
			return -n
		}
		return n
	}
	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				d := abs(dx)
				if abs(dy) > d {
					d = abs(dy)
				}
				setFn(cx+dx, cy+dy, d != 2 && d != 4)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(size-4, 3)
	drawFinder(3, size-4)
	for i := 8; i < size-8; i++ {
		setFn(i, 6, i%2 == 0)
		setFn(6, i, i%2 == 0)
	}
	centers := qrAlignCenters[v]
	last := len(centers) - 1
	for i, cy := range centers {
		for j, cx := range centers {
			if (i == 0 && j == 0) || (i == 0 && j == last) || (i == last && j == 0) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					d := abs(dx)
					if abs(dy) > d {
						d = abs(dy)
					}
					setFn(cx+dx, cy+dy, d != 1)
				}
			}
		}
	}
	// Reserve format info areas plus the fixed dark module.
	formatPositions := make([][2]int, 0, 30)
	for i := 0; i < 15; i++ {
		var x, y int
		if i < 6 {
			x, y = 8, i
		} else if i < 8 {
			x, y = 8, i+1
		} else {
			x, y = 8, size-15+i
		}
		formatPositions = append(formatPositions, [2]int{x, y})
		setFn(x, y, false)
	}
	for i := 0; i < 15; i++ {
		var x, y int
		if i < 8 {
			x, y = size-1-i, 8
		} else if i < 9 {
			x, y = 15-i, 8
		} else {
			x, y = 14-i, 8
		}
		formatPositions = append(formatPositions, [2]int{x, y})
		setFn(x, y, false)
	}
	setFn(8, size-8, true)

	if v >= 7 {
		vbits := qrBCHTypeNumber(v)
		for i := 0; i < 18; i++ {
			dark := (vbits>>uint(i))&1 == 1
			setFn(size-11+i%3, i/3, dark)
			setFn(i/3, size-11+i%3, dark)
		}
	}

	// Place data bits in zigzag columns, skipping function modules.
	bitIdx := 0
	totalBits := len(final) * 8
	inc := -1
	row := size - 1
	for col := size - 1; col > 0; col -= 2 {
		c0 := col
		if c0 <= 6 {
			c0--
		}
		for {
			for _, c := range []int{c0, c0 - 1} {
				if fn[row][c] {
					continue
				}
				dark := false
				if bitIdx < totalBits {
					dark = (final[bitIdx/8]>>uint(7-bitIdx%8))&1 == 1
				}
				mod[row][c] = dark
				bitIdx++
			}
			row += inc
			if row < 0 || row >= size {
				row -= inc
				inc = -inc
				break
			}
		}
	}

	// Evaluate masks and pick the lowest penalty.
	bestMask := 0
	bestPenalty := math.MaxInt
	var best [][]bool
	for mask := 0; mask < 8; mask++ {
		cand := make([][]bool, size)
		for y := range cand {
			cand[y] = make([]bool, size)
			copy(cand[y], mod[y])
		}
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if !fn[y][x] && qrMaskBit(mask, y, x) {
					cand[y][x] = !cand[y][x]
				}
			}
		}
		fbits := qrBCHTypeInfo(mask) // level M => 00
		for i := 0; i < 15; i++ {
			dark := (fbits>>uint(i))&1 == 1
			p1 := formatPositions[i]
			p2 := formatPositions[15+i]
			cand[p1[1]][p1[0]] = dark
			cand[p2[1]][p2[0]] = dark
		}
		pen := qrPenalty(cand)
		if pen < bestPenalty {
			bestPenalty = pen
			bestMask = mask
			best = cand
		}
	}
	_ = bestMask
	return best, nil
}

func qrPenalty(m [][]bool) int {
	n := len(m)
	penalty := 0
	// Rule 1 & 3: horizontal and vertical runs / finder-like patterns.
	pattern1 := []bool{true, false, true, true, true, false, true, false, false, false, false} // 10111010000
	pattern2 := []bool{false, false, false, false, true, false, true, true, true, false, true}
	checkLine := func(get func(int) bool) {
		run := 1
		for i := 1; i < n; i++ {
			if get(i) == get(i-1) {
				run++
				if run == 5 {
					penalty += 3
				} else if run > 5 {
					penalty++
				}
			} else {
				run = 1
			}
		}
		line := make([]bool, n)
		for i := 0; i < n; i++ {
			line[i] = get(i)
		}
		for i := 0; i+11 <= n; i++ {
			match1, match2 := true, true
			for j := 0; j < 11; j++ {
				if line[i+j] != pattern1[j] {
					match1 = false
				}
				if line[i+j] != pattern2[j] {
					match2 = false
				}
				if !match1 && !match2 {
					break
				}
			}
			if match1 {
				penalty += 40
			}
			if match2 {
				penalty += 40
			}
		}
	}
	for y := 0; y < n; y++ {
		y := y
		checkLine(func(x int) bool { return m[y][x] })
	}
	for x := 0; x < n; x++ {
		x := x
		checkLine(func(y int) bool { return m[y][x] })
	}
	// Rule 2: 2x2 blocks.
	for y := 0; y < n-1; y++ {
		for x := 0; x < n-1; x++ {
			c := m[y][x]
			if m[y][x+1] == c && m[y+1][x] == c && m[y+1][x+1] == c {
				penalty += 3
			}
		}
	}
	// Rule 4: dark/light balance.
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if m[y][x] {
				dark++
			}
		}
	}
	total := n * n
	k := 0
	if total > 0 {
		pct := float64(dark) * 100 / float64(total)
		k = int(math.Abs(pct-50) / 5)
	}
	penalty += k * 10
	return penalty
}

// renderQRPNG encodes payload as a scannable QR PNG using the pure-Go encoder.
func renderQRPNG(payload string) ([]byte, error) {
	mat, err := qrEncodeMatrix([]byte(payload))
	if err != nil {
		return nil, err
	}
	const scale = 8
	const quiet = 4
	modules := len(mat)
	dim := (modules + quiet*2) * scale
	img := image.NewGray(image.Rect(0, 0, dim, dim))
	white := color.Gray{Y: 255}
	black := color.Gray{Y: 0}
	for y := 0; y < dim; y++ {
		for x := 0; x < dim; x++ {
			img.SetGray(x, y, white)
		}
	}
	for gy := 0; gy < modules; gy++ {
		for gx := 0; gx < modules; gx++ {
			if !mat[gy][gx] {
				continue
			}
			px := (gx + quiet) * scale
			py := (gy + quiet) * scale
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetGray(px+dx, py+dy, black)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) handleGetQR(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawURL := strings.TrimSpace(q.Get("url"))
	if rawURL == "" {
		rawURL = strings.TrimSpace(q.Get("data"))
	}
	if rawURL == "" {
		_, _, rawURL = s.buildSubURL(r.Host)
	}
	pngBytes, err := renderQRPNG(rawURL)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}
