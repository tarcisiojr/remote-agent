// Package themes valida temas instaláveis e gera o CSS deles.
//
// Tema é dado, não código (ADR 0007): só tokens conhecidos, com valores
// conferidos por tipo, chegam ao CSS. Nada do manifesto é copiado livremente.
package themes

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrInvalid indica um manifesto recusado; a mensagem explica o motivo.
var ErrInvalid = errors.New("tema inválido")

// MaxManifestSize limita o manifesto enviado.
const MaxManifestSize = 64 << 10

const (
	minText = 4.5 // WCAG AA para texto
	minUI   = 3.0 // WCAG AA para ícones, foco e bordas de controle
	// maxProblems limita a mensagem de erro de contraste.
	maxProblems = 6
)

//go:embed defaults.css
var defaultsCSS string

var (
	declPattern    = regexp.MustCompile(`--([\w-]+):\s*([^;]+);`)
	namePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	versionPattern = regexp.MustCompile(`^[0-9A-Za-z.+-]{0,20}$`)
	radiusPattern  = regexp.MustCompile(`^(0|[01](\.\d{1,4})?rem|\d{1,2}(\.\d{1,2})?px)$`)
)

type tokens map[string]string

var defaultLight, defaultDark = parseDefaults(defaultsCSS)

func parseDefaults(css string) (light, dark tokens) {
	root, rest, _ := strings.Cut(css, ".dark {")
	read := func(block string) tokens {
		out := tokens{}
		for _, m := range declPattern.FindAllStringSubmatch(block, -1) {
			out[m[1]] = strings.TrimSpace(m[2])
		}
		return out
	}
	return read(root), read(rest)
}

// Pares texto × fundo. Os mesmos de web/src/lib/theme-tokens.test.ts.
var textPairs = [][2]string{
	{"foreground", "background"},
	{"card-foreground", "card"},
	{"popover-foreground", "popover"},
	{"primary-foreground", "primary"},
	{"secondary-foreground", "secondary"},
	{"muted-foreground", "muted"},
	{"muted-foreground", "background"},
	{"muted-foreground", "sidebar"},
	{"muted-foreground", "sidebar-accent"},
	{"accent-foreground", "accent"},
	{"sidebar-foreground", "sidebar"},
	{"sidebar-accent-foreground", "sidebar-accent"},
	{"sidebar-primary-foreground", "sidebar-primary"},
	{"terminal-foreground", "terminal-background"},
	{"primary", "background"},
	{"destructive", "background"},
}

// Pares de elementos gráficos × fundo.
var uiPairs = [][2]string{
	{"primary", "sidebar"},
	{"primary", "sidebar-accent"},
	{"ring", "background"},
	{"success", "background"},
	{"success", "sidebar"},
	{"success", "sidebar-accent"},
	{"warning", "background"},
	{"warning", "sidebar"},
	{"destructive", "sidebar"},
	{"terminal-cursor", "terminal-background"},
}

// Theme é um manifesto validado.
type Theme struct {
	Name        string
	Title       string
	Version     string
	ProductName string
	// Ignored lista as variáveis do manifesto que a plataforma não usa.
	Ignored []string

	light, dark tokens
}

// manifest segue o formato registry:theme do shadcn, com a extensão x-platform.
type manifest struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	Version string `json:"version"`
	CSSVars struct {
		Theme map[string]string `json:"theme"`
		Light map[string]string `json:"light"`
		Dark  map[string]string `json:"dark"`
	} `json:"cssVars"`
	Platform struct {
		Brand struct {
			ProductName string `json:"productName"`
		} `json:"brand"`
	} `json:"x-platform"`
}

