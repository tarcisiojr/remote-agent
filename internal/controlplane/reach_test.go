package controlplane

import (
	"slices"
	"strings"
	"testing"
)

func TestIntersecaoDeDestinos(t *testing.T) {
	for name, c := range map[string]struct{ a, b, want string }{
		"exato com exato":      {"pypi.org", "pypi.org", "pypi.org"},
		"exatos diferentes":    {"pypi.org", "npmjs.org", ""},
		"exato com sufixo":     {"api.exemplo.com", ".exemplo.com", "api.exemplo.com"},
		"o próprio nome":       {"exemplo.com", ".exemplo.com", "exemplo.com"},
		"sufixo com sufixo":    {".exemplo.com", ".a.exemplo.com", ".a.exemplo.com"},
		"sufixos disjuntos":    {".exemplo.com", ".exemplo.org", ""},
		"parecido não é":       {"maisexemplo.com", ".exemplo.com", ""},
		"exato não dá sufixo":  {"exemplo.com", ".a.exemplo.com", ""},
		"vazia":                {"", "pypi.org", ""},
		"vários, sem repetir":  {".exemplo.com pypi.org", "a.exemplo.com .exemplo.com npmjs.org pypi.org", ".exemplo.com pypi.org"},
		"o menor de cada lado": {".exemplo.com x.acme.org", "b.exemplo.com .acme.org", "b.exemplo.com x.acme.org"},
	} {
		a, b, want := strings.Fields(c.a), strings.Fields(c.b), strings.Fields(c.want)
		for _, got := range [][]string{IntersectHosts(a, b), IntersectHosts(b, a)} {
			if got == nil || !slices.Equal(got, want) && len(got)+len(want) > 0 {
				t.Errorf("%s: veio %v, esperado %v", name, got, want)
			}
		}
	}
}

func TestLimiteAusenteNaoEVazio(t *testing.T) {
	hosts := []string{"pypi.org"}
	if got := NarrowHosts(hosts, nil); !slices.Equal(got, hosts) {
		t.Errorf("sem limite: %v", got)
	}
	if got := NarrowHosts(hosts, []string{}); got == nil || len(got) != 0 {
		t.Errorf("limite vazio: %v", got)
	}
	if BothLimits(nil, nil) != nil {
		t.Error("dois ausentes são ausente")
	}
	if got := BothLimits(nil, []string{}); got == nil || len(got) != 0 {
		t.Errorf("vazio com ausente: %v", got)
	}
	if got := BothLimits(hosts, nil); !slices.Equal(got, hosts) {
		t.Errorf("com ausente: %v", got)
	}
	if got := BothLimits([]string{}, hosts); got == nil || len(got) != 0 {
		t.Errorf("vazio com lista: %v", got)
	}
}

func FuzzAlcanceNuncaPassaDoTeto(f *testing.F) {
	f.Add(".exemplo.com pypi.org", "a.exemplo.com", ".a.exemplo.com pypi.org", "b.a.exemplo.com")
	f.Add("exemplo.com", ".com", "", "exemplo.com")
	f.Fuzz(func(t *testing.T, ceiling, list, limit, host string) {
		// Os nomes chegam normalizados: nenhum tem rótulo vazio.
		for _, item := range strings.Fields(ceiling + " " + list + " " + limit + " " + host) {
			if slices.Contains(strings.Split(strings.TrimPrefix(item, "."), "."), "") {
				t.Skip()
			}
		}
		c, l, m := strings.Fields(ceiling), strings.Fields(list), strings.Fields(limit)
		got := NarrowHosts(NarrowHosts(c, l), m)
		if !HostsWithin(got, c) || !HostsWithin(got, l) && l != nil || !HostsWithin(got, m) && m != nil {
			t.Fatalf("%q ∩ %q ∩ %q = %q", c, l, m, got)
		}
		// E não perde nada: o que as três alcançam, o resultado alcança.
		all := HostWithin(c, host) && (l == nil || HostWithin(l, host)) && (m == nil || HostWithin(m, host))
		if all != HostWithin(got, host) {
			t.Fatalf("%q em %q ∩ %q ∩ %q: %v", host, c, l, m, !all)
		}
		if joined := JoinHosts(c, l); !HostsWithin(c, joined) || !HostsWithin(l, joined) {
			t.Fatalf("%q ∪ %q = %q", c, l, joined)
		}
	})
}
