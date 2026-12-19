package themes

import (
	"errors"
	"maps"
	"os"
	"strings"
	"testing"
)

const acme = `{
  "$schema": "https://ui.shadcn.com/schema/registry-item.json",
  "name": "acme", "type": "registry:theme", "title": "ACME", "version": "1.0.0",
  "cssVars": {
    "theme": {"font-sans": "Inter, sans-serif", "radius": "0.25rem"},
    "light": {"primary": "#1d4ed8", "border": "oklch(0 0 0 / 10%)"},
    "dark": {"primary": "oklch(0.75 0.12 255)"}
  },
  "x-platform": {"brand": {"productName": "ACME Agents"}}
}`

func TestParseECSS(t *testing.T) {
	th, err := Parse([]byte(acme))
	if err != nil {
		t.Fatal(err)
	}
	if th.Name != "acme" || th.Title != "ACME" || th.ProductName != "ACME Agents" || strings.Join(th.Ignored, ",") != "font-sans" {
		t.Fatalf("tema: %+v", th)
	}
	want := `:root:root:not(.dark) {
  --border: oklch(0 0 0 / 10%);
  --primary: #1d4ed8;
  --radius: 0.25rem;
}
:root:root {
  --radius: 0.25rem;
}
:root:root.dark {
  --primary: oklch(0.75 0.12 255);
}
`
	if got := th.CSS(); got != want {
		t.Fatalf("CSS:\n%s", got)
	}
}

func TestParseRecusa(t *testing.T) {
	base := func(light string) string {
		return `{"name":"x","type":"registry:theme","cssVars":{"light":{` + light + `}}}`
	}
	tests := []struct{ name, raw, want string }{
		{"JSON quebrado", `{`, "malformado"},
		{"grande demais", strings.Repeat(" ", MaxManifestSize+1), "64 KiB"},
		{"outro tipo", `{"name":"x","type":"registry:ui"}`, "type"},
		{"nome", `{"name":"X Y","type":"registry:theme"}`, "name"},
		{"versão", `{"name":"x","version":"1;2","type":"registry:theme"}`, "version"},
		{"título com controle", `{"name":"x","title":"a\u0007","type":"registry:theme"}`, "título"},
		{"sem cores", `{"name":"x","type":"registry:theme"}`, "faltam as cores"},
		{"url()", base(`"background":"url(https://mal.example/x)"`), "background"},
		{"fecha o bloco", base(`"primary":"#1d4ed8;} body{display:none"`), "primary"},
		{"quebra de linha", base(`"primary":"#1d4ed8\n;"`), "primary"},
		{"var()", base(`"primary":"var(--x)"`), "primary"},
		{"fora da faixa", base(`"primary":"oklch(2 0 0)"`), "primary"},
		{"raio", base(`"radius":"100vw"`), "radius"},
		{"contraste", base(`"foreground":"#cccccc"`), "claro: foreground sobre background"},
		{"muitos problemas", base(`"background":"#777777","sidebar":"#777777"`), "e mais"},
		{"texto translúcido", base(`"foreground":"oklch(0.2 0 0 / 50%)"`), "opacas"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse([]byte(tt.raw)); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("erro = %v, esperado conter %q", err, tt.want)
			}
		})
	}
	if _, err := Parse([]byte(`{"name":"x","type":"registry:theme","cssVars":{"dark":{"primary":"red"}}}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("modo escuro também é validado: %v", err)
	}
}

// Os tokens padrão precisam ser os mesmos do frontend, senão o contraste é
// calculado sobre cores que ninguém vê.
func TestPadraoIgualAoFrontend(t *testing.T) {
	raw, err := os.ReadFile("../../../web/src/index.css")
	if err != nil {
		t.Fatal(err)
	}
	_, css, ok := strings.Cut(string(raw), "\n:root {")
	if !ok {
		t.Fatal("bloco :root não encontrado")
	}
	light, dark := parseDefaults(css)
	if len(light) < 30 || !maps.Equal(light, defaultLight) || !maps.Equal(dark, defaultDark) {
		t.Fatal("defaults.css está diferente de web/src/index.css: copie os blocos :root e .dark")
	}
	if err := (Theme{}).checkContrast(); err != nil {
		t.Fatalf("o tema padrão precisa passar: %v", err)
	}
}
