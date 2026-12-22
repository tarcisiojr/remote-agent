package connections_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

// old é uma instalação de antes das várias contas: a Ana com uma conta em cada
// servidor, a Bia com uma, e recursos sem conta escolhida.
type old struct {
	db       *storetest.Faulty
	vault    *vault
	sec      *secrets.Store
	conns    *connections.Service
	logs     *bytes.Buffer
	ana, bia string
}

type auditor struct{ cp.Store }

func (a auditor) Audit(ctx context.Context, user cp.User, action, target, detail string) {
	_ = a.AppendAudit(ctx, cp.AuditEntry{ActorID: user.ID, Actor: user.Name, Action: action, Target: target, Detail: detail})
}

// eachStore roda o teste na memória e, se houver um, num Postgres de verdade.
func eachStore(t *testing.T, test func(t *testing.T, setup func() old)) {
	t.Run("memória", func(t *testing.T) {
		test(t, func() old {
			db := memstore.New()
			return installed(t, db, func(id string) error { db.NeedImport(id); return nil })
		})
	})
	t.Run("Postgres", func(t *testing.T) {
		if os.Getenv("RA_TEST_DATABASE_URL") == "" {
			t.Skip("RA_TEST_DATABASE_URL não definida")
		}
		test(t, func() old {
			ctx, url := context.Background(), storetest.NewDatabase(t)
			db, err := pgstore.Open(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			return installed(t, db, func(id string) error {
				conn, err := pgx.Connect(ctx, url)
				if err != nil {
					return err
				}
				defer conn.Close(ctx)
				_, err = conn.Exec(ctx, "UPDATE users SET git_import_pending = true WHERE id::text = $1", id)
				return err
			})
		})
	})
}

func installed(t *testing.T, db cp.Store, pending func(id string) error) old {
	t.Helper()
	ctx := context.Background()
	ana, err1 := db.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@example.com", Name: "Ana"})
	bia, err2 := db.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@example.com", Name: "Bia"})
	o := old{db: storetest.NewFaulty(db), vault: &vault{KV: secrets.NewMemory()}, logs: &bytes.Buffer{}, ana: ana.ID, bia: bia.ID}
	o.sec = secrets.NewStore(o.vault)
	o.conns = connections.New(o.db, o.sec, cptest.SCM(&server{}), auditor{db}, slog.New(slog.NewTextHandler(o.logs, nil)))
	legacy := func(id, provider, base string) error {
		return o.vault.KV.Write(ctx, "users/"+id+"/"+provider, map[string]string{"token": "tok-" + provider, "baseUrl": base, "username": "u-" + provider})
	}
	err := errors.Join(err1, err2, pending(ana.ID), pending(bia.ID),
		legacy(ana.ID, "gitlab", "https://GitLab.com/"), legacy(ana.ID, "github", "https://github.com"), legacy(bia.ID, "gitlab", "https://git.example.com"),
		db.CreateSandbox(ctx, cp.Sandbox{ID: "lab", OwnerID: ana.ID, Blueprint: "linux", RepoURL: "https://gitlab.com/a/b", State: cp.StateRunning}, 0),
		db.CreateSandbox(ctx, cp.Sandbox{ID: "publica", OwnerID: ana.ID, Blueprint: "linux", RepoURL: "https://codeberg.org/a/b", State: cp.StateRunning}, 0),
		db.CreateSandbox(ctx, cp.Sandbox{ID: "vazia", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning}, 0),
		db.CreateTrigger(ctx, cp.Trigger{ID: "hub", Provider: "github", OwnerID: ana.ID, RepoURL: "https://github.com/a/b"}),
		db.CreateTrigger(ctx, cp.Trigger{ID: "agenda", Provider: cp.ProviderSchedule, OwnerID: ana.ID, RepoURL: "https://gitlab.com/a/b"}),
		db.CreateTrigger(ctx, cp.Trigger{ID: "trocado", Provider: "gitlab", OwnerID: ana.ID, RepoURL: "https://github.com/a/b"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// check confere que a importação terminou, sem sobra nem repetição.
func (o old) check(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if pending, err := o.db.Store.PendingImports(ctx); err != nil || len(pending) != 0 {
		t.Errorf("ainda pendentes: %v %v", pending, err)
	}
	ids := map[string]string{}
	for owner, want := range map[string]string{o.ana: "u-github em github.com, u-gitlab em gitlab.com", o.bia: "u-gitlab em git.example.com"} {
		list, err := o.db.Store.ListConnections(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, c := range list {
			names = append(names, c.Name)
			ids[owner+c.Provider] = c.ID
			token, err := o.sec.ConnectionToken(ctx, c)
			before, err2 := o.sec.LegacyAccount(ctx, owner, c.Provider)
			if err := errors.Join(err, err2); err != nil || token != "tok-"+c.Provider || before.Token != "" || !c.Default {
				t.Errorf("%+v: token %q, antigo %q (%v)", c, token, before.Token, err)
			}
		}
		if strings.Join(names, ", ") != want {
			t.Errorf("contas %v, esperado %s", names, want)
		}
	}
	for id, want := range map[string]string{"lab": ids[o.ana+"gitlab"], "publica": "", "vazia": ""} {
		if sb, err := o.db.Store.GetSandbox(ctx, id); err != nil || sb.ConnectionID != want {
			t.Errorf("sandbox %s com %q, esperado %q (%v)", id, sb.ConnectionID, want, err)
		}
	}
	for id, want := range map[string]string{"hub": ids[o.ana+"github"], "agenda": ids[o.ana+"gitlab"], "trocado": ""} {
		if tr, err := o.db.Store.GetTrigger(ctx, id); err != nil || tr.ConnectionID != want {
			t.Errorf("gatilho %s com %q, esperado %q (%v)", id, tr.ConnectionID, want, err)
		}
	}
	audit, _ := o.db.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	if n := strings.Count(fmt.Sprintf("%+v", audit), "connection.import"); n != 3 || strings.Contains(fmt.Sprintf("%+v", audit)+o.logs.String(), "tok-") {
		t.Errorf("auditoria (%d importações): %+v", n, audit)
	}
}

func TestImportarContasAntigas(t *testing.T) {
	eachStore(t, func(t *testing.T, setup func() old) {
		o := setup()
		for range 2 { // repetir não muda nada
			if err := o.conns.Import(context.Background()); err != nil {
				t.Fatal(err)
			}
			o.check(t)
		}
	})
}

// Interrompida em qualquer passo, a importação recomeça de onde parou.
func TestImportacaoInterrompida(t *testing.T) {
	eachStore(t, func(t *testing.T, setup func() old) {
		ctx := context.Background()
		steps := map[string]func(old){}
		for _, method := range []string{"PendingImports", "GetConnection", "ListConnections", "CreateConnection", "ListSandboxes", "ListTriggers", "SetTriggerConnection", "SetSandboxConnection", "FinishImport"} {
			steps[method] = func(o old) { o.db.Fail(method) }
		}
		for _, op := range []string{"read", "write", "delete"} {
			for at := range 6 {
				steps[fmt.Sprintf("cofre, %s %d", op, at+1)] = func(o old) { o.vault.fail, o.vault.at = op, at }
			}
		}
		stopped := 0
		for name, stop := range steps {
			o := setup()
			stop(o)
			if err := o.conns.Import(ctx); err != nil {
				stopped++
				if pending, _ := o.db.Store.PendingImports(ctx); len(pending) == 0 {
					t.Errorf("%s: parou e se deu por feita", name)
				}
			}
			// Nunca há um momento em que nenhum dos dois lugares tem o token.
			list, _ := o.db.Store.ListConnections(ctx, o.ana)
			before, _ := o.vault.KV.Read(ctx, "users/"+o.ana+"/gitlab")
			found := before["token"] != ""
			for _, c := range list {
				now, _ := o.vault.KV.Read(ctx, "connections/"+c.ID)
				found = found || c.Provider == "gitlab" && now["token"] != ""
			}
			if !found {
				t.Errorf("%s: o token se perdeu", name)
			}
			o.db.Fail()
			o.vault.fail = ""
			if err := o.conns.Import(ctx); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			o.check(t)
		}
		if stopped < 9+3 {
			t.Errorf("só %d passos pararam a importação", stopped)
		}
	})
}

// O que a pessoa fez entre as duas tentativas vale mais que o formato antigo.
func TestImportacaoRespeitaOQueAPessoaMudou(t *testing.T) {
	ctx := context.Background()
	db := memstore.New()
	o := installed(t, db, func(id string) error { db.NeedImport(id); return nil })
	o.vault.fail = "delete" // tudo copiado, mas o antigo ficou
	if err := o.conns.Import(ctx); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("cofre fora do ar: %v", err)
	}
	o.vault.fail = ""
	user, _ := db.GetUser(ctx, o.ana)
	list, _ := db.ListConnections(ctx, o.ana)
	c := list[0]
	if _, err := o.conns.Update(ctx, user, c.ID, connections.Patch{Token: new("tok-novo"), Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if err := o.conns.Import(ctx); err != nil {
		t.Fatal(err)
	}
	now, _ := db.GetConnection(ctx, c.ID)
	if token, _ := o.sec.ConnectionToken(ctx, now); token != "tok-novo" {
		t.Errorf("a importação desfez a troca: %q", token)
	}
	// Apagada antes de a importação terminar, a conta não volta.
	db.NeedImport(o.ana)
	if err := o.vault.KV.Write(ctx, "users/"+o.ana+"/"+c.Provider, map[string]string{"token": "tok-x", "baseUrl": c.BaseURL, "username": "x"}); err != nil {
		t.Fatal(err)
	}
	if err := o.conns.Delete(ctx, user, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := o.conns.Import(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetConnection(ctx, c.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a conta apagada voltou: %v", err)
	}
}

func TestImportacaoInsisteEmSegundoPlano(t *testing.T) {
	db := memstore.New()
	o := installed(t, db, func(id string) error { db.NeedImport(id); return nil })
	o.vault.fail, o.vault.at = "read", 3
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	o.conns.KeepImporting(stopped, time.Hour) // o processo está encerrando
	done := make(chan struct{})
	go func() { o.conns.KeepImporting(context.Background(), time.Millisecond); close(done) }()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("terminou com o cofre fora do ar")
	default:
	}
	o.vault.recover()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("não terminou depois que o cofre voltou")
	}
	o.check(t)
}
