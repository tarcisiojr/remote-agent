package storetest

import (
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

func testCodeApps(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	const lab, hub = "https://gitlab.com", "https://github.com"
	if list, err := s.CodeApps(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("sem aplicações: %+v %v", list, err)
	}
	for _, a := range []cp.CodeApp{
		{ID: "app-lab", Provider: cp.ProviderGitLab, BaseURL: lab, ClientID: "id-lab"},
		{ID: "app-hub", Provider: cp.ProviderGitHub, BaseURL: hub, ClientID: "id-hub", Slug: "acme"},
	} {
		if err := s.CreateCodeApp(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateCodeApp(ctx, cp.CodeApp{ID: "outra", Provider: cp.ProviderGitLab, BaseURL: lab, ClientID: "x"}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("segunda no mesmo servidor: %v", err)
	}
	if err := s.SetCodeAppSlug(ctx, "app-hub", "acme-robo"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCodeAppSlug(ctx, "nada", "x"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("nome da que não existe: %v", err)
	}
	list, err := s.CodeApps(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "app-hub" || list[0].Slug != "acme-robo" || list[0].ClientID != "id-hub" || list[1].Provider != cp.ProviderGitLab || list[1].CreatedAt.IsZero() || list[1].UpdatedAt.IsZero() {
		t.Fatalf("aplicações: %+v %v", list, err)
	}

	// A conta vai do token pessoal para a aplicação sem deixar de ser a mesma.
	if err := s.CreateConnection(ctx, account("a", ana.ID, lab), 0); err != nil {
		t.Fatal(err)
	}
	get := func(id string) cp.Connection {
		t.Helper()
		c, err := s.GetConnection(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	old := get("a")
	if old.Auth != cp.AuthToken || old.AppID != "" || old.Reconnect != "" {
		t.Fatalf("sem dizer, é por token: %+v", old)
	}
	next := old
	next.Auth, next.AppID = cp.AuthOAuth, "app-lab"
	if err := s.UpdateConnection(ctx, old, next); err != nil {
		t.Fatal(err)
	}
	other := account("b", ana.ID, hub)
	other.Auth, other.AppID = cp.AuthOAuth, "app-hub"
	if err := s.CreateConnection(ctx, other, 0); err != nil {
		t.Fatal(err)
	}
	if got := get("b"); got.Auth != cp.AuthOAuth || got.AppID != "app-hub" {
		t.Fatalf("conta criada pela aplicação: %+v", got)
	}
	if uses, err := s.CodeAppUses(ctx); err != nil || len(uses) != 2 || uses["app-lab"] != 1 {
		t.Errorf("usos: %v %v", uses, err)
	}

	for _, c := range []struct {
		app, username string
		used          bool
	}{{"app-lab", "ANA", true}, {"app-lab", "bia", false}, {"nada", "ana", false}} {
		if used, err := s.GrantInUse(ctx, c.app, c.username); err != nil || used != c.used {
			t.Errorf("autorização de %s em %s: %v %v", c.username, c.app, used, err)
		}
	}

	// Só a primeira marca conta, e só na aplicação que a conta ainda usa.
	for _, step := range []struct {
		app     string
		changed bool
	}{{"app-hub", false}, {"app-lab", true}, {"app-lab", false}} {
		if changed, err := s.SetReconnect(ctx, "a", step.app, cp.ReconnectRefused); err != nil || changed != step.changed {
			t.Errorf("marcar por %s: %v %v", step.app, changed, err)
		}
	}
	marked := get("a")
	if marked.Reconnect != cp.ReconnectRefused || marked.UpdatedAt.Equal(next.UpdatedAt) {
		t.Fatalf("marcada: %+v", marked)
	}
	again := marked
	again.Reconnect = ""
	if err := s.UpdateConnection(ctx, marked, again); err != nil || get("a").Reconnect != "" {
		t.Errorf("conectar de novo tira a marca: %v", err)
	}

	// A chave marca a aplicação, que passa a ter o nome que o servidor disse.
	if err := s.SetCodeAppKey(ctx, "app-hub", "acme-agentes"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCodeAppKey(ctx, "nada", "x"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("chave da que não existe: %v", err)
	}
	if list, err := s.CodeApps(ctx); err != nil || !list[0].HasKey || list[0].Slug != "acme-agentes" || list[1].HasKey {
		t.Errorf("com a chave: %+v %v", list, err)
	}
	// A conta de um App instalado é de um time, e o robô dela é conhecido em todo lugar.
	if err := s.CreateTeam(ctx, cp.Team{ID: "robos", Name: "Robôs"}); err != nil {
		t.Fatal(err)
	}
	bot := account("bot", "", hub)
	bot.TeamID, bot.Username, bot.Repositories = "robos", "acme-agentes[bot]", cp.RepoRule{Only: []string{scm.Host(hub) + "/acme/api"}}
	bot.Auth, bot.AppID, bot.InstallationID = cp.AuthInstallation, "app-hub", 77
	bot.RepoIDs = map[string]int64{"acme/api": 9_000_000_001}
	if err := s.CreateConnection(ctx, bot, 0); err != nil {
		t.Fatal(err)
	}
	if got := get("bot"); got.InstallationID != 77 || got.RepoIDs["acme/api"] != 9_000_000_001 || got.Auth != cp.AuthInstallation {
		t.Errorf("conta por instalação: %+v", got)
	}
	if robots, err := s.AppRobots(ctx); err != nil || len(robots) != 1 || robots[0].ID != "bot" || robots[0].BaseURL != hub {
		t.Errorf("robôs: %+v %v", robots, err)
	}
	moved := get("bot")
	moved.InstallationID, moved.RepoIDs = 78, nil
	if err := s.UpdateConnection(ctx, get("bot"), moved); err != nil || get("bot").InstallationID != 78 || len(get("bot").RepoIDs) != 0 {
		t.Errorf("trocar a instalação: %v", err)
	}

	// Apagada a aplicação, a conta fica e pede outra autorização.
	if conns, err := s.DeleteCodeApp(ctx, "app-lab"); err != nil || len(conns) != 1 || conns[0].OwnerID != ana.ID || conns[0].Reconnect != cp.ReconnectAppGone {
		t.Errorf("apagar: %v %v", conns, err)
	}
	if got := get("a"); got.Reconnect != cp.ReconnectAppGone || get("b").Reconnect != "" {
		t.Errorf("contas da aplicação apagada: %+v", got)
	}
	if _, err := s.DeleteCodeApp(ctx, "app-lab"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar de novo: %v", err)
	}
}
