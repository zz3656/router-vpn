// Package qrcode 是给配置导出用的最小 QR Code 编码器（纯标准库，无第三方依赖）。
//
// 只实现字节模式 + M 级纠错，自动选择 1-40 的最小版本；输出带 4 模块静区的 SVG。
// 输入按原始字节写入，适合 WireGuard 等 ASCII 配置文本。
package qrcode

import (
	"bytes"
	"errors"
	"fmt"
)

// ErrTooLong 表示数据超过 QR Code 版本 40 M 级的字节容量（2331 字节）。
var ErrTooLong = errors.New("qrcode: data too long")

// QuietZone 是二维码四周的静区宽度（模块数）。
const QuietZone = 4

// blockSpec 是某一版本在 M 级纠错下的分块参数（来自 ISO/IEC 18004 表）。
type blockSpec struct {
	dataCodewords int // 全部数据码字（不含纠错码字）
	ecPerBlock    int
	g1Blocks      int
	g1Data        int
	g2Blocks      int
	g2Data        int
}

// specsM 是版本 1-40 在纠错等级 M 下的参数表。
var specsM = [41]blockSpec{
	{}, // 版本 0 占位
	{16, 10, 1, 16, 0, 0},
	{28, 16, 1, 28, 0, 0},
	{44, 26, 1, 44, 0, 0},
	{64, 18, 2, 32, 0, 0},
	{86, 24, 2, 43, 0, 0},
	{108, 16, 4, 27, 0, 0},
	{124, 18, 4, 31, 0, 0},
	{154, 22, 2, 38, 2, 39},
	{182, 22, 3, 36, 2, 37},
	{216, 26, 4, 43, 1, 44},
	{254, 30, 1, 50, 4, 51},
	{290, 22, 6, 36, 2, 37},
	{334, 22, 8, 37, 1, 38},
	{365, 24, 4, 40, 5, 41},
	{415, 24, 5, 41, 5, 42},
	{453, 28, 7, 45, 3, 46},
	{507, 28, 10, 46, 1, 47},
	{563, 26, 9, 43, 4, 44},
	{627, 26, 3, 44, 11, 45},
	{669, 26, 3, 41, 13, 42},
	{714, 26, 17, 42, 0, 0},
	{782, 28, 17, 46, 0, 0},
	{860, 28, 4, 47, 14, 48},
	{914, 28, 6, 45, 14, 46},
	{1000, 28, 8, 47, 13, 48},
	{1062, 28, 19, 46, 4, 47},
	{1128, 28, 22, 45, 3, 46},
	{1193, 28, 3, 45, 23, 46},
	{1267, 28, 21, 45, 7, 46},
	{1373, 28, 19, 47, 10, 48},
	{1455, 28, 2, 46, 29, 47},
	{1541, 28, 10, 46, 23, 47},
	{1631, 28, 14, 46, 21, 47},
	{1725, 28, 14, 46, 23, 47},
	{1812, 28, 12, 47, 26, 48},
	{1914, 28, 6, 47, 34, 48},
	{1992, 28, 29, 46, 14, 47},
	{2102, 28, 13, 46, 32, 47},
	{2216, 28, 40, 47, 7, 48},
	{2334, 28, 18, 47, 31, 48},
}

// alignmentCenters 是各版本定位图案的中心坐标（行/列共用）。
var alignmentCenters = [41][]int{
	{}, // 0
	{}, // 1
	{6, 18},
	{6, 22},
	{6, 26},
	{6, 30},
	{6, 34},
	{6, 22, 38},
	{6, 24, 42},
	{6, 26, 46},
	{6, 28, 50},
	{6, 30, 54},
	{6, 32, 58},
	{6, 34, 62},
	{6, 26, 46, 66},
	{6, 26, 48, 70},
	{6, 26, 50, 74},
	{6, 30, 54, 78},
	{6, 30, 56, 82},
	{6, 30, 58, 86},
	{6, 34, 62, 90},
	{6, 28, 50, 72, 94},
	{6, 26, 50, 74, 98},
	{6, 30, 54, 78, 102},
	{6, 28, 54, 80, 106},
	{6, 32, 58, 84, 110},
	{6, 30, 58, 86, 114},
	{6, 34, 62, 90, 118},
	{6, 26, 50, 74, 98, 122},
	{6, 30, 54, 78, 102, 126},
	{6, 26, 52, 78, 104, 130},
	{6, 30, 56, 82, 108, 134},
	{6, 34, 60, 86, 112, 138},
	{6, 30, 58, 86, 114, 142},
	{6, 34, 62, 90, 118, 146},
	{6, 30, 54, 78, 102, 126, 150},
	{6, 24, 50, 76, 102, 128, 154},
	{6, 28, 54, 80, 106, 132, 158},
	{6, 32, 58, 84, 110, 136, 162},
	{6, 26, 54, 82, 110, 138, 166},
	{6, 30, 58, 86, 114, 142, 170},
}

