package outbound

import (
	"net/netip"
	"strings"
	"testing"
)

// refused são endereços que nenhum pedido alcança sem uma exceção.
var refused = []string{
	"127.0.0.1", "127.8.8.8", "0.0.0.0", "10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", // de dentro
	"169.254.169.254", "169.254.170.2", "168.63.129.16", "100.100.100.200", // metadados das nuvens
	"100.64.0.1", "100.127.255.254", // CGNAT
	"192.0.0.1", "192.0.2.1", "192.88.99.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.1.1.1", "240.0.0.1", "255.255.255.255",
	"::", "::1", "fe80::1", "fec0::1", "fc00::1", "fd12:3456::1", "fd00:ec2::254", "ff02::1", "100::1", "2001:db8::1", "3fff::1",
	// IPv4 dentro de IPv6: mapeado, compatível, NAT64, 6to4 e Teredo.
	"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1", "64:ff9b::a00:1", "64:ff9b:1::a00:1", "2002:7f00:1::", "2001:0:a00:1::",
}

func TestEnderecosProibidos(t *testing.T) {
	for _, addr := range refused {
		if (Guard{}).Allows(netip.MustParseAddr(addr)) {
			t.Errorf("%s passou", addr)
		}
	}
	for _, addr := range []string{"8.8.8.8", "1.1.1.1", "172.32.0.1", "100.128.0.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !(Guard{}).Allows(netip.MustParseAddr(addr)) {
			t.Errorf("%s foi recusado", addr)
		}
	}
	if (Guard{}).Allows(netip.Addr{}) || (Guard{}).Allows(netip.MustParseAddr("fe80::1%en0")) {
		t.Error("endereço inválido ou com zona passou")
	}
	if err := (Guard{}).control("tcp", "sem porta", nil); err == nil {
		t.Error("endereço que não se lê passou")
	}
}

func TestExcecoesDaInstalacao(t *testing.T) {
	g, err := NewGuard(" 10.20.0.0/16, ,fd12::/48,169.254.0.0/16,192.0.0.0/24,fd00:ec2::/48,fd20:ce::/48,fd00:c1::/48,fd00:42::/48")
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]bool{
		"10.20.1.1": true, "::ffff:10.20.1.1": true, "10.21.0.1": false, "fd12::1": true, "fd13::1": false, "127.0.0.1": false,
		"192.0.0.1": true, "192.0.0.192": false, "fd00:ec2::254": false, "fd00:ec2::23": false, "fd20:ce::1": true, "fd20:ce::254": false,
		"fd00:c1::a9fe:a9fe": false, "fd00:42::42": false,
		"169.254.169.254": false, // as credenciais da máquina não saem nem com exceção
	} {
		if g.Allows(netip.MustParseAddr(addr)) != want {
			t.Errorf("%s: %v", addr, !want)
		}
	}
	for _, bad := range []string{"10.20.0.1/16", "10.20.0.0", "rede", "0.0.0.0/0", "::/0", "::ffff:10.0.0.0/104", "fd00::/8", "fd12::/47", "2000::/3",
		"::/96", "64:ff9b::/96", "64:ff9b::a9fe:a9fe/128", "64:ff9b:1::/48", "2002:a9fe:a9fe::/48", "2001:0:a00::/48"} {
		if _, _, err := Transport("CIDRS", bad, "PROXY", ""); err == nil || !strings.Contains(err.Error(), "CIDRS") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"proxy:3128", "socks5://proxy", "http://", "http://user:segredo@%zz"} {
		if _, _, err := Transport("CIDRS", "", "PROXY", bad); err == nil || !strings.Contains(err.Error(), "PROXY") || strings.Contains(err.Error(), "segredo") {
			t.Errorf("proxy %q: %v", bad, err)
		}
	}
}
