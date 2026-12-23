package netguard

import (
	"net/netip"
	"testing"
)

func TestClassificacao(t *testing.T) {
	for addr, want := range map[string][3]bool{ // nunca, privado, internet
		"8.8.8.8":              {false, false, true},
		"2606:4700:4700::1111": {false, false, true},
		"10.0.0.1":             {false, true, false},
		"172.31.0.1":           {false, true, false},
		"172.32.0.1":           {false, false, true},
		"192.168.1.1":          {false, true, false},
		"100.64.0.1":           {false, true, false},
		"100.100.100.200":      {true, true, false},
		"fd12::1":              {false, true, false},
		"fd00:ec2::254":        {true, true, false},
		"169.254.169.254":      {true, false, false},
		"fe80::1":              {true, false, false},
		"fe80::1%en0":          {true, false, false},
		"224.0.0.1":            {true, false, false},
		"ff02::1":              {true, false, false},
		"0.0.0.0":              {true, false, false},
		"::":                   {true, false, false},
		"127.0.0.1":            {false, false, false},
		"198.18.0.1":           {false, false, false},
		"2001:db8::1":          {false, false, false},
		"2002:a00:1::":         {false, false, false},
	} {
		a := netip.MustParseAddr(addr)
		if got := [3]bool{Never(a), Private(a), Internet(a)}; got != want {
			t.Errorf("%s: %v, esperado %v", addr, got, want)
		}
	}
	if !Never(netip.Addr{}) || Internet(netip.Addr{}) {
		t.Error("endereço inválido passou")
	}
}

func TestIPv4DentroDeIPv6(t *testing.T) {
	for addr, want := range map[string]string{
		"::ffff:10.0.0.1": "10.0.0.1", "64:ff9b::a9fe:a9fe": "169.254.169.254", "64:ff9b::808:808": "8.8.8.8",
		"10.0.0.1": "10.0.0.1", "2606:4700::1": "2606:4700::1", "64:ff9b:1::a00:1": "64:ff9b:1::a00:1",
	} {
		if got := Target(netip.MustParseAddr(addr)); got.String() != want {
			t.Errorf("%s: %s, esperado %s", addr, got, want)
		}
	}
}

func TestFaixasDeclaradas(t *testing.T) {
	ranges, err := ParseRanges(" 10.20.0.0/16, ,fd12::/48")
	if err != nil || len(ranges) != 2 || !ranges.Contains(netip.MustParseAddr("10.20.1.1")) || ranges.Contains(netip.MustParseAddr("10.21.0.1")) {
		t.Fatalf("%v %v", ranges, err)
	}
	for _, bad := range []string{"rede", "10.20.0.0", "10.20.0.1/16", "0.0.0.0/0", "::/0", "fd00::/8", "::ffff:10.0.0.0/104", "64:ff9b::/96", "2002:a00::/48"} {
		if _, err := ParseRanges("10.0.0.0/8," + bad); err == nil {
			t.Errorf("%s foi aceita", bad)
		}
	}
}
