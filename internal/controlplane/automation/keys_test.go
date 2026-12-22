package automation_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// Trocar a chave do servidor muda o segredo de todo webhook, que está gravado no
// GitHub e no GitLab: durante a troca, os dois valem, e o dono é avisado.
func TestTrocaDaChaveNaoDerrubaOsWebhooks(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	db := storetest.NewFaulty(a.Store)
	next := []byte(strings.Repeat("n", 32))
	with := func(keys agenttoken.Keys) *automation.Service {
		return automation.New(automation.Deps{
			Keys: keys, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: db, Sessions: a.Sessions,
			Accounts: cptest.Accounts{Username: "ana"}, SCM: cptest.SCM(a.Commenter), Log: cptest.QuietLog(),
		})
	}
	before, during, after := a.Auto, with(agenttoken.Keys{Current: next, Previous: cptest.Key}), with(agenttoken.Keys{Current: next})
	type hook struct {
		id   string
		send func(auto *automation.Service, secret string) error
		old  string
	}
	body := []byte(`{}`)
	hooks := map[string]hook{}
	for provider, repo := range map[string]string{cp.ProviderGitHub: "https://github.com/grupo/api", cp.ProviderGitLab: "https://gitlab.com/grupo/api"} {
		tr, secret, err := before.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: repo, Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		hooks[provider] = hook{tr.ID, func(auto *automation.Service, secret string) error {
			header := http.Header{"X-Hub-Signature-256": {sign(secret, body)}}
			if provider == cp.ProviderGitLab {
				header = gitlabHeader(secret)
			}
			_, err := auto.ReceiveRepo(ctx, provider, tr.ID, header, body)
			return err
		}, secret}
	}
	tool, secret := newTool(t, a, "")
	hooks["ferramenta"] = hook{tool.ID, func(auto *automation.Service, secret string) error {
		_, err := auto.VerifyTool(ctx, tool.ID, body, secret, "")
		return err
	}, secret}

	if err := during.AdoptKeys(ctx); err != nil {
		t.Fatal(err)
	}
	for name, h := range hooks {
		_, fresh, err := during.WebhookSecret(ctx, a.Ana, h.id)
		if err != nil || fresh == h.old {
			t.Fatalf("%s: a tela mostra o segredo novo: %v", name, err)
		}
		if err := h.send(during, h.old); err != nil {
			t.Errorf("%s: o antigo durante a troca: %v", name, err)
		}
		if err := h.send(during, "errado"); err == nil {
			t.Errorf("%s: qualquer outro continua recusado", name)
		}
		// Nenhum evento chegou com o novo: mesmo assim, o antigo sai com a chave.
		if err := h.send(after, h.old); err == nil {
			t.Errorf("%s: o antigo deveria ter deixado de valer com a chave", name)
		}
		if _, again, err := after.WebhookSecret(ctx, a.Ana, h.id); err != nil || again != fresh {
			t.Errorf("%s: quem perdeu a troca ainda vê o novo: %v", name, err)
		}
		if err := h.send(during, fresh); err != nil {
			t.Errorf("%s: o novo durante a troca: %v", name, err)
		}
		if err := h.send(after, fresh); err != nil {
			t.Errorf("%s: o novo depois da troca: %v", name, err)
		}
	}
}

// A chave foi trocada sem a anterior: o hash que ficou no banco não pode manter
// valendo o segredo dela.
func TestChaveTrocadaSemAAnteriorRecusaOSegredoAntigo(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	var logs strings.Builder
	with := func(keys agenttoken.Keys) *automation.Service {
		return automation.New(automation.Deps{Keys: keys, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: a.Store, Sessions: a.Sessions,
			Accounts: cptest.Accounts{Username: "ana"}, SCM: cptest.SCM(a.Commenter), Log: slog.New(slog.NewTextHandler(&logs, nil))})
	}
	start := func(keys agenttoken.Keys) *automation.Service {
		t.Helper()
		auto := with(keys)
		if err := auto.AdoptKeys(ctx); err != nil {
			t.Fatal(err)
		}
		return auto
	}
	changes := func() (out []string) {
		entries, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
		for _, e := range entries {
			if e.Action == "platform.key_changed" {
				out = append(out, e.Detail)
			}
		}
		return out
	}
	start(agenttoken.Keys{Current: cptest.Key})
	tr, old := cptest.NewTrigger(t, a)
	send := func(auto *automation.Service, secret string) error {
		_, err := auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), []byte(`{}`))
		return err
	}
	if len(changes()) != 0 {
		t.Fatal("a primeira partida não é uma troca")
	}

	next := []byte(strings.Repeat("n", 32))
	for range 2 { // a segunda partida não avisa de novo
		after := start(agenttoken.Keys{Current: next})
		if err := send(after, old); err == nil {
			t.Error("o segredo da chave que saiu deveria ser recusado")
		}
		_, fresh, err := after.WebhookSecret(ctx, a.Ana, tr.ID)
		if err != nil || fresh == old {
			t.Fatalf("a tela precisa mostrar o novo: %v", err)
		}
		if err := send(after, fresh); err != nil {
			t.Errorf("o novo: %v", err)
		}
	}
	if got := changes(); len(got) != 1 || !strings.Contains(got[0], "sem a anterior") {
		t.Errorf("auditoria: %q", got)
	}
	if !strings.Contains(logs.String(), "AGENT_KEY_PREVIOUS") {
		t.Error("o log diz o que falta ao administrador")
	}
	fingerprint, _ := a.Store.KeyFingerprint(ctx)
	for _, secret := range []string{string(next), string(cptest.Key)} {
		if strings.Contains(logs.String(), secret) || strings.Contains(fingerprint, secret) {
			t.Error("a chave não pode aparecer")
		}
	}

	// O conserto do guia: a antiga como anterior volta a ser aceita.
	if err := send(start(agenttoken.Keys{Current: next, Previous: cptest.Key}), old); err != nil {
		t.Errorf("com a anterior de volta: %v", err)
	}
	// E a troca feita como o guia manda também fica registrada.
	third := []byte(strings.Repeat("t", 32))
	start(agenttoken.Keys{Current: third, Previous: next})
	if got := changes(); len(got) != 2 {
		t.Errorf("auditoria: %q", got)
	}
}

