package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestAgenteContaOAndamentoEPergunta(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h, c)
	tools := connectTools(t, h.ts.URL, sb.ID)
	if !strings.Contains(tools.InitializeResult().Instructions, "ask_human") {
		t.Fatal("o agente precisa saber quando perguntar")
	}
	list, err := tools.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "list_preview_urls" || tool.Name == "get_ticket" {
			t.Errorf("%s não existe sem preview nem issue", tool.Name)
		}
	}

	if out, failed := callTool(t, tools, "report_progress", map[string]any{"text": " Testes\n  passando "}); failed {
		t.Fatalf("andamento: %s", out)
	}
	out, failed := callTool(t, tools, "ask_human", map[string]any{"question": "Qual banco usar?\nO projeto não diz.", "options": []string{"Postgres", " SQLite "}})
	if failed || !strings.Contains(out, "Termine a sua vez") || strings.Contains(out, `"issue"`) {
		t.Fatalf("pergunta fora de issue: %s", out)
	}
	for name, args := range map[string]map[string]any{
		"report_progress": {"text": strings.Repeat("a", 201)},
		"ask_human":       {"question": "x", "options": []string{"1", "2", "3", "4", "5", "6", "7"}},
	} {
		if out, failed := callTool(t, tools, name, args); !failed || !strings.Contains(out, "entrada inválida") {
			t.Errorf("%s inválido: %s", name, out)
		}
	}
	if out, failed := callTool(t, tools, "ask_human", map[string]any{"question": "x", "options": []string{" "}}); !failed || !strings.Contains(out, "cada opção") {
		t.Errorf("opção vazia: %s", out)
	}

	out, failed = callTool(t, tools, "request_secret", map[string]any{"name": "STRIPE_KEY", "reason": "Testes de pagamento"})
	if failed || !strings.Contains(out, "pedida") || strings.Contains(out, `"issue"`) {
		t.Fatalf("pedir variável: %s", out)
	}
	if out, failed := callTool(t, tools, "request_secret", map[string]any{"name": "AGENTD_TOKEN", "reason": "x"}); !failed || !strings.Contains(out, "entrada inválida") {
		t.Fatalf("nome reservado: %s", out)
	}

	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"?_expand=activity", "", nil)
	if status != http.StatusOK || !strings.Contains(body, `"action":"agent.progress"`) || !strings.Contains(body, `"detail":"Testes passando"`) ||
		!strings.Contains(body, `"detail":"Qual banco usar? O projeto não diz."`) {
		t.Fatalf("atividade: %d %s", status, body)
	}
}

// noteSink grava as anotações que chegariam às sessões.
type noteSink struct {
	envSink
	mu    sync.Mutex
	notes []string
}

func (n *noteSink) NoteSession(_ context.Context, sandboxID, session, text, want string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, sandboxID+" "+session+" "+want+" "+text)
	return nil
}

func TestPedidoDoAgenteViraAlertaDaSessao(t *testing.T) {
	h := newHarness(t)
	sb := newSandbox(t, h, h.login(t, ana))
	sink := &noteSink{}
	h.svc.UseEnv(sink)

	tools := connectSession(t, h.ts.URL, sb.ID, "s1")
	callTool(t, tools, "ask_human", map[string]any{"question": "Qual banco usar?"})
	callTool(t, tools, "request_secret", map[string]any{"name": "STRIPE_KEY", "reason": "Testes"})
	anonymous := connectSession(t, h.ts.URL, sb.ID, "")
	callTool(t, anonymous, "ask_human", map[string]any{"question": "Sem sessão"})
	forged := connectSession(t, h.ts.URL, sb.ID, "../s1")
	callTool(t, forged, "ask_human", map[string]any{"question": "Sessão inválida"})
	h.svc.Wait()

	want := []string{sb.ID + " s1  Qual banco usar?", sb.ID + " s1 STRIPE_KEY Pede a variável STRIPE_KEY: Testes"}
	if !slices.Equal(sink.notes, want) {
		t.Fatalf("anotações: %q", sink.notes)
	}
}
