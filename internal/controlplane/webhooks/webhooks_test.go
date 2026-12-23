package webhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/storetest"
)

var ctx = context.Background()

// platform guarda a auditoria e os avisos.
type platform struct {
	db      cp.Store
	mu      sync.Mutex
	entries []string
	notices []string
}

func (p *platform) Audit(_ context.Context, actor cp.User, action, target, detail string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = append(p.entries, strings.Join([]string{actor.Name, action, target, detail}, "|"))
}

func (p *platform) Notify(userID, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notices = append(p.notices, userID+"|"+text)
}

func (p *platform) NotifyAdmins(_ context.Context, text string) { p.Notify("administração", text) }

// trail são os registros que a plataforma e o banco gravaram, e os avisos.
func (p *platform) trail() string {
	saved, err := p.db.PageAudit(ctx, cp.PageQuery{Limit: 1000, Asc: true})
	p.mu.Lock()
	defer p.mu.Unlock()
	lines := slices.Clone(p.entries)
	for _, e := range saved {
		lines = append(lines, strings.Join([]string{e.Actor, e.Action, e.Target, e.Detail}, "|"))
	}
	return fmt.Sprint(strings.Join(append(lines, p.notices...), "\n"), err)
}

// vault é o cofre em memória; com err, está fora do ar.
type vault struct {
	mu      sync.Mutex
	secrets map[string]cp.WebhookSecret
	err     error
}

func (v *vault) WebhookSecret(_ context.Context, id string) (cp.WebhookSecret, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.secrets[id], v.err
}

func (v *vault) SetWebhookSecret(_ context.Context, id string, s cp.WebhookSecret) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err == nil {
		v.secrets[id] = s
	}
	return v.err
}

func (v *vault) DeleteWebhookSecret(_ context.Context, id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err == nil {
		delete(v.secrets, id)
	}
	return v.err
}

func (v *vault) fail(err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.err = err
}

type meter struct {
	mu      sync.Mutex
	results []string
}

func (m *meter) WebhookDelivery(result string, _ time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = append(m.results, result)
}
func (m *meter) Routine(string, error) {}

// received é um pedido que chegou ao destino.
type received struct {
	path, id, timestamp, signature, body string
}

type env struct {
	*Service
	t        *testing.T
	db       *storetest.Faulty
	platform *platform
	vault    *vault
	meter    *meter
	logs     *syncBuffer
	target   *target
	clockMu  sync.Mutex
	clock    time.Time
	answer   func(http.ResponseWriter, *http.Request) // nil responde 200
	gotMu    sync.Mutex
	got      []received
	// ana e bia são do time, que a bia mantém; o rui está fora dele.
	ana, bia, rui, ops cp.User
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newStore é o Postgres dos testes, se houver um: é nele que a fila precisa valer.
func newStore(t *testing.T) cp.Store {
	t.Helper()
	if os.Getenv("RA_TEST_DATABASE_URL") == "" {
		return memstore.New()
	}
	s, err := pgstore.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// setup liga os webhooks, com um destino de verdade em 127.0.0.1.
func setup(t *testing.T) *env {
	t.Helper()
	db := storetest.NewFaulty(newStore(t))
	e := &env{t: t, db: db, platform: &platform{db: db}, vault: &vault{secrets: map[string]cp.WebhookSecret{}}, meter: &meter{}, logs: &syncBuffer{}}
	person := func(name string, role cp.Role) cp.User {
		u, err := db.UpsertUser(ctx, cp.User{Subject: "kc|" + name, Email: name + "@x.com", Name: name, Role: role})
		e.must(err)
		return u
	}
	e.ana, e.bia, e.rui, e.ops = person("Ana", cp.RoleDev), person("Bia", cp.RoleDev), person("Rui", cp.RoleDev), person("Ops", cp.RoleAdmin)
	e.must(db.CreateTeam(ctx, cp.Team{ID: "team-1", Name: "Pagamentos", Policy: cp.Unrestricted}))
	e.must(db.AddMember(ctx, "team-1", e.ana.ID, cp.TeamMember))
	e.must(db.AddMember(ctx, "team-1", e.bia.ID, cp.TeamMaintainer))
	e.ana, e.bia = e.user(e.ana), e.user(e.bia)

	e.target = newTarget(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.gotMu.Lock()
		e.got = append(e.got, received{r.URL.Path, r.Header.Get("webhook-id"), r.Header.Get("webhook-timestamp"), r.Header.Get("webhook-signature"), string(body)})
		answer := e.answer
		e.gotMu.Unlock()
		if answer != nil {
			answer(w, r)
		}
	})
	e.Service = New(db, e.vault, e.platform, loopback(t, e.target), e.meter, slog.New(slog.NewTextHandler(e.logs, nil)))
	e.sync()
	e.now = func() time.Time {
		e.clockMu.Lock()
		defer e.clockMu.Unlock()
		return e.clock
	}
	_, err := e.SetPolicy(ctx, e.ops, cp.WebhookPolicy{Enabled: true})
	e.must(err)
	return e
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) check(what string, ok bool) {
	e.t.Helper()
	if !ok {
		e.t.Errorf("%s", what)
	}
}

// user relê a pessoa, como a cada pedido.
func (e *env) user(u cp.User) cp.User {
	e.t.Helper()
	u, err := e.db.GetUser(ctx, u.ID)
	e.must(err)
	return u
}

// sync adianta o relógio dos testes se o de verdade o alcançou: é com o de
// verdade que o banco marca os eventos, e o que já se gravou precisa ter vencido,
// por mais que a preparação demore. Ele nunca volta.
func (e *env) sync() {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	if now := time.Now(); !e.clock.After(now) {
		e.clock = now.Add(2 * time.Second).UTC().Truncate(time.Second)
	}
}

// Deliver é uma passada da rotina com o relógio em dia.
func (e *env) Deliver(ctx context.Context) error {
	e.sync()
	return e.Service.Deliver(ctx)
}

func (e *env) pass(d time.Duration) {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	e.clock = e.clock.Add(d)
}

func (e *env) reply(status int) {
	e.gotMu.Lock()
	defer e.gotMu.Unlock()
	e.answer = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("segredo da rede de dentro"))
	}
}

