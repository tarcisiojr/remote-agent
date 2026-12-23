// Package netguard classifica endereços de rede para quem conecta a um destino que outra
// pessoa escolheu: os webhooks e o proxy de saída. A conferência é do IP da conexão, já
// depois do DNS.
package netguard

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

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
	// private são as faixas que uma empresa usa na rede dela: RFC 1918, CGNAT e ULA.
	private = prefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7")
	// inside são as faixas IPv4 que não são da internet (RFC 6890).
	inside = prefixes("10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4")
	// internet6 é o que o IPv6 usa na internet; fora daí, nada passa. Dentro, as
	// exceções: as faixas de documentação e as que embutem um IPv4 (6to4 e
	// Teredo), que levariam a um endereço de dentro.
	internet6 = netip.MustParsePrefix("2000::/3")
	inside6   = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
)

// A maior exceção que se aceita: em IPv6, a rede de um local (RFC 4193). Uma mais
// larga abriria redes que ninguém conferiu, com metadados de outra nuvem.
const (
	minBits4 = 8
	minBits6 = 48
)

// Ranges são faixas de rede.
type Ranges []netip.Prefix

// Contains diz se o endereço está em alguma delas.
func (r Ranges) Contains(addr netip.Addr) bool {
	return slices.ContainsFunc(r, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// ParseRanges lê as exceções da instalação: faixas internas separadas por vírgula.
func ParseRanges(cidrs string) (Ranges, error) {
	var out Ranges
	for _, raw := range strings.Split(cidrs, ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		p, err := netip.ParsePrefix(raw)
		if err != nil || p.Addr().Is4In6() || p != p.Masked() {
			return nil, fmt.Errorf("%q não é uma faixa de rede (ex.: 10.20.0.0/16)", raw)
		}
		if p.Addr().Is4() && p.Bits() < minBits4 || p.Addr().Is6() && p.Bits() < minBits6 {
			return nil, fmt.Errorf("a faixa %s é larga demais: libere só a rede dos destinos, com /%d ou mais em IPv4 e /%d ou mais em IPv6", raw, minBits4, minBits6)
		}
		if slices.ContainsFunc(embedded, p.Overlaps) {
			return nil, fmt.Errorf("a faixa %s leva a endereços IPv4: libere a faixa IPv4 dos destinos", raw)
		}
		out = append(out, p)
	}
	return out, nil
}

// Never diz se o endereço não se alcança nem com uma exceção. Espera um endereço sem IPv4
// mapeado (Unmap); o que não se lê e o que tem zona também contam.
func Never(addr netip.Addr) bool {
	return !addr.IsValid() || addr.Zone() != "" || Ranges(never).Contains(addr)
}

// Private diz se o endereço é das faixas que uma empresa usa na rede dela.
func Private(addr netip.Addr) bool { return Ranges(private).Contains(addr) }

// Internet diz se o endereço é da internet.
func Internet(addr netip.Addr) bool {
	if Never(addr) {
		return false
	}
	if addr.Is4() {
		return !Ranges(inside).Contains(addr)
	}
	return internet6.Contains(addr) && !Ranges(inside6).Contains(addr)
}

// Target é o endereço a que se chega: o IPv4 mapeado em IPv6 e o de NAT64 (RFC 6052) são
// o IPv4 que levam dentro.
func Target(addr netip.Addr) netip.Addr {
	if nat64.Contains(addr) {
		b := addr.As16()
		return netip.AddrFrom4([4]byte(b[12:]))
	}
	return addr.Unmap()
}
