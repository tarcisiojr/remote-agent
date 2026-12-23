package tokens

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/storetest"
)

type fakeAudit struct{ entries []string }

func (f *fakeAudit) Audit(_ context.Context, actor cp.User, action, target, detail string) {
	f.entries = append(f.entries, strings.Join([]string{actor.Name, action, target, detail}, "|"))
}

type env struct {
	*Service
	db       *storetest.Faulty
	audit    *fakeAudit
	logs     *bytes.Buffer
	clock    *time.Time
	ana, ops cp.User
}

var ctx = context.Background()

// setup liga os tokens, com a validade máxima de 90 dias.
func setup(t *testing.T) env {
	t.Helper()
	db := storetest.NewFaulty(memstore.New())
	ana, _ := db.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	ops, _ := db.UpsertUser(ctx, cp.User{Subject: "kc|ops", Email: "ops@x.com", Name: "Ops", Role: cp.RoleAdmin})
	audit, logs := &fakeAudit{}, &bytes.Buffer{}
	s := New(db, audit, slog.New(slog.NewTextHandler(logs, nil)))
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	if err := s.SetPolicy(ctx, ops, cp.APITokenPolicy{Enabled: true, MaxDays: 90}); err != nil {
		t.Fatal(err)
	}
	return env{Service: s, db: db, audit: audit, logs: logs, clock: &clock, ana: ana, ops: ops}
}

func (e env) create(t *testing.T, req CreateRequest) (Token, string) {
	t.Helper()
	if req.Scopes == nil {
		req.Scopes = []cp.Scope{cp.SandboxesRead}
	}
	token, secret, err := e.Create(ctx, e.ana, req)
	if err != nil {
		t.Fatal(err)
	}
	return token, secret
}

func TestCriarToken(t *testing.T) {
	e := setup(t)
	token, secret := e.create(t, CreateRequest{Name: "  CI   do  site ", Scopes: []cp.Scope{cp.TasksRead, cp.SandboxesWrite, cp.TasksRead}})
	if !regexp.MustCompile(`^rat_[0-9a-f]{64}$`).MatchString(secret) || token.Hint != secret[len(secret)-4:] {
		t.Errorf("valor %q, fim %q", secret, token.Hint)
	}
	if token.Name != "CI do site" || !slices.Equal(token.Scopes, []cp.Scope{cp.SandboxesWrite, cp.TasksRead}) || token.Expired {
		t.Errorf("token: %+v", token)
	}
	if days := token.ExpiresAt.Sub(token.CreatedAt); days != 30*24*time.Hour {
		t.Errorf("validade padrão: %v", days)
	}
	user, err := e.User(ctx, secret)
	if err != nil || user.ID != e.ana.ID || user.Token == nil || user.Token.ID != token.ID || user.Token.Name != "CI do site" || !user.Token.Has(cp.SandboxesRead) {
		t.Fatalf("quem chega com o token: %+v %v", user, err)
	}
	trail := fmt.Sprint(e.audit.entries) + e.logs.String()
	if !strings.Contains(trail, "Ana|token.create|"+token.ID+"|CI do site: sandboxes:write tasks:read, por 30 dias") || strings.Contains(trail, secret) {
		t.Errorf("rastro: %s", trail)
	}
	list, err := e.List(ctx, e.ana)
	if err != nil || len(list) != 1 || strings.Contains(fmt.Sprintf("%+v", list), secret) {
		t.Errorf("lista: %+v %v", list, err)
	}
}