// taken devolve o que chegou desde a última vez.
func (e *env) taken() []received {
	e.gotMu.Lock()
	defer e.gotMu.Unlock()
	out := e.got
	e.got = nil
	return out
}

// round é uma passada da rotina, com as entregas terminadas.
func (e *env) round() {
	e.t.Helper()
	e.must(e.Deliver(ctx))
	e.Wait()
}

func (e *env) hook(u cp.User, scope cp.WebhookScope) Created {
	e.t.Helper()
	req := CreateRequest{Name: "Avisos", URL: e.target.URL + "/" + string(scope) + "?chave=segredo-do-endereco", Scope: scope, Events: cp.EventTypes}
	if scope == cp.WebhookTeam {
		req.TeamID = "team-1"
	}
	w, err := e.Create(ctx, u, req)
	e.must(err)
	return w
}

func (e *env) sandbox(id string, owner cp.User, team string) {
	e.t.Helper()
	e.must(e.db.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner.ID, TeamID: team, Title: "Título secreto", State: cp.StateProvisioning}, cp.Quota{}))
}

func (e *env) history(id string) []cp.Delivery {
	e.t.Helper()
	list, err := e.db.PageDeliveries(ctx, id, cp.PageQuery{Limit: 100, Asc: true})
	e.must(err)
	return list
}

func TestCriarWebhookPausado(t *testing.T) {
	t.Parallel()
	e := setup(t)
	req := CreateRequest{Name: "Cópia", URL: e.target.URL + "/x", Scope: cp.WebhookPersonal, Events: cp.EventTypes, State: cp.WebhookPaused}
	w, err := e.Create(ctx, e.ana, req)
	e.must(err)
	saved, err := e.db.GetWebhook(ctx, w.ID)
	e.must(err)
	e.check("nasce pausado", w.State == cp.WebhookPaused && saved.State == cp.WebhookPaused)
	req.Name, req.State = "Ligado", ""
	w, err = e.Create(ctx, e.ana, req)
	e.must(err)
	e.check("sem dizer nada, nasce ligado", w.State == cp.WebhookActive)
}

