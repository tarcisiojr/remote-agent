package controlplane

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// HiddenRune identifica caracteres que não aparecem para quem revisa um texto.
func HiddenRune(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}

// JoinContext junta as instruções entregues ao agente, sem as vazias.
func JoinContext(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// ValidateRepoURL aceita só o endereço HTTPS de um repositório, sem
// credencial; vazio é aceito, porque nem tudo tem um.
func ValidateRepoURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Count(strings.Trim(u.Path, "/"), "/") < 1 {
		return fmt.Errorf("%w: use a URL HTTPS do repositório (ex.: https://gitlab.com/grupo/projeto.git)", ErrInvalidInput)
	}
	return nil
}

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)

func validateBranch(name string) error {
	if name != "" && (!branchPattern.MatchString(name) || strings.Contains(name, "..")) {
		return fmt.Errorf("%w: nome de branch inválido", ErrInvalidInput)
	}
	return nil
}

// RepoKey identifica um repositório sem depender de como a URL foi escrita.
func RepoKey(repoURL string) string {
	u, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || u.Host == "" {
		return ""
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if path == "" {
		return ""
	}
	return strings.ToLower(u.Hostname() + "/" + path)
}