// Só os segredos que já não saíam da chave quando a plataforma passou a conferi-la
// continuam valendo pelo hash.
func TestSegredoSorteadoSegueAceito(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	db := storetest.NewFaulty(a.Store)
	with := func(keys agenttoken.Keys) *automation.Service {
		return automation.New(automation.Deps{Keys: keys, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: db, Sessions: a.Sessions,
			Accounts: cptest.Accounts{Username: "ana"}, SCM: cptest.SCM(a.Commenter), Log: cptest.QuietLog()})
	}
	derived, _ := cptest.NewTrigger(t, a)
	base, _ := a.Store.GetTrigger(ctx, derived.ID)
	sum := sha256.Sum256([]byte("sorteado"))
	for id, change := range map[string]func(*cp.Trigger){
		"trg-sorteado":   func(tr *cp.Trigger) { tr.SecretHash = hex.EncodeToString(sum[:]) },
		"trg-restaurado": func(tr *cp.Trigger) { tr.SecretHash = "" },
		"trg-github":     func(tr *cp.Trigger) { tr.Provider, tr.SecretHash = cp.ProviderGitHub, "outro" },
	} {
		tr := base
		tr.ID = id
		change(&tr)
		if err := a.Store.CreateTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	next := []byte(strings.Repeat("n", 32))
	during := with(agenttoken.Keys{Current: next, Previous: cptest.Key})
	for _, method := range []string{"KeyFingerprint", "ListTriggers", "MarkSecretDrawn", "SetKeyFingerprint"} {
		db.Fail(method)
		if err := during.AdoptKeys(ctx); err == nil {
			t.Errorf("%s: a falha precisa impedir a partida", method)
		}
	}
	db.Fail()
	if err := during.AdoptKeys(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{derived.ID, "trg-sorteado", "trg-restaurado", "trg-github"} {
		if tr, _ := a.Store.GetTrigger(ctx, id); tr.SecretDrawn != (id == "trg-sorteado") {
			t.Errorf("%s: sorteado=%v", id, tr.SecretDrawn)
		}
	}
	after := with(agenttoken.Keys{Current: next})
	if _, err := after.ReceiveRepo(ctx, cp.ProviderGitLab, "trg-sorteado", gitlabHeader("sorteado"), []byte(`{}`)); err != nil {
		t.Errorf("o sorteado não depende da chave: %v", err)
	}
	if _, _, err := after.WebhookSecret(ctx, a.Ana, "trg-sorteado"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("só há o hash dele: %v", err)
	}
	if _, _, err := after.WebhookSecret(ctx, a.Ana, "trg-restaurado"); err != nil {
		t.Errorf("sem hash, vale o da chave: %v", err)
	}
}

func TestDonoFicaSabendoDoSegredoAntigo(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr, secret := cptest.NewTrigger(t, a)
	auto := automation.New(automation.Deps{
		Keys: agenttoken.Keys{Current: []byte(strings.Repeat("n", 32)), Previous: cptest.Key}, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: a.Store,
		Sessions: a.Sessions, Accounts: cptest.Accounts{Username: "ana"}, SCM: cptest.SCM(a.Commenter), Log: cptest.QuietLog(),
	})
	if err := auto.AdoptKeys(ctx); err != nil {
		t.Fatal(err)
	}
	issue := []byte(`{"object_kind":"issue","user":{"username":"ana"},"project":{"path_with_namespace":"grupo/api","web_url":"https://gitlab.com/grupo/api"},
		"object_attributes":{"iid":7,"title":"Bug","action":"update","state":"opened"},"labels":[{"title":"agent"}],"changes":{"labels":{"previous":[],"current":[{"title":"agent"}]}}}`)
	_, fresh, _ := auto.WebhookSecret(ctx, a.Ana, tr.ID)
	for s, warned := range map[string]bool{secret: true, fresh: false} {
		header := gitlabHeader(s)
		header.Set("X-Gitlab-Event", "Issue Hook")
		out, err := auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, header, issue)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := a.Store.GetTrigger(ctx, tr.ID); strings.Contains(got.LastEvent, "segredo antigo") != warned {
			t.Errorf("avisou? esperava %v: %q (%q)", warned, got.LastEvent, out.Result)
		}
	}
	auto.Wait()
	a.Svc.Wait()
}
