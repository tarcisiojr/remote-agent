package variables_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/variables"
)

const secret = "valor-que-nao-pode-vazar"

var ctx = context.Background()

// vault é um cofre em que uma operação falha a partir da n-ésima. Com lost, a gravação
// acontece e só a resposta se perde.
type vault struct {
	*secrets.Store
	mu    sync.Mutex
	fail  string // "write", "delete" ou os dois
	after int
	lost  bool
}

var errDown = errors.New("cofre fora do ar")

func (v *vault) broken(op string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !strings.Contains(v.fail, op) {
		return false
	}
	v.after--
	return v.after < 0
}

func (v *vault) SetVariableValue(ctx context.Context, x cp.Variable, value string) error {
	if v.broken("write") {
		if v.lost {
			_ = v.Store.SetVariableValue(ctx, x, value)
		}
		return errDown
	}
	return v.Store.SetVariableValue(ctx, x, value)
}

func (v *vault) DeleteVariableValue(ctx context.Context, id string) error {
	if v.broken("delete") {
		return errDown
	}
	return v.Store.DeleteVariableValue(ctx, id)
}

type env struct {
	cptest.Env
	vars  *variables.Service
	vault *vault
	db    *storetest.Faulty
}

// setup tem o time web, com a Ana de membro e a Bia de maintainer.
func setup(t *testing.T) *env {
	t.Helper()
	e := &env{Env: cptest.Setup(t, nil, nil), vault: &vault{Store: secrets.NewStore(secrets.NewMemory())}}
	e.db = storetest.NewFaulty(e.Store)
	e.vars = variables.New(e.db, e.vault, e.Svc)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	return e
}

func (e *env) value(t *testing.T, v cp.Variable) string {
	t.Helper()
	got, _, err := e.vault.VariableValue(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *env) audit(t *testing.T) string {
	t.Helper()
	list, err := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 100, Asc: true})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, a := range list {
		out = append(out, a.Actor+" "+a.Action+" "+a.Target+" ("+a.Detail+")")
	}
	return strings.Join(out, "\n")
}

func req(name, repo string) variables.Request {
	return variables.Request{Name: name, Value: secret, Repo: repo}
}

func TestVariavelDoTimeDoCadastroAoFim(t *testing.T) {
	e := setup(t)
	saved, err := e.vars.PutTeam(ctx, e.Bia, "web", req("NPM_TOKEN", ""))
	if err != nil || e.value(t, saved.Variable) != secret {
		t.Fatalf("%+v %v", saved, err)
	}
	again := req("NPM_TOKEN", "")
	again.Value = "outro"
	if next, err := e.vars.PutTeam(ctx, e.Admin, "web", again); err != nil || next.ID != saved.ID || e.value(t, next.Variable) != "outro" {
		t.Errorf("trocar o valor: %+v %v", next, err)
	}
	if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("NPM_TOKEN", "https://GitLab.example.com/acme/API.git")); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[*cp.User]string{&e.Ana: " ", &e.Bia: "Ops Bia", &e.Admin: "Ops Bia"} {
		list, err := e.vars.Team(ctx, *who, "web")
		if err != nil || len(list.Items) != 2 || list.Items[0].SavedBy+" "+list.Items[1].SavedBy != want || !list.Enabled.Value || list.Limit != cp.MaxTeamVariables {
			t.Errorf("%s: %+v %v", who.Name, list, err)
		}
		if out, _ := json.Marshal(list); strings.Contains(string(out), secret) || strings.Contains(string(out), e.Bia.ID) {
			t.Errorf("%s recebeu demais: %s", who.Name, out)
		}
	}
	if err := e.vars.Delete(ctx, e.Bia, "web", saved.ID); err != nil || e.value(t, saved.Variable) != "" {
		t.Errorf("apagar: %v", err)
	}
	want := strings.Join([]string{
		"Bia team.variable_put web (NPM_TOKEN)",
		"Ops team.variable_put web (NPM_TOKEN)",
		"Bia team.variable_put web (NPM_TOKEN em gitlab.example.com/acme/api)",
		"Bia team.variable_delete web (NPM_TOKEN)",
	}, "\n")
	if got := e.audit(t); got != want {
		t.Errorf("auditoria:\n%s", got)
	}
}

