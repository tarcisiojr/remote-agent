package scm

import (
	"reflect"
	"testing"
)

func TestAddedLines(t *testing.T) {
	for name, c := range map[string]struct {
		patch string
		want  map[int]string
	}{
		"dois trechos":              {"@@ -1,2 +1,3 @@ func x\n a\n+b\n c\n@@ -10 +11,2 @@\n-d\n+e\n+f\n", map[int]string{2: "b", 11: "e", 12: "f"}},
		"com cabeçalho e sem \\n":   {"--- a/x\n+++ b/x\n@@ -0,0 +1 @@\n+só\n\\ No newline at end of file\n", map[int]string{1: "só"}},
		"conteúdo parece cabeçalho": {"@@ -1 +1 @@\n--- a\n+++ b\n@@ -9 +9 @@\n-y\n+x\n", map[int]string{1: "++ b", 9: "x"}},
		"linha vazia sem o espaço":  {"@@ -1,2 +1,3 @@\n\n+b\n c\n", map[int]string{2: "b"}},
		"fim de linha do Windows":   {"@@ -0,0 +1 @@\r\n+b\r\n", map[int]string{1: "b"}},
		"sem trecho":                {"Binary files differ", map[int]string{}},
	} {
		if got := AddedLines(c.patch); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}
