package network

import (
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"pypi.org":                        "pypi.org",
		"  PyPI.org. ":                    "pypi.org",
		"https://pypi.org/simple/":        "pypi.org",
		"https://*.Exemplo.com:443/x":     ".exemplo.com",
		"*.exemplo.com":                   ".exemplo.com",
		".exemplo.com":                    ".exemplo.com",
		"registry.exemplo.com.br:8443":    "registry.exemplo.com.br",
		"http://user@files.example.org/a": "files.example.org",
	} {
		if got, err := NormalizeHost(in); err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; quero %q", in, got, err, want)
		}
	}
}

func TestNormalizeHostRecusa(t *testing.T) {
	for _, in := range []string{"", "localhost", "10.0.0.1", "[::1]", "*.com", "com.br", ".com.br", "github.io", "exa mple.com", "-a.com", "a_b.com", "https://"} {
		if got, err := NormalizeHost(in); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("NormalizeHost(%q) = %q, %v; queria recusa", in, got, err)
		}
	}
}

func TestAcceptsUploads(t *testing.T) {
	for host, want := range map[string]bool{
		"github.com": true, "raw.githubusercontent.com": true, ".amazonaws.com": true, "s3.us-east-1.amazonaws.com": true,
		".com": true, "pypi.org": true, "files.pythonhosted.org": false, "deb.debian.org": false, ".debian.org": false,
	} {
		if got := AcceptsUploads(host); got != want {
			t.Errorf("AcceptsUploads(%q) = %v", host, got)
		}
	}
}
