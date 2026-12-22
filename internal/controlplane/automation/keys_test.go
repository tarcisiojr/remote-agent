package automation_test

import (
	"context"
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

func TestAdotarAChaveNova(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	db := storetest.NewFaulty(a.Store)
	with := func(keys agenttoken.Keys) *automation.Service {
		return automation.New(automation.Deps{Keys: keys, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: db, Sessions: a.Sessions,
			Accounts: cptest.Accounts{Username: "ana"}, SCM: cptest.SCM(a.Commenter), Log: cptest.QuietLog()})
	}
	next := []byte(strings.Repeat("n", 32))
	derived, _ := cptest.NewTrigger(t, a)
	before, _ := a.Store.GetTrigger(ctx, derived.ID)
	drawn := before // de antes de os segredos saírem da chave
	drawn.ID, drawn.SecretHash = "trg-sorteado", "hash-sorteado"
	if err := a.Store.CreateTrigger(ctx, drawn); err != nil {
		t.Fatal(err)
	}
	hash := func(id string) string { tr, _ := a.Store.GetTrigger(ctx, id); return tr.SecretHash }
	if err := with(agenttoken.Keys{Current: next}).AdoptKeys(ctx); err != nil || hash(derived.ID) != before.SecretHash {
		t.Errorf("sem troca em andamento, nada muda: %v", err)
	}
	during := with(agenttoken.Keys{Current: next, Previous: cptest.Key})
	for _, method := range []string{"ListTriggers", "SetTriggerSecretHash"} {
		db.Fail(method)
		if err := during.AdoptKeys(ctx); err == nil {
			t.Errorf("%s: a falha precisa impedir a partida", method)
		}
	}
	db.Fail()
	for range 2 { // e outra partida não muda mais nada
		if err := during.AdoptKeys(ctx); err != nil || hash(derived.ID) == before.SecretHash || hash(drawn.ID) != "hash-sorteado" {
			t.Errorf("%v %q %q", err, hash(derived.ID), hash(drawn.ID))
		}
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
