package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// envRelay registra o que chegaria às sandboxes ligadas.
type envRelay struct {
	mu   sync.Mutex
	got  []string
	fail string // sandbox que não recebe
	hang string // sandbox que não responde, como um agentd antigo
	// fetches diz que as sandboxes buscam as próprias variáveis.
	fetches bool
}

func (r *envRelay) SetEnv(ctx context.Context, sandboxID, name, value string) error {
	if sandboxID == r.hang {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return err // como uma chamada de verdade com o prazo vencido
	}
	return r.record(sandboxID, "set "+name+"="+value)
}

func (r *envRelay) UnsetEnv(_ context.Context, sandboxID, name string) error {
	return r.record(sandboxID, "unset "+name)
}

// RefreshEnv é a de uma sandbox antiga, a não ser que fetches diga o contrário.
func (r *envRelay) RefreshEnv(ctx context.Context, sandboxID string) error {
	if !r.fetches {
		return cp.ErrVariablesOutdated
	}
	if sandboxID == r.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return r.record(sandboxID, "refresh")
}

func (r *envRelay) NoteSession(_ context.Context, sandboxID, session, text, want string) error {
	return r.record(sandboxID, "note "+session+" "+want+" "+text)
}

func (r *envRelay) record(sandboxID, what string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sandboxID == r.fail {
		return errors.New("desconectada")
	}
	r.got = append(r.got, sandboxID+" "+what)
	return nil
}

func TestVariavelSalvaChegaAsSandboxesLigadasDaPessoa(t *testing.T) {
	e := cptest.Setup(t, nil, cptest.Secrets{Vars: map[string]string{}})
	ctx := context.Background()
	relay := &envRelay{}
	value := "sk_1"
	if n := e.Svc.PushEnv(ctx, e.Ana, "STRIPE_KEY", &value); n != 0 {
		t.Fatal("sem entrega ligada, nada chega")
	}
	e.Svc.UseEnv(relay)
	a, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	b, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	other, _ := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.Svc.Wait()
	if _, err := e.Svc.Suspend(ctx, e.Ana, b.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()

	if n := e.Svc.PushEnv(ctx, e.Ana, "STRIPE_KEY", &value); n != 1 || relay.got[0] != a.ID+" set STRIPE_KEY=sk_1" {
		t.Fatalf("entrega: %d %v", n, relay.got)
	}
	if n := e.Svc.PushEnv(ctx, e.Ana, "STRIPE_KEY", nil); n != 1 || relay.got[1] != a.ID+" unset STRIPE_KEY" {
		t.Fatalf("apagar: %d %v", n, relay.got)
	}
	if n := e.Svc.PushEnv(ctx, e.Ana, "AGENTD_TOKEN", &value); n != 0 {
		t.Fatal("nome reservado não chega")
	}
	relay.fail = a.ID
	if n := e.Svc.PushEnv(ctx, e.Ana, "STRIPE_KEY", &value); n != 0 {
		t.Fatal("falha numa sandbox não conta")
	}
	for _, got := range relay.got {
		if strings.HasPrefix(got, other.ID) {
			t.Fatal("a variável é só das sandboxes da pessoa")
		}
	}
}

func TestSandboxQueNaoRespondeNaoSeguraAsOutras(t *testing.T) {
	e := cptest.Setup(t, nil, cptest.Secrets{Vars: map[string]string{}})
	ctx := context.Background()
	relay := &envRelay{}
	e.Svc.UseEnv(relay)
	a, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	b, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.Svc.Wait()
	value := "sk_1"
	// Cada uma parada por vez: a ordem da lista não importa.
	for i, pair := range [][2]string{{a.ID, b.ID}, {b.ID, a.ID}} {
		relay.hang = pair[0]
		short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		n := e.Svc.PushEnv(short, e.Ana, "STRIPE_KEY", &value)
		cancel()
		if n != 1 || relay.got[i] != pair[1]+" set STRIPE_KEY=sk_1" {
			t.Fatalf("a outra sandbox recebe mesmo com uma parada: %d %v", n, relay.got)
		}
	}

	relay.hang = ""
	e.Svc.PushEnvLater(e.Ana, "STRIPE_KEY", nil)
	e.Svc.Wait()
	if len(relay.got) != 4 {
		t.Fatalf("em segundo plano, chega às duas: %v", relay.got)
	}
}

func TestAgentePedeVariavelSemVerOValor(t *testing.T) {
	secrets := cptest.Secrets{Vars: map[string]string{"JA_TEM": "segredo"}}
	e := cptest.Setup(t, nil, secrets)
	ctx := context.Background()
	relay := &envRelay{}
	e.Svc.UseEnv(relay)
	sb, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.Svc.Wait()

	req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "STRIPE_KEY", " Testes\\n de pagamento ")
	if err != nil || req.Delivered || req.Reason != "Testes\\n de pagamento" || len(relay.got) != 0 {
		t.Fatalf("pedido: %+v %v %v", req, err, relay.got)
	}
	req, err = e.Svc.AgentRequestSecret(ctx, sb.ID, "JA_TEM", "Para o deploy")
	if err != nil || !req.Delivered || relay.got[0] != sb.ID+" set JA_TEM=segredo" {
		t.Fatalf("já existia: %+v %v %v", req, err, relay.got)
	}
	for name, reason := range map[string]string{"AGENTD_TOKEN": "x", "minuscula": "x", "OK": "", "LONGO": strings.Repeat("a", 301)} {
		if _, err := e.Svc.AgentRequestSecret(ctx, sb.ID, name, reason); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	relay.fail = sb.ID
	if _, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "JA_TEM", "x"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("entrega falhou: %v", err)
	}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, e.Store, e.Prov, nil, cptest.Secrets{Err: errors.New("cofre fora")})
	e.Svc.UseEnv(relay)
	if _, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "A", "x"); err == nil || !strings.Contains(err.Error(), "variáveis da pessoa") {
		t.Errorf("cofre fora: %v", err)
	}
	audit, _ := e.Store.TargetAudit(ctx, []string{sb.ID}, 10)
	var details []string
	for _, a := range audit {
		if a.Action == cp.AuditSecretRequest {
			details = append(details, a.Detail)
			if strings.Contains(a.Detail, "segredo") {
				t.Fatal("o valor nunca vai para a auditoria")
			}
		}
	}
	if len(details) != 2 {
		t.Fatalf("auditoria: %v", details)
	}

	if _, err := e.Svc.AgentRequestSecret(ctx, "sbx-nada", "A", "x"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox inexistente: %v", err)
	}
}

func TestAnotacaoDaSessaoEhDeMelhorEsforco(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	e.Svc.NoteSessionLater(context.Background(), "sbx-1", "s1", "sem Relay", "") // sem entrega ligada, nada acontece
	relay := &envRelay{fail: "sbx-2"}
	e.Svc.UseEnv(relay)
	e.Svc.NoteSessionLater(context.Background(), "sbx-1", "s1", cp.SecretNote("A", "testes"), "A")
	e.Svc.NoteSessionLater(context.Background(), "sbx-1", "", "sem sessão", "")
	e.Svc.NoteSessionLater(context.Background(), "sbx-1", "../s1", "sessão inválida", "")
	e.Svc.NoteSessionLater(context.Background(), "sbx-2", "s1", "desconectada só vira log", "")
	e.Svc.Wait()
	if len(relay.got) != 1 || relay.got[0] != "sbx-1 note s1 A Pede a variável A: testes" {
		t.Fatalf("anotações: %q", relay.got)
	}
}