func TestVariavelDaPessoaNumRepositorio(t *testing.T) {
	e := setup(t)
	saved, err := e.vars.PutOwn(ctx, e.Ana, req("NODE_OPTIONS", "gitlab.example.com/acme/api"))
	if err != nil || e.value(t, saved.Variable) != secret {
		t.Fatalf("na própria sandbox, a pessoa manda: %+v %v", saved, err)
	}
	if list, err := e.vars.Own(ctx, e.Ana); err != nil || len(list.Items) != 1 || list.Items[0].Repo != "gitlab.example.com/acme/api" {
		t.Errorf("%+v %v", list, err)
	}
	if list, err := e.vars.Own(ctx, e.Bia); err != nil || len(list.Items) != 0 {
		t.Errorf("a de outra pessoa: %+v %v", list, err)
	}
	for who, del := range map[string]func() error{
		"outra pessoa":    func() error { return e.vars.Delete(ctx, e.Bia, "", saved.ID) },
		"a administração": func() error { return e.vars.Delete(ctx, e.Admin, "", saved.ID) },
		"pelo time":       func() error { return e.vars.Delete(ctx, e.Bia, "web", saved.ID) },
	} {
		if err := del(); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", who, err)
		}
	}
	if err := e.vars.Delete(ctx, e.Ana, "", saved.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.audit(t); !strings.Contains(got, "Ana secret.put NODE_OPTIONS (em gitlab.example.com/acme/api)") || strings.Contains(got, secret) {
		t.Errorf("auditoria:\n%s", got)
	}
}

