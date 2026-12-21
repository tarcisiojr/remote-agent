package agentd

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// hookedSessions simula os hooks do Claude Code com um alerta próprio em s2.
type hookedSessions struct{ *fakeSessions }

func (h hookedSessions) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	list, err := h.fakeSessions.List(ctx)
	for i := range list {
		if list[i].Name == "s2" {
			list[i].Alert = &protocol.SessionAlert{Kind: protocol.AlertDone, Text: "dos hooks"}
		}
	}
	return list, err
}

func alerts(t *testing.T, n *SessionNotes) map[string]string {
	t.Helper()
	list, err := n.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range list {
		if s.Alert != nil {
			out[s.Name] = s.Alert.Kind + ":" + s.Alert.Text
		}
	}
	return out
}

func TestPedidoDoAgenteViraAlertaEmQualquerAgente(t *testing.T) {
	inner := newFakeSessions("s1", "s2")
	n := &SessionNotes{SessionManager: hookedSessions{inner}}
	n.Note("s1", "Qual banco usar?\nO projeto não diz.", "")
	n.Note("s2", "Pergunta pelo MCP", "")
	n.Note("fechada", "x", "A")
	got := alerts(t, n)
	if got["s1"] != "question:Qual banco usar? O projeto não diz." || got["s2"] != "done:dos hooks" {
		t.Fatalf("o alerta dos hooks vale; nas outras, a anotação: %v", got)
	}
	if slices.Contains(n.WaitingFor("A"), "fechada") {
		t.Fatal("sessão que fechou é esquecida")
	}

	n.Input("s1", []byte("\x1b[A"))
	if alerts(t, n)["s1"] == "" {
		t.Fatal("seta não responde")
	}
	n.Input("s1", []byte("P"))
	if alerts(t, n)["s1"] != "" {
		t.Fatal("a pessoa respondeu no terminal")
	}
	n.Input("sem-nota", []byte("x"))

	n.Note("s1", "Pede a variável STRIPE_KEY: testes", "STRIPE_KEY")
	n.Note("s1", "", "STRIPE_KEY")
	if waiting := n.WaitingFor("OUTRA"); waiting != nil {
		t.Fatalf("ninguém espera OUTRA: %v", waiting)
	}
	if waiting := n.WaitingFor("STRIPE_KEY"); !slices.Equal(waiting, []string{"s1"}) {
		t.Fatalf("quem espera: %v", waiting)
	}
	if n.WaitingFor("STRIPE_KEY") != nil || alerts(t, n)["s1"] != "" {
		t.Fatal("entregue, a sessão deixa de esperar e o alerta sai")
	}

	inner.listErr = errors.New("tmux fora")
	if _, err := n.List(context.Background()); err == nil {
		t.Fatal("o erro das sessões segue")
	}
}

func TestAnotacaoChegaPeloRelay(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	notes := &SessionNotes{SessionManager: newFakeSessions("s1")}
	cfg.OnNote = notes.Note
	startAgentWith(t, srv, cfg, notes, nil)
	note := func(url string) int {
		resp, err := http.Post(url+"/v1/sandboxes/sbx-1/sessions/s1/notes", "application/json", strings.NewReader(`{"text":"Posso apagar?"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if status := note(ts.URL); status != http.StatusNoContent {
		t.Fatalf("anotar: %d", status)
	}
	if got := alerts(t, notes)["s1"]; got != "question:Posso apagar?" {
		t.Fatalf("alerta: %q", got)
	}

	srv2, ts2 := startRelay(t)
	startAgentWith(t, srv2, testConfig(t, ts2), newFakeSessions("s1"), nil)
	if status := note(ts2.URL); status != http.StatusBadGateway {
		t.Fatalf("agentd sem anotações recusa: %d", status)
	}
}
