package webhooks

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"syscall"
)

// errAddress é a recusa de um endereço. O texto não sai daqui: quem criou o
// webhook lê o mesmo motivo de um nome que não existe.
var errAddress = errors.New("endereço de rede não permitido")

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, p := range list {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

var (
	// never não abre nem com uma exceção da instalação: são os endereços em que
	// as nuvens entregam credenciais da máquina, e os que não são de ninguém.
	never = prefixes("0.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32", "::/128", "fe80::/10", "ff00::/8",
		"168.63.129.16/32",       // Azure
		"100.100.100.200/32",     // Alibaba
		"192.0.0.192/32",         // Oracle, na geração anterior
		"fd00:ec2::/32",          // AWS: metadados, credenciais de pods, DNS e horário
		"fd20:ce::254/128",       // Google
		"fd00:c1::a9fe:a9fe/128", // Oracle
		"fd00:42::42/128",        // Scaleway
	)
	// embedded são as faixas IPv6 que levam um IPv4 dentro: compatível, NAT64, 6to4
	// e Teredo. Uma exceção nelas abriria o IPv4 embutido, que pode ser de never.
	embedded = prefixes("::/96", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16")
	// inside são as faixas IPv4 que não são da internet (RFC 6890).
	inside = prefixes("10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4")
	// internet6 é o que o IPv6 usa na internet; fora daí, nada passa. Dentro, as
	// exceções: as faixas de documentação e as que embutem um IPv4 (6to4 e
	// Teredo), que levariam a um endereço de dentro.
	internet6 = netip.MustParsePrefix("2000::/3")
	inside6   = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
)

// A maior exceção que se aceita: em IPv6, a rede de um local (RFC 4193). Uma mais
// larga abriria redes que ninguém conferiu, com metadados de outra nuvem.
const (
	minBits4 = 8
	minBits6 = 48
)

func within(list []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// Guard decide a que endereços de rede um webhook chega. O valor zero só
// deixa passar os da internet.
type Guard struct {
	allowed []netip.Prefix
}

// NewGuard lê as exceções da instalação: faixas internas separadas por vírgula.
func NewGuard(cidrs string) (Guard, error) {
	g := Guard{}
	for _, raw := range strings.Split(cidrs, ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		p, err := netip.ParsePrefix(raw)
		if err != nil || p.Addr().Is4In6() || p != p.Masked() {
			return Guard{}, fmt.Errorf("%q não é uma faixa de rede (ex.: 10.20.0.0/16)", raw)
		}
		if p.Addr().Is4() && p.Bits() < minBits4 || p.Addr().Is6() && p.Bits() < minBits6 {
			return Guard{}, fmt.Errorf("a faixa %s é larga demais: libere só a rede dos destinos, com /%d ou mais em IPv4 e /%d ou mais em IPv6", raw, minBits4, minBits6)
		}
		if slices.ContainsFunc(embedded, p.Overlaps) {
			return Guard{}, fmt.Errorf("a faixa %s leva a endereços IPv4: libere a faixa IPv4 dos destinos", raw)
		}
		g.allowed = append(g.allowed, p)
	}
	return g, nil
}

// Allows diz se o endereço pode ser alcançado.
func (g Guard) Allows(addr netip.Addr) bool {
	addr = addr.Unmap() // ::ffff:10.0.0.1 é 10.0.0.1
	if !addr.IsValid() || addr.Zone() != "" || within(never, addr) {
		return false
	}
	if within(g.allowed, addr) {
		return true
	}
	if addr.Is4() {
		return !within(inside, addr)
	}
	return internet6.Contains(addr) && !within(inside6, addr)
}

// control recusa a conexão já com o IP escolhido, depois do DNS: um nome que
// muda de endereço entre a conferência e a conexão não passa.
func (g Guard) control(_, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil || !g.Allows(to.Addr()) {
		return errAddress
	}
	return nil
}