func TestQuemMexeNasVariaveisDoTime(t *testing.T) {
	e := setup(t)
	leo := e.Person(t, "leo", cp.RoleDev)
	auditor := e.Person(t, "eva", cp.RoleAuditor)
	saved, err := e.vars.PutTeam(ctx, e.Bia, "web", req("TOKEN", ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []cp.User{e.Ana, leo, auditor} {
		_, put := e.vars.PutTeam(ctx, u, "web", req("OUTRA", ""))
		if put == nil || e.vars.Delete(ctx, u, "web", saved.ID) == nil {
			t.Errorf("%s mexeu", u.Name)
		}
	}
	for _, u := range []cp.User{leo, auditor} {
		if _, err := e.vars.Team(ctx, u, "web"); err == nil {
			t.Errorf("%s viu os nomes", u.Name)
		}
	}
	// Nem um token de API de quem pode tudo.
	robot := e.Admin
	robot.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	if _, err := e.vars.PutTeam(ctx, robot, "web", req("OUTRA", "")); err == nil {
		t.Error("um token de API não guarda credenciais")
	}
}

func TestVariaveisRecusadas(t *testing.T) {
	e := setup(t)
	big := req("GRANDE", "")
	big.Value = strings.Repeat("x", secrets.MaxValueSize+1)
	for name, r := range map[string]variables.Request{
		"nome da plataforma": req("AGENTD_TOKEN", ""), "muda como os programas rodam": req("NODE_OPTIONS", ""), "minúsculas": req("token", ""),
		"sem valor": {Name: "TOKEN"}, "valor grande": big, "grupo": req("TOKEN", "gitlab.example.com/acme"), "endereço": req("TOKEN", "ftp://x/y/z"),
	} {
		if _, err := e.vars.PutTeam(ctx, e.Bia, "web", r); !errors.Is(err, cp.ErrInvalidInput) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, r := range map[string]variables.Request{"sem repositório": req("TOKEN", ""), "nome da plataforma": req("AGENTD_TOKEN", "gitlab.example.com/acme/api")} {
		if _, err := e.vars.PutOwn(ctx, e.Ana, r); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("da pessoa, %s: %v", name, err)
		}
	}
	for i := range cp.MaxTeamVariables {
		if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req(fmt.Sprintf("V%d", i), "")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("MAIS", "")); !errors.Is(err, cp.ErrVariableLimit) {
		t.Errorf("no limite: %v", err)
	}
	if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("V0", "")); err != nil {
		t.Errorf("trocar uma no limite: %v", err)
	}
}

func TestDesligadasSoSeApagam(t *testing.T) {
	e := setup(t)
	saved, err := e.vars.PutTeam(ctx, e.Bia, "web", req("TOKEN", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{TeamVariables: new(false)}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("TOKEN", "")); !errors.Is(err, variables.ErrOff) {
		t.Errorf("trocar: %v", err)
	}
	if list, err := e.vars.Team(ctx, e.Ana, "web"); err != nil || list.Enabled.Value || len(list.Items) != 1 {
		t.Errorf("%+v %v", list, err)
	}
	if err := e.vars.Delete(ctx, e.Bia, "web", saved.ID); err != nil {
		t.Errorf("apagar: %v", err)
	}
}

func TestCofreForaDoArAoGuardar(t *testing.T) {
	for _, lost := range []bool{false, true} {
		e := setup(t)
		old, err := e.vars.PutTeam(ctx, e.Bia, "web", req("ANTIGA", ""))
		if err != nil {
			t.Fatal(err)
		}
		e.vault.fail, e.vault.after, e.vault.lost = "write", 0, lost
		for _, name := range []string{"NOVA", "ANTIGA"} {
			if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req(name, "")); !errors.Is(err, cp.ErrSecretsUnavailable) || strings.Contains(err.Error(), secret) {
				t.Errorf("%s: %v", name, err)
			}
		}
		list, err := e.Store.TeamVariables(ctx, "web")
		if err != nil || len(list) != 1 || list[0].ID != old.ID {
			t.Errorf("a nova não fica pela metade, e a antiga continua: %+v %v", list, err)
		}
	}
}

// O cofre recusa a gravação e a limpeza: o que sobra não finge que foi salvo.
func TestCofreForaDoArAoGuardarEAoLimpar(t *testing.T) {
	for _, lost := range []bool{false, true} {
		e := setup(t)
		if _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("ANTIGA", "")); err != nil {
			t.Fatal(err)
		}
		e.vault.fail, e.vault.lost = "write delete", lost
		for _, name := range []string{"NOVA", "ANTIGA"} {
			if _, err := e.vars.PutTeam(ctx, e.Admin, "web", req(name, "")); !errors.Is(err, cp.ErrSecretsUnavailable) {
				t.Errorf("%s: %v", name, err)
			}
		}
		seen := func() string {
			list, err := e.vars.Team(ctx, e.Bia, "web")
			if err != nil {
				t.Fatal(err)
			}
			out := []string{}
			for _, v := range list.Items {
				out = append(out, fmt.Sprint(v.Name, " ", v.HasValue, " ", v.SavedBy))
			}
			return strings.Join(out, ", ")
		}
		if got := seen(); got != "ANTIGA true Bia, NOVA false " {
			t.Errorf("%q", got)
		}
		e.vault.fail = ""
		if _, err := e.vars.PutTeam(ctx, e.Admin, "web", req("NOVA", "")); err != nil {
			t.Fatal(err)
		}
		if got := seen(); got != "ANTIGA true Bia, NOVA true Ops" {
			t.Errorf("salva de novo: %q", got)
		}
	}
}

func TestCofreForaDoArAoApagar(t *testing.T) {
	e := setup(t)
	saved, err := e.vars.PutTeam(ctx, e.Bia, "web", req("TOKEN", ""))
	if err != nil {
		t.Fatal(err)
	}
	e.vault.fail = "delete"
	if err := e.vars.Delete(ctx, e.Bia, "web", saved.ID); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("%v", err)
	}
	if left, err := e.Store.GetVariable(ctx, saved.ID); err != nil || left.HasValue {
		t.Errorf("pedida a exclusão, ela não vale mais: %+v %v", left, err)
	}
	e.vault.fail = ""
	if err := e.vars.Delete(ctx, e.Bia, "web", saved.ID); err != nil || e.value(t, saved.Variable) != "" {
		t.Errorf("de novo: %v", err)
	}
}

