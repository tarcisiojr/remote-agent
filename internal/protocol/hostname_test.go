package protocol

import (
	"strings"
	"testing"
)

func TestValidHostname(t *testing.T) {
	label := strings.Repeat("a", 63)
	longest := strings.Join([]string{label, label, label, label[:61]}, ".") // 253
	for name, want := range map[string]bool{
		"pypi.org": true, "xn--bcher-kva.example": true, "a_b.example": true, "localhost": true, longest: true,
		longest + "a": false, label + "a.example": false, "": false, ".pypi.org": false, "a..b": false, "pypi.org.": false,
		"PyPI.org": false, "bücher.example": false, "a b.example": false, "a\x00b.example": false, "\xff.example": false, "a/b": false,
	} {
		if got := ValidHostname(name); got != want {
			t.Errorf("%.40q (%d bytes) = %v", name, len(name), got)
		}
	}
}