func TestCriarWebhook(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.check("segredo: "+w.Secret, regexp.MustCompile(`^whsec_[A-Za-z0-9+/]{43}=$`).MatchString(w.Secret))
	e.check("dona vê o endereço e pode tudo", w.URL != "" && slices.Equal(w.Can, []cp.Action{cp.DeleteWebhook, cp.EditWebhook, cp.ViewWebhook}) && w.Blocked == "")
	trail := e.platform.trail() + e.logs.String()
	e.check("rastro: "+trail, strings.Contains(trail, "Ana|webhook.create|"+w.ID+"|Avisos: personal, task.started ") && strings.Contains(trail, ", para 127.0.0.1"))
	e.check("sem o segredo nem o caminho no rastro", !strings.Contains(trail, w.Secret) && !strings.Contains(trail, "segredo-do-endereco"))
	list, err := e.List(ctx, e.ana)
	raw, _ := json.Marshal(list)
	e.check("lista sem o segredo", err == nil && len(list) == 1 && !strings.Contains(string(raw), w.Secret))

	auditor := e.user(e.rui)
	auditor.Role = cp.RoleAuditor
	provisional := e.user(e.rui)
	provisional.MustChangePassword = true
	good := CreateRequest{Name: "x", URL: "https://hooks.example.com", Scope: cp.WebhookPersonal, Events: cp.EventTypes}
	for name, c := range map[string]struct {
		user   cp.User
		change func(*CreateRequest)
		want   error
	}{
		"auditor":                  {auditor, nil, cp.ErrForbidden},
		"senha provisória":         {provisional, nil, cp.ErrForbidden},
		"time, sem ser maintainer": {e.ana, func(r *CreateRequest) { r.Scope, r.TeamID = cp.WebhookTeam, "team-1" }, cp.ErrNotFound},
		"time, de fora":            {e.rui, func(r *CreateRequest) { r.Scope, r.TeamID = cp.WebhookTeam, "team-1" }, cp.ErrNotFound},
		"time, sem dizer qual":     {e.bia, func(r *CreateRequest) { r.Scope = cp.WebhookTeam }, cp.ErrNotInTeam},
		"organização, sem ser adm": {e.ana, func(r *CreateRequest) { r.Scope = cp.WebhookOrganization }, cp.ErrForbidden},
		"alcance que não existe":   {e.ana, func(r *CreateRequest) { r.Scope = "tudo" }, cp.ErrInvalidInput},
		"time com outro alcance":   {e.bia, func(r *CreateRequest) { r.TeamID = "team-1" }, cp.ErrInvalidInput},
		"estado que não existe":    {e.ana, func(r *CreateRequest) { r.State = "bloqueado" }, cp.ErrInvalidInput},
		"sem eventos":              {e.ana, func(r *CreateRequest) { r.Events = nil }, cp.ErrInvalidInput},
		"IP de dentro":             {e.ana, func(r *CreateRequest) { r.URL = "https://10.0.0.1/x" }, cp.ErrInvalidInput},
	} {
		req := good
		if c.change != nil {
			c.change(&req)
		}
		if _, err := e.Create(ctx, c.user, req); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, esperado %v", name, err, c.want)
		}
	}

	e.vault.fail(errors.New("fora"))
	_, err = e.Create(ctx, e.ana, good)
	e.check("sem o cofre, não cria", errors.Is(err, cp.ErrSecretsUnavailable) && len(e.vault.secrets) == 1)
	e.vault.fail(nil)
	e.db.Fail("CreateWebhook")
	_, err = e.Create(ctx, e.ana, good)
	e.check("sem o banco, o segredo não fica no cofre", errors.Is(err, storetest.ErrInjected) && len(e.vault.secrets) == 1)
	e.db.Fail()
	for range maxPerOwner - 1 {
		e.hook(e.ana, cp.WebhookPersonal)
	}
	_, err = e.Create(ctx, e.ana, good)
	e.check("limite por pessoa", errors.Is(err, cp.ErrConflict) && len(e.vault.secrets) == maxPerOwner)
}

func TestRegrasDaOrganizacao(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	blocked := func() Block {
		t.Helper()
		list, err := e.List(ctx, e.ana)
		e.must(err)
		return list[0].Blocked
	}
	e.check("nada bloqueado", blocked() == "")
	_, err := e.SetPolicy(ctx, e.ana, cp.WebhookPolicy{})
	e.check("só a administração muda as regras", errors.Is(err, cp.ErrForbidden))
	_, err = e.SetPolicy(ctx, e.ops, cp.WebhookPolicy{Hosts: []string{"exa mple"}})
	e.check("destino inválido", errors.Is(err, cp.ErrInvalidInput))

	p, err := e.SetPolicy(ctx, e.ops, cp.WebhookPolicy{Enabled: true, Hosts: []string{"*.Example.com"}})
	e.check("destinos", err == nil && slices.Equal(p.Hosts, []string{".example.com"}))
	e.check("destino fora da lista", blocked() == BlockHost)
	e.sandbox("sbx-1", e.ana, "")
	e.round()
	e.check("não recebe", len(e.taken()) == 0 && e.history(w.ID)[0].Status == cp.DeliveryDiscarded && e.history(w.ID)[0].Body == "")
	_, err = e.Create(ctx, e.ana, CreateRequest{Name: "x", URL: "https://outro.example.org", Scope: cp.WebhookPersonal, Events: cp.EventTypes})
	e.check("nem se cria", errors.Is(err, cp.ErrInvalidInput))

	_, err = e.SetPolicy(ctx, e.ops, cp.WebhookPolicy{})
	e.check("desligados", err == nil && blocked() == BlockPolicy)
	_, err = e.Create(ctx, e.ana, CreateRequest{Name: "x", URL: "https://a.example.com", Scope: cp.WebhookPersonal, Events: cp.EventTypes})
	e.check("não se cria", errors.Is(err, cp.ErrConflict))
	_, err = e.Ping(ctx, e.ana, w.ID)
	e.check("nem se testa", errors.Is(err, cp.ErrConflict))
	got, err := e.Policy(ctx)
	e.check("regras", err == nil && !got.Enabled)
	trail := e.platform.trail()
	e.check(trail, strings.Contains(trail, "Ops|webhook.policy||ligados, só para .example.com") && strings.Contains(trail, "Ops|webhook.policy||desligados, qualquer destino"))
}