// O cofre cai no meio: o time fica, e apagar de novo não deixa nenhum valor para trás.
func TestApagarOTimeComOCofreCaindoNoMeio(t *testing.T) {
	e := setup(t)
	all := []cp.Variable{}
	for _, name := range []string{"A", "B", "C"} {
		saved, err := e.vars.PutTeam(ctx, e.Bia, "web", req(name, ""))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, saved.Variable)
	}
	drop := func() error {
		return e.vars.DropTeam(ctx, "web", func() error { return e.Store.DeleteTeam(ctx, "web") })
	}
	e.vault.fail, e.vault.after = "delete", 1
	if err := drop(); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("%v", err)
	}
	left, err := e.Store.TeamVariables(ctx, "web")
	if err != nil || len(left) != 3 {
		t.Fatalf("os registros apontam o que sobrou: %+v %v", left, err)
	}
	if left[0].HasValue || left[1].HasValue || !left[2].HasValue {
		t.Errorf("a que saiu e a que parou no meio estão sem valor: %+v", left)
	}
	e.vault.fail = ""
	if err := drop(); err != nil {
		t.Fatal(err)
	}
	for _, v := range all {
		if e.value(t, v) != "" {
			t.Errorf("%s ficou no cofre", v.Name)
		}
	}
	if _, err := e.Store.GetTeam(ctx, "web"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o time: %v", err)
	}
}

// Quem guarda enquanto o time é apagado perde: nenhum valor sobra sem registro.
func TestGuardarEnquantoOTimeAcaba(t *testing.T) {
	e := setup(t)
	entered, leave := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- e.vars.DropTeam(ctx, "web", func() error {
			close(entered)
			<-leave
			return e.Store.DeleteTeam(ctx, "web")
		})
	}()
	<-entered
	late := make(chan error, 1)
	go func() { _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("TARDE", "")); late <- err }()
	close(leave)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-late; !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("%v", err)
	}
}

func TestFalhasDoBancoNasVariaveis(t *testing.T) {
	e := setup(t)
	saved, err := e.vars.PutTeam(ctx, e.Bia, "web", req("TOKEN", ""))
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]func() error{
		"listar":  func() error { _, err := e.vars.Team(ctx, e.Bia, "web"); return err },
		"guardar": func() error { _, err := e.vars.PutTeam(ctx, e.Bia, "web", req("OUTRA", "")); return err },
		"apagar":  func() error { return e.vars.Delete(ctx, e.Bia, "web", saved.ID) },
		"o time": func() error {
			return e.vars.DropTeam(ctx, "web", func() error { t.Error("apagou o time"); return nil })
		},
	}
	for method, broken := range map[string][]string{
		"TeamVariables": {"listar", "o time"}, "GetTeam": {"listar", "guardar"}, "Organization": {"listar", "guardar"}, "GetUser": {"listar"},
		"PutVariable": {"guardar"}, "ConfirmVariable": {"guardar"}, "EmptyVariable": {"apagar", "o time"}, "GetVariable": {"apagar"}, "DeleteVariable": {"apagar"},
	} {
		for _, name := range slices.Sorted(slices.Values(broken)) {
			e.db.Fail(method)
			if err := calls[name](); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s sem %s: %v", name, method, err)
			}
			e.db.Fail()
			if name == "apagar" { // o valor já saiu do cofre; o registro volta a apontar um
				if err := e.vault.SetVariableValue(ctx, saved.Variable, secret); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// auditSeen anota se quem pediu ainda estava lá quando a auditoria foi gravada.
type auditSeen struct {
	variables.Sandboxes
	alive []bool
}

func (a *auditSeen) Audit(ctx context.Context, user cp.User, action, target, detail string) {
	a.alive = append(a.alive, ctx.Err() == nil)
	a.Sandboxes.Audit(ctx, user, action, target, detail)
}

// Quem fecha a aba logo depois de salvar ou remover não apaga o rastro.
func TestFecharAAbaNaoPerdeAAuditoria(t *testing.T) {
	e := setup(t)
	audit := &auditSeen{Sandboxes: e.Svc}
	vars := variables.New(e.db, e.vault, audit)
	closed, leave := context.WithCancel(ctx)
	leave()
	saved, err := vars.PutTeam(closed, e.Bia, "web", req("NPM_TOKEN", ""))
	if err == nil {
		err = vars.Delete(closed, e.Bia, "web", saved.ID)
	}
	if err != nil || !slices.Equal(audit.alive, []bool{true, true}) {
		t.Errorf("%v %v", err, audit.alive)
	}
}