func TestPedidoDeTokenInvalido(t *testing.T) {
	e := setup(t)
	e.create(t, CreateRequest{Name: "CI"})
	read := []cp.Scope{cp.SandboxesRead}
	for name, c := range map[string]struct {
		req  CreateRequest
		want error
	}{
		"sem nome":          {CreateRequest{Name: "  ", Scopes: read}, cp.ErrInvalidInput},
		"nome longo":        {CreateRequest{Name: strings.Repeat("a", 61), Scopes: read}, cp.ErrInvalidInput},
		"nome invisível":    {CreateRequest{Name: "a\u202eb", Scopes: read}, cp.ErrInvalidInput},
		"nome repetido":     {CreateRequest{Name: "ci", Scopes: read}, cp.ErrConflict},
		"sem escopo":        {CreateRequest{Name: "x"}, cp.ErrInvalidInput},
		"escopo inventado":  {CreateRequest{Name: "x", Scopes: []cp.Scope{"*"}}, cp.ErrInvalidInput},
		"validade negativa": {CreateRequest{Name: "x", Scopes: read, ExpiresInDays: -1}, cp.ErrInvalidInput},
		"acima do máximo":   {CreateRequest{Name: "x", Scopes: read, ExpiresInDays: 91}, cp.ErrInvalidInput},
	} {
		if _, secret, err := e.Create(ctx, e.ana, c.req); !errors.Is(err, c.want) || secret != "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i := 1; i < maxPerUser; i++ {
		e.create(t, CreateRequest{Name: fmt.Sprint("n", i)})
	}
	if _, _, err := e.Create(ctx, e.ana, CreateRequest{Name: "mais um", Scopes: read}); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "20 tokens") {
		t.Errorf("limite: %v", err)
	}
	if _, _, err := e.Create(ctx, e.ops, CreateRequest{Name: "CI", Scopes: read}); err != nil {
		t.Errorf("o nome e o limite são por pessoa: %v", err)
	}
}

// A validade padrão não passa da máxima da organização.
func TestValidadePadraoCurta(t *testing.T) {
	e := setup(t)
	if err := e.SetPolicy(ctx, e.ops, cp.APITokenPolicy{Enabled: true, MaxDays: 7}); err != nil {
		t.Fatal(err)
	}
	if token, _ := e.create(t, CreateRequest{Name: "CI"}); token.ExpiresAt.Sub(token.CreatedAt) != 7*24*time.Hour {
		t.Errorf("validade: %+v", token)
	}
}

func refused(t *testing.T, e env, secret, reason string) {
	t.Helper()
	user, err := e.User(ctx, secret)
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), reason) || user.ID != "" {
		t.Errorf("esperava a recusa %q: %+v %v", reason, user, err)
	}
	if err != nil && strings.Contains(err.Error(), "rat_") {
		t.Errorf("a recusa mostra o token: %v", err)
	}
}

