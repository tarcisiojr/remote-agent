package main

import "testing"

func TestRelaySemTLSSoNoAmbienteLocal(t *testing.T) {
	for _, c := range []struct {
		agent, api string
		ok         bool
	}{
		{"wss://relay:8080", "https://relay:8080", true},
		{"ws://relay:8080", "https://relay:8080", false},
		{"wss://relay:8080", "http://relay:8080", false},
	} {
		if err := requireRelayTLS(c.agent, c.api); (err == nil) != c.ok {
			t.Errorf("%s %s: %v", c.agent, c.api, err)
		}
	}
}

func TestProviderDesconhecido(t *testing.T) {
	t.Setenv("CP_PROVIDER", "vmware")
	if _, err := computeProvider(); err == nil {
		t.Fatal("um provider desconhecido não pode cair no padrão")
	}
}
