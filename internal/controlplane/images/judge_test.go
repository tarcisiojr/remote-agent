package images

import "testing"

func TestRecusaNomeiaPoucasFalhas(t *testing.T) {
	for want, names := range map[string][]string{
		"a":                      {"a"},
		"a, b, c, d, e":          {"a", "b", "c", "d", "e"},
		"a, b, c, d, e e mais 2": {"a", "b", "c", "d", "e", "f", "g"},
	} {
		if got := firstOf(names); got != want {
			t.Errorf("%v: %q, e não %q", names, got, want)
		}
	}
}
