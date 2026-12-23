// Package webcookie dá nome aos cookies da plataforma.
//
// Um preview roda código de alguém num endereço vizinho e pode gravar cookies no domínio
// pai. Com o prefixo __Host-, o navegador recusa o cookie que venha com Domain: o que a
// plataforma lê é sempre o que ela gravou. O prefixo exige HTTPS; sem ele, como no ambiente
// local, o nome fica sem proteção.
//
// Exemplo:
//
//	webcookie.Name(webcookie.Session, true) // "__Host-ra_session"
package webcookie

import (
	"slices"
	"strings"
)

// Os cookies da plataforma, sem o prefixo.
const (
	// Session é o login no navegador.
	Session = "ra_session"
	// OAuth liga a ida a um provedor de login à volta.
	OAuth = "ra_oauth"
	// Preview abre o endereço de uma porta.
	Preview = "ra_preview"
	// LoginStep é o login à espera do segundo fator.
	LoginStep = "ra_login_step"
)

const hostPrefix = "__Host-"

// Name é o nome com que o cookie vai ao navegador. secure diz que a plataforma usa HTTPS.
func Name(base string, secure bool) string {
	if secure {
		return hostPrefix + base
	}
	return base
}

// Platform diz se o nome é de um cookie da plataforma, com ou sem o prefixo.
func Platform(name string) bool {
	if len(name) > len(hostPrefix) && strings.EqualFold(name[:len(hostPrefix)], hostPrefix) {
		name = name[len(hostPrefix):]
	}
	return slices.Contains([]string{Session, OAuth, Preview, LoginStep}, name)
}
