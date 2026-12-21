package network

import (
	"strings"

	cp "remote-agents/internal/controlplane"
)

// NormalizeHost transforma o que o administrador digitou num destino da
// allowlist; ver cp.NormalizeHost.
func NormalizeHost(raw string) (string, error) { return cp.NormalizeHost(raw) }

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