// Parse valida o manifesto: formato, tokens, valores e contraste AA nos modos
// claro e escuro. Tokens ausentes usam o tema padrão.
func Parse(raw []byte) (Theme, error) {
	if len(raw) > MaxManifestSize {
		return Theme{}, fmt.Errorf("%w: o manifesto passa de %d KiB", ErrInvalid, MaxManifestSize>>10)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Theme{}, fmt.Errorf("%w: JSON malformado", ErrInvalid)
	}
	t := Theme{Name: m.Name, Title: strings.TrimSpace(m.Title), Version: m.Version, ProductName: strings.TrimSpace(m.Platform.Brand.ProductName)}
	if t.Title == "" {
		t.Title = t.Name
	}
	switch {
	case m.Type != "registry:theme" && m.Type != "registry:style":
		return Theme{}, fmt.Errorf(`%w: "type" precisa ser "registry:theme"`, ErrInvalid)
	case !namePattern.MatchString(t.Name):
		return Theme{}, fmt.Errorf(`%w: "name" aceita minúsculas, números e hífen, até 40 caracteres`, ErrInvalid)
	case !versionPattern.MatchString(t.Version):
		return Theme{}, fmt.Errorf(`%w: "version" inválida`, ErrInvalid)
	case !plainText(t.Title, 60) || !plainText(t.ProductName, 40):
		return Theme{}, fmt.Errorf("%w: título (até 60) ou nome do produto (até 40) inválido", ErrInvalid)
	case len(m.CSSVars.Light)+len(m.CSSVars.Dark) == 0:
		return Theme{}, fmt.Errorf(`%w: faltam as cores em "cssVars.light" e "cssVars.dark"`, ErrInvalid)
	}

	ignored := map[string]bool{}
	var err error
	if t.light, err = pick(merge(m.CSSVars.Theme, m.CSSVars.Light), ignored); err != nil {
		return Theme{}, err
	}
	if t.dark, err = pick(m.CSSVars.Dark, ignored); err != nil {
		return Theme{}, err
	}
	for name := range ignored {
		t.Ignored = append(t.Ignored, name)
	}
	slices.Sort(t.Ignored)
	return t, t.checkContrast()
}

func plainText(s string, limit int) bool {
	return utf8.RuneCountInString(s) <= limit && !strings.ContainsFunc(s, unicode.IsControl)
}

func merge(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range []map[string]string{a, b} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// pick separa os tokens conhecidos, validando cada valor pelo tipo.
func pick(vars map[string]string, ignored map[string]bool) (tokens, error) {
	out := tokens{}
	for name, value := range vars {
		value = strings.TrimSpace(value)
		if _, known := defaultLight[name]; !known {
			ignored[name] = true
			continue
		}
		valid := radiusPattern.MatchString(value)
		if name != "radius" {
			_, valid = parseColor(value)
		}
		if !valid {
			return nil, fmt.Errorf("%w: valor não aceito em %q (cores: oklch(...) ou #rrggbb; radius: rem ou px)", ErrInvalid, name)
		}
		out[name] = value
	}
	return out, nil
}

func (t Theme) checkContrast() error {
	var problems []string
	for _, mode := range []struct {
		name         string
		custom, base tokens
	}{{"claro", t.light, defaultLight}, {"escuro", t.dark, defaultDark}} {
		all := merge(mode.base, mode.custom)
		check := func(pairs [][2]string, minimum float64) {
			for _, p := range pairs {
				fg, _ := parseColor(all[p[0]])
				bg, _ := parseColor(all[p[1]])
				if fg.alpha < 1 || bg.alpha < 1 {
					problems = append(problems, fmt.Sprintf("%s: %s e %s precisam ser opacas", mode.name, p[0], p[1]))
				} else if r := contrast(fg, bg); r < minimum {
					problems = append(problems, fmt.Sprintf("%s: %s sobre %s tem %.1f:1 (mínimo %.1f:1)", mode.name, p[0], p[1], r, minimum))
				}
			}
		}
		check(textPairs, minText)
		check(uiPairs, minUI)
	}
	if len(problems) == 0 {
		return nil
	}
	extra := ""
	if n := len(problems) - maxProblems; n > 0 {
		problems, extra = problems[:maxProblems], fmt.Sprintf("; e mais %d", n)
	}
	return fmt.Errorf("%w: contraste insuficiente. %s%s", ErrInvalid, strings.Join(problems, "; "), extra)
}

// CSS gera a folha do tema. Os seletores têm especificidade maior que a dos
// tokens padrão, para valer em qualquer ordem de carregamento.
func (t Theme) CSS() string {
	var b strings.Builder
	write := func(selector string, vars tokens) {
		names := make([]string, 0, len(vars))
		for name := range vars {
			names = append(names, name)
		}
		slices.Sort(names)
		b.WriteString(selector + " {\n")
		for _, name := range names {
			fmt.Fprintf(&b, "  --%s: %s;\n", name, vars[name])
		}
		b.WriteString("}\n")
	}
	write(":root:root:not(.dark)", t.light)
	if radius, ok := t.light["radius"]; ok && t.dark["radius"] == "" {
		write(":root:root", tokens{"radius": radius})
	}
	write(":root:root.dark", t.dark)
	return b.String()
}
