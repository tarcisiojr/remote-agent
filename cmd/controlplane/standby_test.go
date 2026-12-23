package main

import (
	"log/slog"
	"strings"
	"testing"

	"remote-agents/internal/metrics"
)

func TestReservaRecusaConfiguracaoErrada(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	base := map[string]string{
		"CP_STANDBY": "true", "POD_NAME": "controlplane-a", "POD_NAMESPACE": "ra-control", "CP_PROVIDER": "docker", "CP_AUTH_MODE": "dev",
		"CP_BLUEPRINTS_DIR": "../../deploy/blueprints", "CP_DATABASE_URL": "postgres://nada.invalid:1/x", "RELAY_API_TOKEN": strings.Repeat("r", 32), "AGENT_KEY": strings.Repeat("k", 32),
	}
	for name, tt := range map[string]struct {
		set  map[string]string
		want string
	}{
		"opção desconhecida":   {map[string]string{"CP_STANDBY": "sim"}, "CP_STANDBY"},
		"prazo curto":          {map[string]string{"CP_STANDBY_TTL": "2s"}, "CP_STANDBY_TTL"},
		"prazo longo":          {map[string]string{"CP_STANDBY_TTL": "1h"}, "CP_STANDBY_TTL"},
		"fora do Kubernetes":   {nil, "CP_PROVIDER=kubernetes"},
		"limite inválido":      {map[string]string{"CP_MAX_SANDBOXES_PER_USER": "0"}, "CP_MAX_SANDBOXES_PER_USER"},
		"chave curta":          {map[string]string{"AGENT_KEY": "curta"}, "chave"},
		"proxy inválido":       {map[string]string{"CP_WEBHOOK_PROXY": "ftp://x"}, "CP_WEBHOOK_PROXY"},
		"login não escolhido":  {map[string]string{"CP_AUTH_MODE": ""}, "CP_AUTH_MODE"},
		"catálogo que não lê":  {map[string]string{"CP_BLUEPRINTS_DIR": t.TempDir() + "/nada"}, "nada"},
		"CA do Relay que some": {map[string]string{"CP_RELAY_CA_FILE": "/nao/existe.crt"}, "nao/existe.crt"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range base {
				t.Setenv(key, value)
			}
			for key, value := range tt.set {
				t.Setenv(key, value)
			}
			got, err := waitTurn(t.Context(), quiet, metrics.New("controlplane", "teste"))
			if got != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestSemReservaNadaMuda(t *testing.T) {
	got, err := waitTurn(t.Context(), slog.New(slog.DiscardHandler), metrics.New("controlplane", "teste"))
	if got != nil || err != nil {
		t.Fatalf("%v %v", got, err)
	}
	// Tudo o que a partida e a parada chamam vale sem a vez.
	got.protect()
	got.retire()
	got.cut()
	got.leave()
	if requests, work := got.drain(); requests != drainLimit || work != waitLimit || got.checks() != nil || got.role() != "" {
		t.Errorf("%s %s", requests, work)
	}
}
