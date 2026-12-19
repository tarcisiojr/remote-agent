package themes

import (
	"math"
	"regexp"
	"strconv"
)

var (
	oklchPattern = regexp.MustCompile(`^oklch\(\s*(\d*\.?\d+)(%?)\s+(\d*\.?\d+)\s+(\d*\.?\d+)(?:deg)?\s*(?:/\s*(\d*\.?\d+)(%?)\s*)?\)$`)
	hexPattern   = regexp.MustCompile(`^#([0-9a-fA-F]{6})$`)
)

// color é uma cor em sRGB linear, com a opacidade separada.
type color struct{ r, g, b, alpha float64 }

// parseColor aceita só oklch(L C H [/ A]) e #rrggbb.
func parseColor(v string) (color, bool) {
	if m := hexPattern.FindStringSubmatch(v); m != nil {
		n, _ := strconv.ParseUint(m[1], 16, 32)
		return color{linear(n >> 16), linear(n >> 8 & 0xff), linear(n & 0xff), 1}, true
	}
	m := oklchPattern.FindStringSubmatch(v)
	if m == nil {
		return color{}, false
	}
	l, c, h, alpha := number(m[1], m[2]), number(m[3], ""), number(m[4], ""), 1.0
	if m[5] != "" {
		alpha = number(m[5], m[6])
	}
	if l > 1 || c > 0.5 || h > 360 || alpha > 1 {
		return color{}, false
	}
	return fromOklch(l, c, h, alpha), true
}

func number(s, percent string) float64 {
	n, _ := strconv.ParseFloat(s, 64)
	if percent != "" {
		n /= 100
	}
	return n
}

func linear(channel uint64) float64 {
	v := float64(channel) / 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func fromOklch(l, c, h, alpha float64) color {
	a, b := c*math.Cos(h*math.Pi/180), c*math.Sin(h*math.Pi/180)
	lp := math.Pow(l+0.3963377774*a+0.2158037573*b, 3)
	mp := math.Pow(l-0.1055613458*a-0.0638541728*b, 3)
	sp := math.Pow(l-0.0894841775*a-1.291485548*b, 3)
	clamp := func(v float64) float64 { return min(1, max(0, v)) }
	return color{
		r:     clamp(4.0767416621*lp - 3.3077115913*mp + 0.2309699292*sp),
		g:     clamp(-1.2684380046*lp + 2.6097574011*mp - 0.3413193965*sp),
		b:     clamp(-0.0041960863*lp - 0.7034186147*mp + 1.707614701*sp),
		alpha: alpha,
	}
}

// contrast é a razão de contraste WCAG 2.1 (1 a 21).
func contrast(a, b color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func luminance(c color) float64 { return 0.2126*c.r + 0.7152*c.g + 0.0722*c.b }
