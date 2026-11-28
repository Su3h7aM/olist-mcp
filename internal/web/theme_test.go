package web

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// The border of a field is the only thing that shows where it is, so the
// input token keeps 3:1 against the surfaces that fields sit on, in both
// themes.
func TestInputBorderContrast(t *testing.T) {
	css, err := os.ReadFile("styles/theme.css")
	if err != nil {
		t.Fatal(err)
	}
	// The :root block holds the light tokens, then the dark ones in a nested
	// block.
	blocks := regexp.MustCompile(`(?m)^  :root \{([^{}]*)@variant dark \{([^{}]*)\}`).FindSubmatch(css)
	if blocks == nil {
		t.Fatal("no token blocks")
	}
	for theme, block := range map[string][]byte{"light": blocks[1], "dark": blocks[2]} {
		luminance := func(token string) float64 {
			value := regexp.MustCompile(`--` + token + `: #([0-9a-f]{6});`).FindSubmatch(block)
			if value == nil {
				t.Fatalf("%s: no hex value of --%s", theme, token)
			}
			rgb, err := strconv.ParseUint(string(value[1]), 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			var sum float64
			for shift, weight := range map[int]float64{16: 0.2126, 8: 0.7152, 0: 0.0722} {
				channel := float64(rgb>>shift&0xff) / 255
				if channel <= 0.04045 {
					sum += weight * channel / 12.92
				} else {
					sum += weight * math.Pow((channel+0.055)/1.055, 2.4)
				}
			}
			return sum
		}
		border := luminance("input")
		for _, surface := range []string{"background", "card"} {
			other := luminance(surface)
			if ratio := (max(border, other) + 0.05) / (min(border, other) + 0.05); ratio < 3 {
				t.Errorf("%s: --input against --%s is %.2f:1, want at least 3:1", theme, surface, ratio)
			}
		}
	}
}
