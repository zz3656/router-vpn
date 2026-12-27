package qrcode

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func matrixText(m [][]bool) string {
	var sb strings.Builder
	for _, row := range m {
		for _, v := range row {
			if v {
				sb.WriteByte('#')
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestEncodeVersionSelection(t *testing.T) {
	cases := []struct {
		n    int
		size int
	}{
		{0, 21},
		{1, 21},
		{14, 21},    // 版本 1 M 级最大字节数
		{15, 25},    // 进入版本 2
		{26, 25},    // 版本 2 M 级最大字节数
		{27, 29},    // 版本 3
		{200, 57},   // 版本 10（16 位长度字段）
		{2331, 177}, // 版本 40 M 级最大字节数
	}
	for _, c := range cases {
		data := make([]byte, c.n)
		for i := range data {
			data[i] = byte('A' + i%26)
		}
		m, err := Encode(data)
		if err != nil {
			t.Fatalf("Encode(%d bytes): %v", c.n, err)
		}
		if len(m) != c.size {
			t.Errorf("Encode(%d bytes) size = %d, want %d", c.n, len(m), c.size)
		}
	}
	if _, err := Encode(make([]byte, 2332)); !errors.Is(err, ErrTooLong) {
		t.Fatalf("2332 bytes err = %v, want ErrTooLong", err)
	}
}

func TestSpecTableConsistency(t *testing.T) {
	prevTotal := 0
	for v := 1; v <= 40; v++ {
		s := specsM[v]
		if got := s.g1Blocks*s.g1Data + s.g2Blocks*s.g2Data; got != s.dataCodewords {
			t.Errorf("v%d: data blocks = %d, dataCodewords = %d", v, got, s.dataCodewords)
		}
		total := s.dataCodewords + s.ecPerBlock*(s.g1Blocks+s.g2Blocks)
		if total <= prevTotal {
			t.Errorf("v%d: total codewords %d not increasing (prev %d)", v, total, prevTotal)
		}
		prevTotal = total
		if len(alignmentCenters[v]) == 0 && v > 1 {
			t.Errorf("v%d: missing alignment centers", v)
		}
	}
	// 版本 40 M 级：2334 数据码字 + 49 块 × 28 纠错码字。
	if specsM[40].ecPerBlock != 28 || specsM[40].g1Blocks+specsM[40].g2Blocks != 49 {
		t.Errorf("v40 spec unexpected: %+v", specsM[40])
	}
}

// golden 矩阵由独立解码器（zxing-cpp）验证过可正确读出原文，用作回归基线。
func TestGoldenMatrices(t *testing.T) {
	hello := [][]bool{}
	for _, row := range strings.Split(strings.TrimRight(`#######.##..#.#######
#.....#....#..#.....#
#.###.#..#.#..#.###.#
#.###.#.#..#..#.###.#
#.###.#.###.#.#.###.#
#.....#.#..#..#.....#
#######.#.#.#.#######
........#..##........
#...#.######.#####..#
...#....#.###....####
..######..##.##.#..#.
#####...##...#.......
#####.#.#.#.#.##..##.
........#.#.####.#.##
#######.###.#.#.##.#.
#.....#..#.###.##..##
#.###.#.##.#.##...##.
#.###.#..#..#...##.##
#.###.#..###...###...
#.....#....#.#.......
#######.#########.#.#`, "\n"), "\n") {
		line := make([]bool, 0, len(row))
		for _, ch := range row {
			line = append(line, ch == '#')
		}
		hello = append(hello, line)
	}
	m, err := Encode([]byte("HELLO WORLD"))
	if err != nil {
		t.Fatal(err)
	}
	if matrixText(m) != matrixText(hello) {
		t.Errorf("HELLO WORLD matrix mismatch:\n%s", matrixText(m))
	}

	wgConfig := "[Interface]\nPrivateKey = aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789+/AbCdEfG=\nAddress = 10.66.0.2/24\nMTU = 1420\nDNS = 223.5.5.5, 119.29.29.29\n\n[Peer]\nPublicKey = Kq8v2mN4xP9cR7tL1wZ6yB3dF5hJ0sA2uE4gI6oM8nQ=\nPresharedKey = ZyXwVuTsRqPoNmLkJiHgFeDcBa9876543210+/ZzYxWvU=\nEndpoint = vpn.example.com:51820\nAllowedIPs = 0.0.0.0/0, ::/0\nPersistentKeepalive = 25\n"
	m, err = Encode([]byte(wgConfig))
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 73 {
		t.Fatalf("wg config matrix size = %d, want 73", len(m))
	}
	sum := sha256.Sum256([]byte(matrixText(m)))
	const want = "f573470dc62cfe2f531cb82cb8ead179d5c538b0b09742bf9878c8e1e7a8991e"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("wg config matrix sha256 = %s, want %s", got, want)
	}
}

func TestSVGShape(t *testing.T) {
	cfg := "[Interface]\nPrivateKey = secret-key\nAddress = 10.66.0.2/24\n[Peer]\nEndpoint = vpn.example.com:51820\n"
	svg, err := SVG([]byte(cfg), 6)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := Encode([]byte(cfg))
	n := len(m)
	dim := (n + 2*QuietZone) * 6
	if !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg"`) {
		t.Errorf("SVG prefix = %.80s", svg)
	}
	if !strings.Contains(svg, `width="`+strconv.Itoa(dim)+`" height="`+strconv.Itoa(dim)+`"`) {
		t.Errorf("SVG 尺寸不符合预期 %d: %.160s", dim, svg)
	}
	if !strings.Contains(svg, `shape-rendering="crispEdges"`) || !strings.Contains(svg, `<path fill="#000"`) {
		t.Error("SVG 缺少 crispEdges 或黑色路径")
	}
	if strings.Contains(svg, "secret-key") {
		t.Error("SVG 不应包含配置原文")
	}
}