func TestTimeQueNaoAceitaWebhooks(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.bia, cp.WebhookTeam)
	e.must(closeTeam(e))
	list, err := e.List(ctx, e.bia)
	e.check("aparece parado", err == nil && list[0].Blocked == BlockTeam)
	_, err = e.Ping(ctx, e.bia, w.ID)
	e.check("não se testa", errors.Is(err, cp.ErrConflict))
	req := CreateRequest{Name: "x", URL: "https://a.example.com", Scope: cp.WebhookTeam, TeamID: "team-1", Events: cp.EventTypes}
	_, err = e.Create(ctx, e.bia, req)
	e.check("não se cria outro", errors.Is(err, cp.ErrConflict))
	// O pessoal continua, para o que é só da pessoa.
	mine := e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-1", e.ana, "")
	e.round()
	e.check("o que é só da ana chega", e.history(mine.ID)[0].Status == cp.DeliveryDelivered)

	// Sem saber o que o time quer, nada muda nem se cria.
	for _, broken := range []string{"GetTeam", "Organization"} {
		e.db.Fail(broken)
		_, list := e.List(ctx, e.bia)
		_, create := e.Create(ctx, e.bia, req)
		name := "Outro"
		_, update := e.Update(ctx, e.bia, w.ID, UpdateRequest{Name: &name})
		for _, err := range []error{list, create, update} {
			e.check(broken+" com defeito: "+fmt.Sprint(err), errors.Is(err, storetest.ErrInjected))
		}
	}
}

func TestQuemMexeNoWebhook(t *testing.T) {
	t.Parallel()
	e := setup(t)
	personal, team := e.hook(e.ana, cp.WebhookPersonal), e.hook(e.bia, cp.WebhookTeam)
	e.hook(e.ops, cp.WebhookOrganization)
	for _, c := range []struct {
		user cp.User
		want int
	}{{e.ana, 1}, {e.bia, 1}, {e.rui, 0}, {e.ops, 3}} {
		list, err := e.List(ctx, c.user)
		e.check(fmt.Sprintf("%s vê %d", c.user.Name, len(list)), err == nil && len(list) == c.want)
		for _, w := range list {
			e.check("o endereço inteiro é só de quem criou", (w.URL != "") == (w.OwnerID == c.user.ID) && w.Host == "127.0.0.1")
		}
	}
	name := "Outro"
	calls := map[string]func(cp.User, string) error{
		"editar": func(u cp.User, id string) error {
			_, err := e.Update(ctx, u, id, UpdateRequest{Name: &name})
			return err
		},
		"segredo": func(u cp.User, id string) error { _, err := e.RotateSecret(ctx, u, id); return err },
		"ping":    func(u cp.User, id string) error { _, err := e.Ping(ctx, u, id); return err },
		"histórico": func(u cp.User, id string) error {
			_, err := e.Deliveries(ctx, u, id, cp.PageQuery{Limit: 1})
			return err
		},
		"reenviar":   func(u cp.User, id string) error { _, err := e.Resend(ctx, u, id, "whd-1"); return err },
		"não existe": func(u cp.User, _ string) error { _, err := e.Ping(ctx, u, "whk-nao"); return err },
	}
	for what, call := range calls {
		e.check(what+", de fora", errors.Is(call(e.rui, personal.ID), cp.ErrNotFound))
		e.check(what+", a administração", errors.Is(call(e.ops, team.ID), cp.ErrNotFound))
	}
	e.check("apagar, de fora", errors.Is(e.Delete(ctx, e.rui, personal.ID), cp.ErrNotFound))
	e.must(e.Delete(ctx, e.ops, personal.ID))
	e.must(e.Delete(ctx, e.bia, team.ID))
	e.check("o segredo vai junto", len(e.vault.secrets) == 1)
	e.check(e.platform.trail(), strings.Contains(e.platform.trail(), "para 127.0.0.1, de Ana"))

	last := e.hook(e.ana, cp.WebhookPersonal)
	e.db.Fail("DeleteWebhook")
	e.check("sem o banco", errors.Is(e.Delete(ctx, e.ana, last.ID), storetest.ErrInjected))
	e.db.Fail()
	e.vault.fail(errors.New("fora"))
	e.must(e.Delete(ctx, e.ana, last.ID))
	e.check("o segredo que ficou vai para o registro", strings.Contains(e.logs.String(), "ficou no cofre"))
}