// Cada mudança vale no pedido seguinte, sem esperar nada vencer.
func TestTokenRecusadoNaHora(t *testing.T) {
	e := setup(t)
	token, secret := e.create(t, CreateRequest{Name: "CI", ExpiresInDays: 60})
	works := func(what string) {
		t.Helper()
		if _, err := e.User(ctx, secret); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	policy := func(p cp.APITokenPolicy) {
		t.Helper()
		if err := e.SetPolicy(ctx, e.ops, p); err != nil {
			t.Fatal(err)
		}
	}
	access := func(role cp.Role, disabled bool) {
		t.Helper()
		if err := e.db.SetUserAccess(ctx, e.ana.ID, role, disabled); err != nil {
			t.Fatal(err)
		}
	}
	for _, wrong := range []string{"", "rat_", "rat_" + strings.Repeat("0", 64), secret[4:], secret + "0", strings.ToUpper(secret)} {
		refused(t, e, wrong, "não existe")
	}
	works("novo")

	policy(cp.APITokenPolicy{MaxDays: 90})
	refused(t, e, secret, "desligou")
	policy(cp.APITokenPolicy{Enabled: true, MaxDays: 90})
	works("religado")

	*e.clock = e.clock.AddDate(0, 0, 10)
	policy(cp.APITokenPolicy{Enabled: true, MaxDays: 10})
	refused(t, e, secret, "venceu")
	list, err := e.List(ctx, e.ana)
	if err != nil || !list[0].Expired || !list[0].ExpiresAt.Equal(*e.clock) {
		t.Errorf("a lista mostra a validade que vale: %+v %v", list, err)
	}
	policy(cp.APITokenPolicy{Enabled: true, MaxDays: 90})

	access(cp.RoleDev, true)
	refused(t, e, secret, "bloqueado")
	access(cp.RoleAuditor, false)
	if user, err := e.User(ctx, secret); err != nil || user.Role != cp.RoleAuditor {
		t.Errorf("rebaixada: %+v %v", user, err)
	}
	access(cp.RoleDev, false)

	*e.clock = e.clock.AddDate(0, 0, 50)
	refused(t, e, secret, "venceu")
	*e.clock = e.clock.AddDate(0, 0, -1)
	works("na véspera")
	if err := e.Revoke(ctx, e.ana, token.ID); err != nil {
		t.Fatal(err)
	}
	refused(t, e, secret, "revogado")
}

// Quem sai do provedor de login não entra mais, e a plataforma não fica sabendo:
// sem um login recente, o token para. Entrar de novo o reativa.
func TestTokenEsperaLoginRecente(t *testing.T) {
	e := setup(t)
	enter := func(at time.Time) {
		t.Helper()
		if _, err := e.db.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev, LastLoginAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	days := func(n int) {
		t.Helper()
		if err := e.SetPolicy(ctx, e.ops, cp.APITokenPolicy{Enabled: true, MaxDays: 90, LoginDays: n}); err != nil {
			t.Fatal(err)
		}
	}
	works := func(what, secret string) {
		t.Helper()
		if _, err := e.User(ctx, secret); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	parked := func() bool {
		t.Helper()
		list, err := e.List(ctx, e.ana)
		if err != nil || len(list) != 1 {
			t.Fatalf("%+v %v", list, err)
		}
		return list[0].NeedsLogin
	}
	_, secret := e.create(t, CreateRequest{Name: "CI", ExpiresInDays: 90})
	works("sem a exigência", secret)

	days(30)
	refused(t, e, secret, "saia e entre de novo nela para reativar") // ninguém sabe quando a Ana entrou
	enter(*e.clock)
	works("acabou de entrar", secret)
	*e.clock = e.clock.Add(30*24*time.Hour - time.Second)
	works("no último instante", secret)
	*e.clock = e.clock.Add(time.Second)
	refused(t, e, secret, "faz 30 dias ou mais")
	if !parked() {
		t.Error("a lista não diz que o token está parado")
	}
	days(31)
	works("com o prazo maior", secret)
	days(30)
	enter(*e.clock)
	works("entrou de novo", secret)
	if parked() {
		t.Error("a lista ainda diz que o token está parado")
	}
	*e.clock = e.clock.AddDate(0, 0, 40)
	days(0)
	works("com a exigência desligada", secret)

	// A conta com senha se bloqueia na própria plataforma.
	days(1)
	bia := e.local(t)
	_, secret, err := e.Create(ctx, bia, CreateRequest{Name: "CI", Scopes: []cp.Scope{cp.TasksRead}})
	if err != nil {
		t.Fatal(err)
	}
	works("conta com senha", secret)
}

// local cria uma conta com senha já escolhida.
func (e env) local(t *testing.T) cp.User {
	t.Helper()
	bia, err := e.db.CreateLocalUser(ctx, cp.User{Subject: "local|bia@x.com", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev}, "h")
	if err == nil {
		_, err = e.db.SetPassword(ctx, bia.ID, "h", false, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	return bia
}

// Quem tinha a senha vazada pode ter criado um token: redefini-la apaga todos,
// e trocar a provisória não os traz de volta.
func TestSenhaRedefinidaApagaOsTokens(t *testing.T) {
	e := setup(t)
	bia := e.local(t)
	_, secret, err := e.Create(ctx, bia, CreateRequest{Name: "CI", Scopes: []cp.Scope{cp.TasksRead}})
	if err != nil {
		t.Fatal(err)
	}
	logins := access.New(e.audit, e.db, nil)
	if _, err := logins.ResetPassword(ctx, e.ops, bia.ID); err != nil {
		t.Fatal(err)
	}
	refused(t, e, secret, "revogado")
	if trail := strings.Join(e.audit.entries, "\n"); !strings.Contains(trail, "Ops|person.password_reset|bia@x.com|1 token de API apagado") {
		t.Errorf("auditoria: %s", trail)
	}
	if _, _, err := e.Create(ctx, bia, CreateRequest{Name: "Outro", Scopes: []cp.Scope{cp.TasksRead}}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token novo com a senha provisória: %v", err)
	}
	if _, err := e.db.SetPassword(ctx, bia.ID, "h2", false, false); err != nil {
		t.Fatal(err)
	}
	refused(t, e, secret, "revogado")
}

func TestQuemRevogaETrocaAsRegras(t *testing.T) {
	e := setup(t)
	bia, _ := e.db.UpsertUser(ctx, cp.User{Subject: "kc|bia", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	a, _ := e.create(t, CreateRequest{Name: "A"})
	b, _ := e.create(t, CreateRequest{Name: "B"})
	if err := e.Revoke(ctx, bia, a.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o token de outra pessoa parece não existir: %v", err)
	}
	if err := e.Revoke(ctx, e.ana, "tok-nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("token que não existe: %v", err)
	}
	if _, err := e.ListAll(ctx, bia); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("a lista de todos: %v", err)
	}
	if list, err := e.ListAll(ctx, e.ops); err != nil || len(list) != 2 || list[0].OwnerEmail != "ana@x.com" {
		t.Errorf("a lista do administrador: %+v %v", list, err)
	}
	if list, err := e.List(ctx, bia); err != nil || len(list) != 0 {
		t.Errorf("a lista da Bia: %+v %v", list, err)
	}
	if err := e.Revoke(ctx, e.ops, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Revoke(ctx, e.ana, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.SetPolicy(ctx, e.ana, cp.APITokenPolicy{Enabled: true, MaxDays: 5}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("regras por quem não administra: %v", err)
	}
	for _, days := range []int{0, -1, 366} {
		if err := e.SetPolicy(ctx, e.ops, cp.APITokenPolicy{Enabled: true, MaxDays: days}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("máximo de %d dias: %v", days, err)
		}
	}
	for _, days := range []int{-1, 366} {
		if err := e.SetPolicy(ctx, e.ops, cp.APITokenPolicy{Enabled: true, MaxDays: 90, LoginDays: days}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("login a cada %d dias: %v", days, err)
		}
	}
	if p, err := e.Policy(ctx); err != nil || p != (cp.APITokenPolicy{Enabled: true, MaxDays: 90}) {
		t.Errorf("as regras não deveriam ter mudado: %+v %v", p, err)
	}
	if err := e.SetPolicy(ctx, e.ops, cp.APITokenPolicy{MaxDays: 365, LoginDays: 15}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Create(ctx, e.ana, CreateRequest{Name: "x", Scopes: []cp.Scope{cp.TasksRead}}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("criar com os tokens desligados: %v", err)
	}
	trail := strings.Join(e.audit.entries, "\n")
	for _, want := range []string{
		"Ops|token.revoke|" + a.ID + "|A, de ana@x.com", "Ana|token.revoke|" + b.ID + "|B",
		"Ops|token.policy||ligados, até 90 dias, sem exigir login recente", "Ops|token.policy||desligados, até 365 dias, com login a cada 15 dias",
	} {
		if !strings.Contains(trail, want) {
			t.Errorf("faltou %q em:\n%s", want, trail)
		}
	}
}

// O último uso não vira uma escrita por pedido.
func TestUltimoUsoComFolga(t *testing.T) {
	e := setup(t)
	token, secret := e.create(t, CreateRequest{Name: "CI"})
	used := func() time.Time {
		t.Helper()
		if _, err := e.User(ctx, secret); err != nil {
			t.Fatal(err)
		}
		got, _ := e.db.GetAPIToken(ctx, token.ID)
		return got.LastUsedAt
	}
	first := used()
	if !first.Equal(*e.clock) {
		t.Fatalf("primeiro uso: %v", first)
	}
	*e.clock = e.clock.Add(useEvery - time.Second)
	if got := used(); !got.Equal(first) {
		t.Errorf("gravou de novo cedo demais: %v", got)
	}
	*e.clock = e.clock.Add(time.Second)
	if got := used(); !got.Equal(*e.clock) {
		t.Errorf("depois da folga: %v", got)
	}
}

func TestBancoForaDoAr(t *testing.T) {
	e := setup(t)
	token, secret := e.create(t, CreateRequest{Name: "CI"})
	req := CreateRequest{Name: "x", Scopes: []cp.Scope{cp.TasksRead}}
	auth := func() error { _, err := e.User(ctx, secret); return err }
	create := func() error { _, _, err := e.Create(ctx, e.ana, req); return err }
	list := func() error { _, err := e.List(ctx, e.ana); return err }
	for _, c := range []struct {
		fail string
		op   func() error
	}{
		{"FindAPIToken", auth}, {"APITokenPolicy", auth}, {"GetUser", auth},
		{"APITokenPolicy", create}, {"ListAPITokens", create}, {"CreateAPIToken", create},
		{"APITokenPolicy", list}, {"ListAPITokens", list},
		{"DeleteAPIToken", func() error { return e.Revoke(ctx, e.ana, token.ID) }},
		{"SetAPITokenPolicy", func() error { return e.SetPolicy(ctx, e.ops, cp.APITokenPolicy{MaxDays: 1}) }},
	} {
		e.db.Fail(c.fail)
		// Uma falha do banco não é uma recusa: quem chama precisa tentar de novo.
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) || errors.Is(err, ErrRejected) {
			t.Errorf("%s: %v", c.fail, err)
		}
	}
	e.db.Fail("SetAPITokenUsed")
	if err := auth(); err != nil || !strings.Contains(e.logs.String(), "último uso") || strings.Contains(e.logs.String(), secret) {
		t.Errorf("sem gravar o uso, o pedido segue: %v %s", err, e.logs)
	}
}

// O token não faz o que a pessoa já não pode fazer no navegador.
func TestTokenDeQuemPrecisaDoSegundoFator(t *testing.T) {
	e := setup(t)
	lia, err := e.db.CreateLocalUser(ctx, cp.User{Subject: cp.LocalPrefix + "lia@x.com", Email: "lia@x.com", Name: "Lia", Role: cp.RoleDev}, "h")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.SetPassword(ctx, lia.ID, "h2", false, false); err != nil {
		t.Fatal(err)
	}
	_, sso := e.create(t, CreateRequest{Name: "SSO", ExpiresInDays: 60})
	e.ana = lia
	_, own := e.create(t, CreateRequest{Name: "CI", ExpiresInDays: 60})
	works := func(secret string) error { _, err := e.User(ctx, secret); return err }

	if err := works(own); err != nil {
		t.Fatalf("sem a regra: %v", err)
	}
	org, _ := e.db.Organization(ctx)
	org.Policy.Login.SecondFactor = cp.SecondFactorEveryone
	if err := e.db.SetOrganization(ctx, org); err != nil {
		t.Fatal(err)
	}
	if err := works(own); err == nil || !strings.Contains(err.Error(), "segundo fator") {
		t.Errorf("sem o fator exigido: %v", err)
	}
	if err := works(sso); err != nil {
		t.Errorf("quem entra por SSO: %v", err)
	}
	// Sem o login com senha, não há onde ligar: mandar a pessoa entrar seria um beco.
	local, broken := true, error(nil)
	e.LocalEnabled = func(context.Context) (bool, error) { return local, broken }
	if err := works(own); err == nil || !strings.Contains(err.Error(), "entre na plataforma para ligar") {
		t.Errorf("com o login por senha: %v", err)
	}
	local = false
	if err := works(own); !errors.Is(err, ErrRejected) || strings.Contains(err.Error(), "entre na plataforma") || !strings.Contains(err.Error(), "está desligado") {
		t.Errorf("sem o login por senha: %v", err)
	}
	broken = storetest.ErrInjected
	if err := works(own); !errors.Is(err, storetest.ErrInjected) || errors.Is(err, ErrRejected) {
		t.Errorf("sem saber se está ligado: %v", err)
	}
	e.db.Fail("Organization")
	if err := works(own); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem saber a regra: %v", err)
	}
	e.db.Fail()

	now := *e.clock
	if _, err := e.db.PutPendingFactor(ctx, cp.SecondFactor{ID: "f", UserID: lia.ID, Kind: cp.FactorTOTP, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := works(own); err == nil {
		t.Error("um fator por confirmar não basta")
	}
	if _, err := e.db.ActivateFactor(ctx, cp.FactorActivation{UserID: lia.ID, ID: "f", Step: 1, At: now}); err != nil {
		t.Fatal(err)
	}
	if err := works(own); err != nil {
		t.Errorf("volta quando a pessoa liga: %v", err)
	}
}