// Encode 把 data 编成 QR Code 模块矩阵（true 表示黑色），自动选择最小版本。
// 返回矩阵不包含静区。
func Encode(data []byte) ([][]bool, error) {
	version, spec, err := pickVersion(len(data))
	if err != nil {
		return nil, err
	}
	dataBits := makeDataCodewords(data, version, spec.dataCodewords)
	codewords := interleaveWithECC(dataBits, spec)
	size := version*4 + 17
	matrix, isFunc := newMatrix(size)
	drawFunctionPatterns(matrix, isFunc, version)
	placeData(matrix, isFunc, codewords)

	bestScore := -1
	var best [][]bool
	for mask := 0; mask < 8; mask++ {
		candidate := cloneMatrix(matrix)
		applyMask(candidate, isFunc, mask)
		drawFormatBits(candidate, mask)
		score := penalty(candidate)
		if bestScore < 0 || score < bestScore {
			bestScore = score
			best = candidate
		}
	}
	return best, nil
}

// SVG 把 data 编码为带静区的黑白 SVG 字符串，每个模块 scale 像素（默认 6）。
func SVG(data []byte, scale int) (string, error) {
	matrix, err := Encode(data)
	if err != nil {
		return "", err
	}
	if scale <= 0 {
		scale = 6
	}
	n := len(matrix)
	dim := n + QuietZone*2
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="QR code" shape-rendering="crispEdges">`,
		dim*scale, dim*scale, dim, dim)
	b.WriteString(`<rect width="100%" height="100%" fill="#fff"/><path fill="#000" d="`)
	for r := 0; r < n; r++ {
		for c := 0; c < n; c++ {
			if !matrix[r][c] {
				continue
			}
			run := 1
			for c+run < n && matrix[r][c+run] {
				run++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", c+QuietZone, r+QuietZone, run, run)
			c += run - 1
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

func pickVersion(n int) (int, blockSpec, error) {
	if n < 0 {
		n = 0
	}
	for v := 1; v <= 40; v++ {
		countBits := 8
		if v >= 10 {
			countBits = 16
		}
		spec := specsM[v]
		neededBits := 4 + countBits + n*8
		if neededBits <= spec.dataCodewords*8 {
			return v, spec, nil
		}
	}
	return 0, blockSpec{}, ErrTooLong
}

// bitBuffer 按 MSB 优先写入比特。
type bitBuffer struct {
	bits []bool
}

func (b *bitBuffer) appendBits(value uint32, length int) {
	for i := length - 1; i >= 0; i-- {
		b.bits = append(b.bits, ((value>>uint(i))&1) != 0)
	}
}

func makeDataCodewords(data []byte, version int, dataCodewords int) []byte {
	var bb bitBuffer
	bb.appendBits(0b0100, 4) // 字节模式
	countBits := 8
	if version >= 10 {
		countBits = 16
	}
	bb.appendBits(uint32(len(data)), countBits)
	for _, v := range data {
		bb.appendBits(uint32(v), 8)
	}
	capacityBits := dataCodewords * 8
	term := capacityBits - len(bb.bits)
	if term > 4 {
		term = 4
	}
	for i := 0; i < term; i++ {
		bb.bits = append(bb.bits, false)
	}
	for len(bb.bits)%8 != 0 {
		bb.bits = append(bb.bits, false)
	}
	out := make([]byte, 0, dataCodewords)
	for i := 0; i < len(bb.bits); i += 8 {
		var v byte
		for j := 0; j < 8; j++ {
			v <<= 1
			if bb.bits[i+j] {
				v |= 1
			}
		}
		out = append(out, v)
	}
	for i := 0; len(out) < dataCodewords; i++ {
		if i%2 == 0 {
			out = append(out, 0xEC)
		} else {
			out = append(out, 0x11)
		}
	}
	return out
}

// GF(256) 使用 QR 规定的本原多项式 0x11D。
var gfExp [512]byte
var gfLog [256]byte

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < len(gfExp); i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func rsGenerator(ecLen int) []byte {
	gen := []byte{1}
	for i := 0; i < ecLen; i++ {
		next := make([]byte, len(gen)+1)
		root := gfExp[i]
		for j, c := range gen {
			next[j] ^= c
			next[j+1] ^= gfMul(c, root)
		}
		gen = next
	}
	return gen
}

func rsRemainder(data []byte, ecLen int) []byte {
	gen := rsGenerator(ecLen)
	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		for j := 0; j < ecLen; j++ {
			rem[j] ^= gfMul(gen[j+1], factor)
		}
	}
	return rem
}

func interleaveWithECC(data []byte, spec blockSpec) []byte {
	type block struct {
		data []byte
		ec   []byte
	}
	blocks := make([]block, 0, spec.g1Blocks+spec.g2Blocks)
	offset := 0
	for i := 0; i < spec.g1Blocks; i++ {
		d := data[offset : offset+spec.g1Data]
		offset += spec.g1Data
		blocks = append(blocks, block{data: d, ec: rsRemainder(d, spec.ecPerBlock)})
	}
	for i := 0; i < spec.g2Blocks; i++ {
		d := data[offset : offset+spec.g2Data]
		offset += spec.g2Data
		blocks = append(blocks, block{data: d, ec: rsRemainder(d, spec.ecPerBlock)})
	}
	maxLen := spec.g1Data
	if spec.g2Data > maxLen {
		maxLen = spec.g2Data
	}
	out := make([]byte, 0, len(data)+spec.ecPerBlock*len(blocks))
	for i := 0; i < maxLen; i++ {
		for _, blk := range blocks {
			if i < len(blk.data) {
				out = append(out, blk.data[i])
			}
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for _, blk := range blocks {
			out = append(out, blk.ec[i])
		}
	}
	return out
}

func newMatrix(size int) ([][]bool, [][]bool) {
	m := make([][]bool, size)
	f := make([][]bool, size)
	for i := range m {
		m[i] = make([]bool, size)
		f[i] = make([]bool, size)
	}
	return m, f
}

func cloneMatrix(src [][]bool) [][]bool {
	out := make([][]bool, len(src))
	for i := range src {
		out[i] = append([]bool(nil), src[i]...)
	}
	return out
}

func setFunc(m, f [][]bool, r, c int, dark bool) {
	if r < 0 || c < 0 || r >= len(m) || c >= len(m) {
		return
	}
	m[r][c] = dark
	f[r][c] = true
}

func drawFunctionPatterns(m, f [][]bool, version int) {
	size := len(m)
	// 查找图案 + 分隔符（四角区域 8x8，含 1 模块白边）。
	for _, corner := range [][2]int{{0, 0}, {0, size - 7}, {size - 7, 0}} {
		r0, c0 := corner[0], corner[1]
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				r, c := r0+dr, c0+dc
				if r < 0 || c < 0 || r >= size || c >= size {
					continue
				}
				dist := maxAbs(dr-3, dc-3)
				dark := dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 && dist != 2
				setFunc(m, f, r, c, dark)
			}
		}
	}
	// 定位（时序）图案。
	for i := 8; i < size-8; i++ {
		setFunc(m, f, 6, i, i%2 == 0)
		setFunc(m, f, i, 6, i%2 == 0)
	}
	// 校正图案。
	centers := alignmentCenters[version]
	for _, cr := range centers {
		for _, cc := range centers {
			if (cr <= 8 && cc <= 8) || (cr <= 8 && cc >= size-9) || (cr >= size-9 && cc <= 8) {
				continue
			}
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					dark := maxAbs(dr, dc) != 1
					setFunc(m, f, cr+dr, cc+dc, dark)
				}
			}
		}
	}
	// 格式信息区域先占位，稍后按掩码写入。
	for i := 0; i <= 8; i++ {
		if !f[8][i] {
			setFunc(m, f, 8, i, false)
		}
		if !f[i][8] {
			setFunc(m, f, i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFunc(m, f, 8, size-1-i, false)
	}
	for i := 0; i < 7; i++ {
		setFunc(m, f, size-1-i, 8, false)
	}
	// 固定黑模块。
	setFunc(m, f, size-8, 8, true)
	// 版本信息（版本 >= 7）。
	if version >= 7 {
		bits := versionBits(version)
		for i := 0; i < 18; i++ {
			dark := (bits>>uint(i))&1 != 0
			a := size - 11 + i%3
			b := i / 3
			setFunc(m, f, b, a, dark)
			setFunc(m, f, a, b, dark)
		}
	}
}

func maxAbs(a, b int) int {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	if a > b {
		return a
	}
	return b
}

func placeData(m, f [][]bool, codewords []byte) {
	size := len(m)
	bitIdx := 0
	totalBits := len(codewords) * 8
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		upward := ((right + 1) & 2) == 0
		for vert := 0; vert < size; vert++ {
			y := vert
			if upward {
				y = size - 1 - vert
			}
			for j := 0; j < 2; j++ {
				x := right - j
				if f[y][x] {
					continue
				}
				dark := false
				if bitIdx < totalBits {
					dark = ((codewords[bitIdx>>3] >> uint(7-(bitIdx&7))) & 1) != 0
				}
				m[y][x] = dark
				bitIdx++
			}
		}
	}
}

func applyMask(m, f [][]bool, mask int) {
	for r := range m {
		for c := range m[r] {
			if f[r][c] {
				continue
			}
			var invert bool
			switch mask {
			case 0:
				invert = (r+c)%2 == 0
			case 1:
				invert = r%2 == 0
			case 2:
				invert = c%3 == 0
			case 3:
				invert = (r+c)%3 == 0
			case 4:
				invert = (r/2+c/3)%2 == 0
			case 5:
				invert = (r*c)%2+(r*c)%3 == 0
			case 6:
				invert = ((r*c)%2+(r*c)%3)%2 == 0
			case 7:
				invert = ((r+c)%2+(r*c)%3)%2 == 0
			}
			if invert {
				m[r][c] = !m[r][c]
			}
		}
	}
}

func formatBits(mask int) uint32 {
	const ecBitsM = 0b00
	data := uint32(ecBitsM<<3 | mask)
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	return ((data << 10) | rem) ^ 0x5412
}

func versionBits(version int) uint32 {
	data := uint32(version)
	rem := data
	for i := 0; i < 12; i++ {
		rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
	}
	return (data << 12) | rem
}

func drawFormatBits(m [][]bool, mask int) {
	size := len(m)
	bits := formatBits(mask)
	bit := func(i int) bool { return (bits>>uint(i))&1 != 0 }
	// 左上角副本。
	for i := 0; i <= 5; i++ {
		m[i][8] = bit(i)
	}
	m[7][8] = bit(6)
	m[8][8] = bit(7)
	m[8][7] = bit(8)
	for i := 9; i < 15; i++ {
		m[8][14-i] = bit(i)
	}
	// 右上角 + 左下角副本。
	for i := 0; i < 8; i++ {
		m[8][size-1-i] = bit(i)
	}
	for i := 8; i < 15; i++ {
		m[size-15+i][8] = bit(i)
	}
}

func penalty(m [][]bool) int {
	size := len(m)
	score := 0
	// 规则 1：行/列同色连续 >= 5。
	for r := 0; r < size; r++ {
		runColor := m[r][0]
		runLen := 1
		for c := 1; c < size; c++ {
			if m[r][c] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + runLen - 5
				}
				runColor = m[r][c]
				runLen = 1
			}
		}
		if runLen >= 5 {
			score += 3 + runLen - 5
		}
	}
	for c := 0; c < size; c++ {
		runColor := m[0][c]
		runLen := 1
		for r := 1; r < size; r++ {
			if m[r][c] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + runLen - 5
				}
				runColor = m[r][c]
				runLen = 1
			}
		}
		if runLen >= 5 {
			score += 3 + runLen - 5
		}
	}
	// 规则 2：2x2 同色块。
	for r := 0; r+1 < size; r++ {
		for c := 0; c+1 < size; c++ {
			v := m[r][c]
			if m[r][c+1] == v && m[r+1][c] == v && m[r+1][c+1] == v {
				score += 3
			}
		}
	}
	// 规则 3：行/列出现类查找图案（含前后 4 个浅色模块）。
	patA := [11]bool{true, false, true, true, true, false, true, false, false, false, false}
	patB := [11]bool{false, false, false, false, true, false, true, true, true, false, true}
	match := func(get func(int) bool, start int, pat [11]bool) bool {
		for k := 0; k < 11; k++ {
			if get(start+k) != pat[k] {
				return false
			}
		}
		return true
	}
	for r := 0; r < size; r++ {
		rowGet := func(c int) bool { return m[r][c] }
		for c := 0; c+11 <= size; c++ {
			if match(rowGet, c, patA) || match(rowGet, c, patB) {
				score += 40
			}
		}
	}
	for c := 0; c < size; c++ {
		colGet := func(r int) bool { return m[r][c] }
		for r := 0; r+11 <= size; r++ {
			if match(colGet, r, patA) || match(colGet, r, patB) {
				score += 40
			}
		}
	}
	// 规则 4：黑白比例偏离 50%。
	dark := 0
	for r := range m {
		for _, v := range m[r] {
			if v {
				dark++
			}
		}
	}
	total := size * size
	diff := 10 * (2*dark - total)
	if diff < 0 {
		diff = -diff
	}
	score += (diff / total) * 10
	return score
}