func TestEditarWebhook(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	update := func(req UpdateRequest) (View, error) { return e.Update(ctx, e.ana, w.ID, req) }
	name, paused, active, failed := "CI", cp.WebhookPaused, cp.WebhookActive, cp.WebhookFailed
	got, err := update(UpdateRequest{Name: &name, Events: []cp.EventType{cp.EventTaskFailed}, State: &paused})
	e.check("editado", err == nil && got.Name == "CI" && len(got.Events) == 1 && got.State == cp.WebhookPaused && got.URL == w.URL)
	_, err = e.Ping(ctx, e.ana, w.ID)
	e.check("pausado não se testa", errors.Is(err, cp.ErrConflict))
	inside, bad := "https://192.168.0.1/x", "ftp://x"
	for what, req := range map[string]UpdateRequest{"estado da plataforma": {State: &failed}, "IP de dentro": {URL: &inside}, "endereço": {URL: &bad}, "eventos": {Events: []cp.EventType{}}} {
		_, err := update(req)
		e.check(what, errors.Is(err, cp.ErrInvalidInput))
	}
	_, err = e.SetPolicy(ctx, e.ops, cp.WebhookPolicy{Enabled: true, Hosts: []string{"example.com"}})
	e.must(err)
	got, err = update(UpdateRequest{State: &active})
	e.check("o destino que saiu da lista não impede de editar", err == nil && got.Blocked == BlockHost)
	for _, method := range []string{"GetWebhook", "WebhookPolicy", "UpdateWebhook"} {
		e.db.Fail(method)
		_, err := update(UpdateRequest{Name: &name})
		e.check("com "+method+" fora", errors.Is(err, storetest.ErrInjected))
	}
}

func TestTrocarSegredo(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	next, err := e.RotateSecret(ctx, e.ana, w.ID)
	e.check("novo segredo", err == nil && next != w.Secret && strings.HasPrefix(next, SecretPrefix))
	verify := func(secrets ...string) {
		t.Helper()
		_, err := e.Ping(ctx, e.ana, w.ID)
		e.must(err)
		e.round()
		got := e.taken()
		if len(got) != 1 {
			t.Fatalf("recebidos: %+v", got)
		}
		want := []string{}
		for _, s := range secrets {
			signature, err := sign(s, got[0].id, e.now(), got[0].body)
			e.must(err)
			want = append(want, signature)
		}
		e.check("assinaturas: "+got[0].signature, got[0].signature == strings.Join(want, " "))
	}
	verify(next, w.Secret)
	e.pass(secretOverlap)
	verify(next)
	e.vault.fail(errors.New("fora"))
	_, err = e.RotateSecret(ctx, e.ana, w.ID)
	e.check("sem o cofre", errors.Is(err, cp.ErrSecretsUnavailable))
	e.check("sem segredo no rastro", !strings.Contains(e.platform.trail()+e.logs.String(), next[len(SecretPrefix):]))
}

// O exemplo publicado no Standard Webhooks.
func TestAssinaturaDoPadrao(t *testing.T) {
	got, err := sign("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "msg_p5jXN8AQM9LWM0D4loKWxJek", time.Unix(1614265330, 0), `{"test": 2432232314}`)
	if err != nil || got != "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=" {
		t.Errorf("%s %v", got, err)
	}
	if _, err := signatures(cp.WebhookSecret{Current: "whsec_%"}, "", time.Now(), ""); err == nil {
		t.Error("segredo estragado")
	}
}

func TestPessoaBloqueadaNaoCria(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.must(e.db.SetUserAccess(ctx, e.rui.ID, cp.RoleDev, true))
	_, err := e.Create(ctx, e.user(e.rui), CreateRequest{Name: "x", URL: "https://a.example.com", Scope: cp.WebhookPersonal, Events: cp.EventTypes})
	e.check("bloqueada", errors.Is(err, cp.ErrForbidden))
}
