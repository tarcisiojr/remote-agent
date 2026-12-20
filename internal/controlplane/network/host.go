package network

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"

	cp "remote-agents/internal/controlplane"
)

// NormalizeHost transforma o que o administrador digitou ou colou num destino
// da allowlist. Aceita URL ("https://pypi.org/simple"), domínio ("PyPI.org") e
// curinga ("*.exemplo.com" ou ".exemplo.com", que valem também para os
// subdomínios).
//
// Recusa IP, nome sem ponto e sufixo público ("com.br", "github.io"): liberar
// um sufixo liberaria todos os sites embaixo dele.
//
//	NormalizeHost("https://*.Exemplo.com:443/x") // ".exemplo.com", nil
func NormalizeHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.Index(h, "://"); i >= 0 {
		u, err := url.Parse(strings.Replace(h, "*.", "wildcard-placeholder.", 1))
		if err != nil {
			return "", invalid("o endereço não é uma URL válida")
		}
		h = strings.Replace(u.Hostname(), "wildcard-placeholder.", "*.", 1)
	}
	h, _, _ = strings.Cut(h, "/")
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.TrimSuffix(h, ".")
	wildcard := strings.HasPrefix(h, "*.") || strings.HasPrefix(h, ".")
	name := strings.TrimPrefix(strings.TrimPrefix(h, "*"), ".")
	if err := checkName(name); err != nil {
		return "", err
	}
	if wildcard {
		return "." + name, nil
	}
	return name, nil
}

func checkName(name string) error {
	if name == "" {
		return invalid("informe um domínio")
	}
	if net.ParseIP(strings.Trim(name, "[]")) != nil {
		return invalid("use o domínio, não o IP: o proxy só libera por nome")
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 || len(name) > 253 {
		return invalid("informe um domínio completo, como pypi.org")
	}
	for _, l := range labels {
		if !validLabel(l) {
			return invalid(fmt.Sprintf("%q não é um domínio válido", name))
		}
	}
	if suffix, _ := publicsuffix.PublicSuffix(name); suffix == name {
		return invalid(fmt.Sprintf("%s é um sufixo público: liberaria todos os sites dele", name))
	}
	return nil
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for _, c := range l {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func invalid(msg string) error { return fmt.Errorf("%w: %s", cp.ErrInvalidInput, msg) }

// uploadHosts são serviços que aceitam envio de arquivos de qualquer pessoa:
// liberá-los abre um caminho para os dados saírem da sandbox.
var uploadHosts = []string{
	"github.com", "githubusercontent.com", "gitlab.com", "bitbucket.org", "npmjs.org", "npmjs.com", "rubygems.org",
	"pypi.org", "amazonaws.com", "googleapis.com", "blob.core.windows.net", "pastebin.com", "huggingface.co",
	"ngrok.io", "ngrok-free.app", "docker.io", "docker.com", "dropbox.com", "drive.google.com", "transfer.sh",
	"file.io", "discord.com", "slack.com", "telegram.org", "webhook.site", "requestbin.com", "pipedream.net",
}

// AcceptsUploads informa se o destino recebe arquivos de qualquer pessoa.
func AcceptsUploads(host string) bool {
	name := strings.TrimPrefix(host, ".")
	for _, u := range uploadHosts {
		if name == u || strings.HasSuffix(name, "."+u) || (host[0] == '.' && strings.HasSuffix(u, "."+name)) {
			return true
		}
	}
	return false
}
