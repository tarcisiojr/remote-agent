package pgstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

// databaseUntil cria um banco com as migrações até last, inclusive.
func databaseUntil(t *testing.T, last string) string {
	t.Helper()
	ctx, url := context.Background(), storetest.NewDatabase(t)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	names, _ := fs.Glob(migrations, "migrations/*.sql")
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
			return err
		}
		for _, name := range names { // fs.Glob já traz em ordem
			if name > last {
				break
			}
			if err := applyMigration(ctx, tx, name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return url
}

// Um banco em uso na versão 0031 chega à 0032 sem que ninguém alcance mais ou
// menos do que alcançava.
func TestMigracaoDosTimesComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0031_reservas.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana, ops = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES
			('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev'), ('`+ops+`', 'kc|ops', 'ops@example.com', 'Ops', 'admin');
		INSERT INTO sandboxes (id, owner_id, blueprint, repo_url, branch, save_wip, state) VALUES ('sbx-1', '`+ana+`', 'linux', '', '', false, 'running');
		INSERT INTO triggers (id, provider, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) VALUES ('trg-1', 'gitlab', '`+ana+`', '', 'agent', 'linux', 'autonomous', '');
		INSERT INTO memories (id, owner_id, repo, title, summary, content, by_agent, sandbox_id) VALUES ('mem-1', '`+ana+`', '', 't', 's', 'c', false, '');
		INSERT INTO blueprints (id, name, description, image, session_init, context, memory_mb, template_volume, source, created_by, private, repo) VALUES
			('snap-aberto', 'a', '', '', '', '', 0, '', 'snapshot', '`+ana+`', false, ''), ('snap-privado', 'p', '', '', '', '', 0, '', 'snapshot', '`+ana+`', true, 'g/p')`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	off := cp.LevelOff // quem já usava segue sem a proteção do branch padrão (0047)
	want := cp.DefaultOrganization
	want.Policy.Git.ProtectDefault = &off
	want.Policy.Blueprints.BlockFrom = new(cp.SeverityNever) // e só é avisado das falhas das imagens (0051)
	org, err := s.Organization(ctx)
	want.Revision = org.Revision
	if err != nil || !reflect.DeepEqual(org, want) {
		t.Errorf("organização: %+v %v", org, err)
	}
	owner, err1 := s.GetUser(ctx, ana)
	admin, err2 := s.GetUser(ctx, ops)
	other := cp.User{ID: "33333333-3333-3333-3333-333333333333", Role: cp.RoleDev}
	if err := errors.Join(err1, err2); err != nil || owner.Role != cp.RoleDev || admin.Role != cp.RoleAdmin || len(owner.Teams) != 0 {
		t.Fatalf("pessoas: %+v %+v %v", owner, admin, err)
	}
	for name, c := range map[string]struct {
		user                           cp.User
		sandboxes, triggers, notes, bp int
	}{"dona": {owner, 1, 1, 1, 2}, "admin": {admin, 1, 0, 0, 1}, "outra pessoa": {other, 0, 0, 0, 1}} {
		sandboxes, err1 := s.ListSandboxes(ctx, cp.ReachOf(c.user, cp.ViewSandbox))
		triggers, err2 := s.ListTriggers(ctx, cp.ReachOf(c.user, cp.ViewTrigger))
		notes, err3 := s.ListMemories(ctx, cp.ReachOf(c.user, cp.ViewMemory))
		all, err4 := s.ListBlueprints(ctx)
		seen := 0
		for _, b := range all {
			if cp.Can(c.user, cp.ViewBlueprint, b.Resource()) {
				seen++
			}
		}
		if err := errors.Join(err1, err2, err3, err4); err != nil || len(sandboxes) != c.sandboxes || len(triggers) != c.triggers || len(notes) != c.notes || seen != c.bp {
			t.Errorf("%s: %d sandboxes, %d gatilhos, %d notas, %d blueprints (%v)", name, len(sandboxes), len(triggers), len(notes), seen, err)
		}
	}
}

// Dois administradores que se rebaixam ao mesmo tempo não deixam a plataforma
// sem nenhum.
func TestAdministradoresSeRebaixamAoMesmoTempo(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	for range 10 {
		a, _ := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a@x.com", Name: "A", Role: cp.RoleAdmin})
		b, _ := s.UpsertUser(ctx, cp.User{Subject: "b", Email: "b@x.com", Name: "B", Role: cp.RoleAdmin})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, id := range []string{a.ID, b.ID} {
			wg.Go(func() { errs[i] = s.SetUserAccess(ctx, id, cp.RoleDev, false) })
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), cp.ErrLastAdmin) {
			t.Fatalf("só um dos dois podia passar: %v", errs)
		}
	}
}

// O provedor de login não rebaixa os dois últimos administradores de uma vez.
func TestProvedorRebaixaAdministradoresAoMesmoTempo(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	for range 10 {
		for _, sub := range []string{"a", "b"} {
			if _, err := s.UpsertUser(ctx, cp.User{Subject: sub, Email: sub, Name: sub, Role: cp.RoleAdmin}); err != nil {
				t.Fatal(err)
			}
		}
		roles, errs := make([]cp.Role, 2), make([]error, 2)
		var wg sync.WaitGroup
		for i, sub := range []string{"a", "b"} {
			wg.Go(func() {
				u, err := s.UpsertUser(ctx, cp.User{Subject: sub, Email: sub, Name: sub, Role: cp.RoleDev})
				roles[i], errs[i] = u.Role, err
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil || (roles[0] == cp.RoleAdmin) == (roles[1] == cp.RoleAdmin) {
			t.Fatalf("um dos dois tinha de continuar administrador: %v %v", roles, err)
		}
	}
}

// Quem sai do time enquanto cria um blueprint nele não o deixa para trás.
func TestSairDoTimeEnquantoCriaUmBlueprint(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a", Name: "a"})
	if err := s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if err := s.AddMember(ctx, "web", ana.ID, cp.TeamMember); err != nil {
			t.Fatal(err)
		}
		var created, removed error
		var wg sync.WaitGroup
		wg.Go(func() {
			created = s.CreateBlueprint(ctx, cp.Blueprint{ID: fmt.Sprint("bp-", i), CreatedBy: ana.ID, TeamID: "web", Private: true, Source: cp.BlueprintSnapshot})
		})
		wg.Go(func() { removed = s.RemoveMember(ctx, "web", ana.ID) })
		wg.Wait()
		if removed != nil || created != nil && !errors.Is(created, cp.ErrNotInTeam) {
			t.Fatalf("criar: %v; sair: %v", created, removed)
		}
	}
	list, err := s.ListBlueprints(ctx)
	for _, b := range list {
		if b.TeamID != "" {
			t.Errorf("%s ficou no time", b.ID)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// waiting espera n sessões do banco paradas numa trava.
func waiting(t *testing.T, s *Store, n int) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var got int
		err := s.pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		if got >= n {
			return
		}
	}
	t.Fatalf("esperava %d sessões paradas", n)
}

// Mudar o time de um agendamento e sair dele travam as mesmas linhas em ordens
// opostas. A trava de fora arma o impasse; os dois terminam mesmo assim.
func TestImpasseEntreAgendamentoESaidaDoTime(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a", Name: "a"})
	old := cp.Trigger{ID: "sch", Provider: "schedule", OwnerID: ana.ID, TeamID: "web", Blueprint: "linux", PermissionMode: "default", Cron: "0 9 * * *", TimeZone: "UTC"}
	err := errors.Join(
		s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}),
		s.AddMember(ctx, "web", ana.ID, cp.TeamMember),
		s.CreateTrigger(ctx, old),
		s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx", OwnerID: ana.ID, TeamID: "web", Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}),
		s.CreateTask(ctx, cp.Task{ID: "tsk", TriggerID: "sch", OwnerID: ana.ID, SandboxID: "sbx", Branch: "b", State: cp.TaskRunning}),
		s.UpdateTask(ctx, "tsk", "sbx", "", cp.TaskRunning, ""),
	)
	if err != nil {
		t.Fatal(err)
	}
	hold, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, "SELECT 1 FROM sandboxes WHERE id = 'sbx' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	var updated, removed error
	var wg sync.WaitGroup
	wg.Go(func() { removed = s.RemoveMember(ctx, "web", ana.ID) })
	waiting(t, s, 1)
	next := old
	next.TeamID = ""
	wg.Go(func() { updated = s.UpdateSchedule(ctx, old, next) })
	waiting(t, s, 2)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	// Se a saída foi primeiro, o agendamento já não é o que se editava.
	if removed != nil || updated != nil && !errors.Is(updated, cp.ErrConflict) {
		t.Fatalf("sair: %v; mudar: %v", removed, updated)
	}
	tr, err1 := s.GetTrigger(ctx, "sch")
	sb, err2 := s.GetSandbox(ctx, "sbx")
	if err := errors.Join(err1, err2); err != nil || tr.TeamID != "" || sb.TeamID != "" {
		t.Errorf("ficou no time: %q %q %v", tr.TeamID, sb.TeamID, err)
	}
}

// O mesmo entre criar um blueprint no time e apagar o time.
func TestImpasseEntreBlueprintEFimDoTime(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a", Name: "a"})
	if err := errors.Join(s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}), s.AddMember(ctx, "web", ana.ID, cp.TeamMember)); err != nil {
		t.Fatal(err)
	}
	hold, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	// Um blueprint com o mesmo id, ainda sem commit, para a criação entre as travas.
	if _, err := hold.Exec(ctx, "INSERT INTO blueprints (id, name, description, image, session_init, context, memory_mb, template_volume, source, created_by) VALUES ('bp', '', '', '', '', '', 0, '', 'snapshot', '')"); err != nil {
		t.Fatal(err)
	}
	var created, deleted error
	var wg sync.WaitGroup
	wg.Go(func() {
		created = s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp", CreatedBy: ana.ID, TeamID: "web", OriginTeam: "web", Private: true, Source: cp.BlueprintSnapshot})
	})
	waiting(t, s, 1)
	wg.Go(func() { deleted = s.DeleteTeam(ctx, "web") })
	waiting(t, s, 2)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if deleted != nil || created != nil && !errors.Is(created, cp.ErrNotInTeam) {
		t.Fatalf("apagar: %v; criar: %v", deleted, created)
	}
	list, err := s.ListBlueprints(ctx)
	if err != nil || (created == nil) != (len(list) == 1) || len(list) == 1 && list[0].TeamID != "" {
		t.Errorf("%+v %v", list, err)
	}
}

// Aplicar regras só grava a parte que muda: a que ninguém escolheu continua sem escolha.
// Se a auditoria não grava, a mudança também não.
func TestRegrasDeSegurancaSoGravamOQueMuda(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	unchosen := func() (out bool) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, "SELECT profile_policy IS NULL AND NOT EXISTS (SELECT 1 FROM api_token_policy) FROM organization").Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first, err := s.SecurityRules(ctx)
	if err != nil || !unchosen() {
		t.Fatalf("instalação nova: %v", err)
	}
	next := first
	next.NoWebhooks = true
	if err := s.SetSecurityRules(ctx, next, first.Revision(), cp.AuditEntry{Action: "x", Detail: "inválido no Postgres: \x00"}); err == nil {
		t.Fatal("a auditoria deveria falhar")
	}
	if got, _ := s.SecurityRules(ctx); got.Revision() != first.Revision() {
		t.Errorf("sem auditoria, mudou para %+v", got)
	}
	if err := s.SetSecurityRules(ctx, next, first.Revision(), cp.AuditEntry{Action: "x"}); err != nil {
		t.Fatal(err)
	}
	if !unchosen() {
		t.Error("gravou como escolha o que ninguém mudou")
	}
}
