package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

func TestSegredosQueNaoSeGravam(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	if err := e.vault.SetEnv(ctx, e.Ana.ID, "GERAL", "valor-geral"); err != nil {
		t.Fatal(err)
	}
	e.put(t, e.Ana.ID, siteRepo, "DE_OUTRO_REPO", "valor-de-outro-repo")
	e.put(t, "web", "", "NODE_ENV", "production")
	e.put(t, "web", "", "CURTA", "true")
	e.put(t, "web", siteRepo, "REGIAO", "us-east-1")
	e.put(t, "web", siteRepo, "DEPLOY_TOKEN", "token-de-outro-repo")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo})
	got, err := e.Svc.KnownSecrets(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A REGIAO não chega a esta sandbox nem parece segredo; a CURTA apagaria o que não é ela.
	for value, want := range map[string]bool{"valor-geral": true, "valor-de-outro-repo": true, "production": true, "token-de-outro-repo": true, "true": false, "us-east-1": false} {
		if slices.Contains(got, value) != want {
			t.Errorf("%q entre os segredos: %v, esperado %v", value, !want, want)
		}
	}
	for _, method := range []string{"GetSandbox", "GetUser", "OwnVariables", "TeamVariables"} {
		e.db.Fail(method)
		if _, err := e.Svc.KnownSecrets(ctx, sb.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("sem %s: %v", method, err)
		}
	}
}

// As gravações sabem do valor antes de a sandbox o receber, por qualquer caminho.
func TestAvisaAsGravacoesAntesDeEntregar(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	e.put(t, "web", "", "TOKEN", "valor-do-time")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
	var learned []string
	sent := -1
	e.Svc.UseRecordings(func(sandboxID string, values []string) {
		if sandboxID != sb.ID {
			t.Errorf("sandbox %s", sandboxID)
		}
		learned = append(learned, values...)
		sent = len(e.relay.got)
	})
	if _, err := e.Svc.StartingVariables(ctx, sb.ID); err != nil || !slices.Contains(learned, "valor-do-time") {
		t.Errorf("ao ligar: %q %v", learned, err)
	}
	learned = nil
	if req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "TOKEN", "publicar"); err != nil || !req.Delivered {
		t.Fatalf("%+v %v", req, err)
	}
	i := slices.Index(e.relay.got, sb.ID+" set TOKEN=valor-do-time")
	if !slices.Contains(learned, "valor-do-time") || i < 0 || sent > i {
		t.Errorf("a entrega saiu antes do aviso: %q, %d de %q", learned, sent, e.relay.got)
	}
}

func TestSessaoGravadaApareceParaADona(t *testing.T) {
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	ctx := context.Background()
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 9, SandboxImage: "img:dev"}, db, e.Prov, live, nil)
	sb := cptest.RunningSandbox(t, e)
	if err := e.Store.CreateRecording(ctx, cp.Recording{ID: "r1", OwnerID: e.Ana.ID, SandboxID: sb.ID, Session: "s1", StartedAt: time.Now(), KeepUntil: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// O que a sandbox diz não vale: s2 se declara gravada.
	live.Connected = []cp.LiveSandbox{{ID: sb.ID, Reported: true, Sessions: []protocol.SessionInfo{{Name: "s1"}, {Name: "s2", Recording: true}}}}
	for _, broken := range []bool{false, true} {
		if broken {
			db.Fail("Recordings")
		}
		v, err := e.Svc.View(ctx, e.Ana, sb.ID)
		if err != nil || len(v.Sessions) != 2 || v.Sessions[0].Recording == broken || v.Sessions[1].Recording {
			t.Errorf("banco fora %v: %+v %v", broken, v.Sessions, err)
		}
	}
}
