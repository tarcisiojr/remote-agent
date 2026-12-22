package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

// PolicySource é o control plane, que decide a allowlist a partir dos destinos
// da instalação e do que o administrador liberou ou desligou.
type PolicySource struct {
	// URL é a base do control plane (ex.: http://controlplane:8090).
	URL   string
	Token string
	// Base são os destinos da instalação (EGRESS_ALLOW).
	Base     []string
	Interval time.Duration
	Client   *http.Client
}

// FollowPolicy consulta o control plane até ctx acabar. Até a primeira resposta
// nada passa; se ele sair do ar, a última allowlist recebida continua valendo.
func (p *Proxy) FollowPolicy(ctx context.Context, src PolicySource) {
	p.SetAllowlist(Allowlist{})
	wait := time.Duration(0)
	synced := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		err := p.syncOnce(ctx, src)
		if p.Synced != nil && ctx.Err() == nil {
			p.Synced(err)
		}
		switch {
		case err == nil:
			if !synced {
				p.Log.Info("egress: lista de rede recebida do control plane")
			}
			synced, wait = true, src.Interval
		case synced:
			p.Log.Warn("egress: falha ao consultar a lista de rede; mantendo a última", "erro", err)
			wait = src.Interval
		default:
			p.Log.Warn("egress: sem lista de rede ainda; nada passa até o control plane responder", "erro", err)
			wait = min(src.Interval, 2*time.Second)
		}
	}
}

func (p *Proxy) syncOnce(ctx context.Context, src PolicySource) error {
	blocked := p.blocked.take()
	allow, err := fetchPolicy(ctx, src, protocol.EgressSync{Base: src.Base, Blocked: blocked})
	if err != nil {
		p.blocked.merge(blocked) // vão na próxima tentativa
		return err
	}
	p.SetAllowlist(ParseAllowlist(strings.Join(allow, ",")))
	return nil
}

func fetchPolicy(ctx context.Context, src PolicySource, body protocol.EgressSync) ([]string, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(src.URL, "/")+protocol.EgressPolicyPath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+src.Token)
	req.Header.Set("Content-Type", "application/json")
	client := src.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("control plane respondeu %s", resp.Status)
	}
	var policy protocol.EgressPolicy
	if err := json.NewDecoder(resp.Body).Decode(&policy); err != nil {
		return nil, fmt.Errorf("resposta inválida do control plane: %w", err)
	}
	return policy.Allow, nil
}
