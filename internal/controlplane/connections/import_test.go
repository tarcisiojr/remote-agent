package connections_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
		db.CreateSandbox(ctx, cp.Sandbox{ID: "lab", OwnerID: ana.ID, Blueprint: "linux", RepoURL: "https://gitlab.com/a/b", State: cp.StateRunning}, cp.Quota{}),
		db.CreateSandbox(ctx, cp.Sandbox{ID: "publica", OwnerID: ana.ID, Blueprint: "linux", RepoURL: "https://codeberg.org/a/b", State: cp.StateRunning}, cp.Quota{}),
		db.CreateSandbox(ctx, cp.Sandbox{ID: "vazia", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}),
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
	if _, err := o.conns.Delete(ctx, user, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := o.conns.Import(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetConnection(ctx, c.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a conta apagada voltou: %v", err)
	}
}

// Com a importação pendente, a pessoa conecta outra conta no mesmo servidor: o
// que é antigo espera, em vez de passar a agir com ela, e volta à conta de antes.
func TestImportacaoPendenteNaoTrocaAIdentidade(t *testing.T) {
	eachStore(t, func(t *testing.T, setup func() old) {
		o, ctx := setup(), context.Background()
		db := o.db.Store
		user, _ := db.GetUser(ctx, o.ana)
		accounts := cp.NewAccounts(db, o.sec, cptest.SCM(&server{}))
		o.vault.fail = "read"
		if err := o.conns.Import(ctx); err == nil {
			t.Fatal("a importação deveria falhar")
		}
		o.vault.recover()
		other, err := o.conns.Create(ctx, user, connections.Request{Provider: "gitlab", Token: "tok-outra", Repositories: &cp.AllRepos})
		if err != nil {
			t.Fatal(err)
		}
		lab, _ := db.GetSandbox(ctx, "lab")
		agenda, _ := db.GetTrigger(ctx, "agenda")
		_, err1 := accounts.SandboxAccount(ctx, lab)
		_, err2 := accounts.TriggerAccount(ctx, agenda)
		_, err3 := cp.BindConnection(ctx, accounts, cp.RepoUse{OwnerID: o.ana, RepoURL: lab.RepoURL})
		for name, err := range map[string]error{"sandbox antiga": err1, "agendamento antigo": err2, "recurso novo": err3} {
			if !errors.Is(err, cp.ErrSecretsUnavailable) || !strings.Contains(err.Error(), "importadas") {
				t.Errorf("%s antes de importar: %v", name, err)
			}
		}
		if got, err := cp.BindConnection(ctx, accounts, cp.RepoUse{OwnerID: o.ana, ConnectionID: other.ID, RepoURL: lab.RepoURL}); err != nil || got.ID != other.ID {
			t.Errorf("quem diz a conta não precisa esperar: %+v %v", got, err)
		}
		if err := o.conns.Import(ctx); err != nil {
			t.Fatal(err)
		}
		lab, _ = db.GetSandbox(ctx, "lab")
		agenda, _ = db.GetTrigger(ctx, "agenda")
		a, err1 := accounts.SandboxAccount(ctx, lab)
		b, err2 := accounts.TriggerAccount(ctx, agenda)
		if err := errors.Join(err1, err2); err != nil || a.Username != "u-gitlab" || a.Token != "tok-gitlab" || b.ID != a.ID {
			t.Errorf("depois de importar: %+v %+v %v", a.Connection, b.Connection, err)
		}
	})
}

// A troca da conta importada para outro servidor parou no meio: o token antigo
// não vai para lá, e a importação termina.
func TestTokenAntigoNaoVaiAOutroServidor(t *testing.T) {
	eachStore(t, func(t *testing.T, setup func() old) {
		o, ctx := setup(), context.Background()
		db := o.db.Store
		o.vault.fail = "write"
		if err := o.conns.Import(ctx); err == nil {
			t.Fatal("a importação deveria falhar")
		}
		o.vault.recover()
		list, _ := db.ListConnections(ctx, o.ana)
		c := list[0]
		moved := c
		moved.BaseURL, moved.Username = "https://outro.example.com", "nova"
		if err := db.UpdateConnection(ctx, c, moved); err != nil {
			t.Fatal(err)
		}
		if err := o.conns.Import(ctx); err != nil {
			t.Fatal(err)
		}
		now, _ := db.GetConnection(ctx, c.ID)
		token, err1 := o.sec.ConnectionToken(ctx, now)
		stored, err2 := o.vault.KV.Read(ctx, "connections/"+c.ID)
		pending, err3 := db.PendingImports(ctx)
		if err := errors.Join(err1, err2, err3); err != nil || token != "" || len(stored) != 0 || len(pending) != 0 {
			t.Errorf("token %q, cofre %v, pendentes %v (%v)", token, stored, pending, err)
		}
		// Quem a usava não passa a outra conta: pede uma escolha.
		lab, _ := db.GetSandbox(ctx, "lab")
		if _, err := cp.NewAccounts(db, o.sec, cptest.SCM(&server{})).SandboxConnection(ctx, lab); lab.ConnectionID != c.ID || reason(err) != cp.AccountGone {
			t.Errorf("sandbox com %q: %v", lab.ConnectionID, err)
		}
		audit, _ := db.PageAudit(ctx, cp.PageQuery{Limit: 50})
		seen := fmt.Sprintf("%+v", audit)
		if !strings.Contains(seen, "descartado") || !strings.Contains(o.logs.String(), "descartado") || strings.Contains(seen+o.logs.String(), "tok-") {
			t.Errorf("o descarte deveria aparecer, sem o token: %s\n%s", seen, o.logs)
		}
	})
}

// Apagar a conta importada com a importação pendente não entrega o que a usava
// a outra conta do servidor.
func TestApagarContaDuranteAImportacao(t *testing.T) {
	ctx := context.Background()
	for _, fault := range []string{"", "ListSandboxes", "read", "delete"} {
		db := memstore.New()
		o := installed(t, db, func(id string) error { db.NeedImport(id); return nil })
		user, _ := db.GetUser(ctx, o.ana)
		o.vault.fail = "write"
		_ = o.conns.Import(ctx)
		o.vault.recover()
		list, _ := db.ListConnections(ctx, o.ana)
		if fault != "" {
			o.db.Fail(fault)
			o.vault.fail, o.vault.at = fault, 0
			if _, err := o.conns.Delete(ctx, user, list[0].ID); err == nil {
				t.Errorf("%s: apagou com falha", fault)
			}
			if _, err := db.GetConnection(ctx, list[0].ID); err != nil {
				t.Errorf("%s: a conta deveria continuar à vista: %v", fault, err)
			}
			o.db.Fail()
			o.vault.recover()
		}
		if _, err := o.conns.Delete(ctx, user, list[0].ID); err != nil {
			t.Fatal(err)
		}
		if err := o.conns.Import(ctx); err != nil {
			t.Fatal(err)
		}
		if lab, _ := db.GetSandbox(ctx, "lab"); lab.ConnectionID != list[0].ID {
			t.Errorf("%s: a sandbox ficou com %q", fault, lab.ConnectionID)
		}
	}
}

// O motor KV fora do lugar também responde 404: não é o mesmo que não haver
// contas antigas.
func TestImportacaoComCofreSemMotor(t *testing.T) {
	ctx := context.Background()
	db := memstore.New()
	installed(t, db, func(id string) error { db.NeedImport(id); return nil })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":["no handler for route"]}`))
	}))
	defer srv.Close()
	conns := connections.New(db, secrets.NewStore(secrets.NewVault(srv.URL, "t")), cptest.SCM(&server{}), auditor{db}, cptest.QuietLog())
	err := conns.Import(ctx)
	if pending, _ := db.PendingImports(ctx); !errors.Is(err, cp.ErrSecretsUnavailable) || len(pending) != 2 {
		t.Errorf("deu-se por feita: %v, pendentes %v", err, pending)
	}
}

