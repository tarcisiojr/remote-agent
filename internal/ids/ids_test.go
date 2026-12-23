package ids

import (
	"regexp"
	"testing"
)

func TestFormatos(t *testing.T) {
	for name, c := range map[string]struct {
		make    func() string
		pattern string
	}{
		"hex":   {func() string { return Hex(4) }, `^[0-9a-f]{8}$`},
		"novo":  {func() string { return New("sbx-") }, `^sbx-[a-z2-7]{26}$`},
		"marca": {func() string { return Mark("log") }, `^log-[0-9a-f]{16}$`},
		"uuid":  {UUID, `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`},
	} {
		a, b := c.make(), c.make()
		if !regexp.MustCompile(c.pattern).MatchString(a) {
			t.Errorf("%s: formato inesperado: %q", name, a)
		}
		if a == b {
			t.Errorf("%s: dois sorteios iguais: %q", name, a)
		}
	}
	if FormatUUID([16]byte{1}) != FormatUUID([16]byte{1}) {
		t.Error("os mesmos bytes deveriam dar o mesmo UUID")
	}
}
