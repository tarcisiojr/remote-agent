package metrics

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// O painel, os alertas e a documentação só citam métricas que existem, e a
// documentação explica todas.
func TestMaterialDeOperacaoCitaMetricasQueExistem(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(patterns ...string) string {
		var out strings.Builder
		for _, pattern := range patterns {
			files, err := filepath.Glob(filepath.Join(root, pattern))
			if err != nil || len(files) == 0 {
				t.Fatalf("%s: %v", pattern, err)
			}
			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") {
					continue
				}
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				out.Write(data)
			}
		}
		return out.String()
	}
	code := read("cmd/*/main.go", "internal/metrics/*.go", "internal/controlplane/telemetry/*.go", "internal/standby/*.go")
	exists := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?:Name: +(?:prefix *\+ *)?|(?:Counter|Durations|Gauge)\()"([a-z_]+)", *(?:Help|"|\n)|Name: +prefix *\+ *"([a-z_]+)"`).FindAllStringSubmatch(code, -1) {
		exists[m[1]+m[2]] = true
	}
	if len(exists) < 20 {
		t.Fatalf("só %d métricas achadas no código: %v", len(exists), exists)
	}
	docs := read("docs/operations/observabilidade.md")
	cited := regexp.MustCompile(prefix + `([a-z_]+)`)
	for _, m := range cited.FindAllStringSubmatch(docs+read("deploy/observability/*"), -1) {
		name := m[1]
		if !exists[name] {
			for _, suffix := range []string{"_bucket", "_sum", "_count"} {
				name = strings.TrimSuffix(name, suffix)
			}
		}
		if !exists[name] {
			t.Errorf("%s não existe", m[0])
		}
	}
	for name := range exists {
		if !strings.Contains(docs, "`"+prefix+name+"`") {
			t.Errorf("%s%s não está em docs/operations/observabilidade.md", prefix, name)
		}
	}
}