func reason(err error) string {
	var m *cp.AccountMissingError
	if errors.As(err, &m) {
		return m.Reason
	}
	return ""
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

// broken é um cofre em que parte dos caminhos não abre, e conta as leituras.
type broken struct {
	secrets.KV
	bad   string
	reads int
}

func (b *broken) Read(ctx context.Context, path string) (map[string]string, error) {
	b.reads++
	if strings.HasPrefix(path, b.bad) {
		return nil, errors.New("não abriu")
	}
	return b.KV.Read(ctx, path)
}

// O segredo ilegível de uma pessoa não segura as contas das outras; com o cofre
// todo fora, a importação para na primeira.
func TestSegredoDeUmaPessoaNaoSeguraAsOutras(t *testing.T) {
	ctx := context.Background()
	for _, everything := range []bool{false, true} {
		db := memstore.New()
		o := installed(t, db, func(id string) error { db.NeedImport(id); return nil })
		people, _ := db.PendingImports(ctx)
		kv := &broken{KV: o.vault.KV, bad: "users/" + people[0] + "/"}
		if everything {
			kv.bad = ""
		}
		o.vault.KV = kv
		err := o.conns.Import(ctx)
		if !errors.Is(err, cp.ErrSecretsUnavailable) || !strings.Contains(err.Error(), people[0]) {
			t.Errorf("tudo fora=%v: %v", everything, err)
		}
		pending, _ := db.PendingImports(ctx)
		if everything {
			if len(pending) != 2 || kv.reads != 2 { // a da primeira pessoa e a que confere o cofre
				t.Errorf("com o cofre fora: pendentes %v, %d leituras", pending, kv.reads)
			}
			continue
		}
		if strings.Join(pending, "") != people[0] {
			t.Errorf("pendentes: %v, esperado só %s", pending, people[0])
		}
		o.vault.KV = kv.KV
		if err := o.conns.Import(ctx); err != nil {
			t.Fatal(err)
		}
		o.check(t)
	}
}
