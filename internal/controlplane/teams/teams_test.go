package teams_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/policyfile"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
)

var ctx = context.Background()

func audited(t *testing.T, e cptest.Env) string {
	t.Helper()
	list, err := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 100, Asc: true})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, a := range list {
		out = append(out, a.Actor+" "+a.Action+" ("+a.Detail+")")
	}
	return strings.Join(out, "\n")
}

func TestVidaDeUmTime(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	web, err := s.Create(ctx, e.Admin, "  Time   Web ")
	if err != nil || web.Name != "Time Web" || !reflect.DeepEqual(web.Policy, cp.Unrestricted) {
		t.Fatalf("criar: %+v %v", web, err)
	}
	if _, err := s.Create(ctx, e.Admin, "time web"); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("nome repetido: %v", err)
	}
	if _, err := s.Add(ctx, e.Admin, web.ID, " ANA@x.com ", cp.TeamMaintainer); err != nil {
		t.Fatal(err)
	}
	e.Ana, _ = e.Store.GetUser(ctx, e.Ana.ID)

	// A maintainer cuida dos membros, mas não do time em si.
	bia, err := s.Add(ctx, e.Ana, web.ID, "bia@x.com", cp.TeamMember)
	if err != nil || bia.UserID != e.Bia.ID || bia.Name != "Bia" {
		t.Fatalf("convidar: %+v %v", bia, err)
	}
	if m, err := s.SetRole(ctx, e.Ana, web.ID, e.Bia.ID, cp.TeamMaintainer); err != nil || m.Role != cp.TeamMaintainer {
		t.Fatalf("mudar o papel: %+v %v", m, err)
	}
	if list, err := s.Members(ctx, e.Ana, web.ID); err != nil || len(list) != 2 {
		t.Fatalf("membros: %+v %v", list, err)
	}
	if err := s.Remove(ctx, e.Ana, web.ID, e.Bia.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, e.Ana, web.ID, "Outro", teams.PolicyChange{}, ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("maintainer mudando as regras do time: %v", err)
	}
	if got, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{NoWebhooks: new(true)}, ""); err != nil || got.Name != "Web" || !reflect.DeepEqual(got.Policy, cp.TeamPolicy{NoWebhooks: true}) {
		t.Fatalf("alterar: %+v %v", got, err)
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, e.Admin, web.ID); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Ops team.create (Time Web)",
		"Ops team.member_add (ana@x.com, maintainer)",
		"Ana team.member_add (bia@x.com, member)",
		"Ana team.member_role (bia@x.com, maintainer)",
		"Ana team.member_remove (bia@x.com)",
		"Ops team.update (Web: nome de Time Web para Web; maintainersEdit de true para false; noWebhooks de herdado para true)",
		"Ops organization.update (Acme: nome de Organização para Acme)",
		"Ops team.delete (Web)",
	}, "\n")
	if got := audited(t, e); got != want {
		t.Errorf("auditoria:\n%s\nesperado:\n%s", got, want)
	}
}

// Quem não conhece noWebhooks, como um script antigo, não reabre o que foi
// fechado; o que ele não diz de maintainersEdit fica no mais restrito.
func TestRegraAusenteNaoReabre(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	web, err := s.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		change teams.PolicyChange
		want   cp.TeamPolicy
	}{
		{teams.PolicyChange{MaintainersEdit: true, NoWebhooks: new(true)}, cp.TeamPolicy{MaintainersEdit: true, NoWebhooks: true}},
		{teams.PolicyChange{MaintainersEdit: true}, cp.TeamPolicy{MaintainersEdit: true, NoWebhooks: true}},
		{teams.PolicyChange{}, cp.TeamPolicy{NoWebhooks: true}},
		{teams.PolicyChange{NoWebhooks: new(false)}, cp.TeamPolicy{}},
	} {
		team, err := s.Update(ctx, e.Admin, web.ID, "Web", c.change, "")
		org, err2 := s.SetOrganization(ctx, e.Admin, "Acme", c.change, "")
		if err != nil || err2 != nil || !reflect.DeepEqual(team.Policy, c.want) || !reflect.DeepEqual(org.Policy, c.want) {
			t.Errorf("%+v: time %+v, organização %+v, %v %v", c.change, team.Policy, org.Policy, err, err2)
		}
	}
}

func TestQuemVeOsTimes(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&e.Bia: cp.TeamMember})
	for name, c := range map[string]struct {
		user cp.User
		want string
	}{"ana": {e.Ana, "web"}, "bia": {e.Bia, "dados"}, "admin": {e.Admin, "dados web"}} {
		list, err := s.List(ctx, c.user)
		got := []string{}
		for _, team := range list {
			got = append(got, team.ID)
		}
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%s vê %v (%v)", name, got, err)
		}
	}
}

func TestRecusasDosTimes(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	leo := e.Person(t, "leo", cp.RoleDev)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &leo: cp.TeamMaintainer})
	eva := e.Person(t, "eva", cp.RoleDev)
	if err := e.Store.SetUserAccess(ctx, eva.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{"g|gil", "h|gil"} {
		_, _ = e.Store.UpsertUser(ctx, cp.User{Subject: subject, Email: "gil@x.com", Name: "Gil", Role: cp.RoleDev})
	}
	fail := func(_ any, err error) error { return err }
	for name, c := range map[string]struct{ err, want error }{
		"dev cria time":               {fail(s.Create(ctx, e.Ana, "x")), cp.ErrForbidden},
		"dev muda a organização":      {fail(s.SetOrganization(ctx, e.Ana, "x", teams.PolicyChange{}, "")), cp.ErrForbidden},
		"time sem nome":               {fail(s.Create(ctx, e.Admin, " ")), cp.ErrInvalidInput},
		"nome comprido":               {fail(s.Create(ctx, e.Admin, strings.Repeat("a", 61))), cp.ErrInvalidInput},
		"organização sem nome":        {fail(s.SetOrganization(ctx, e.Admin, "", teams.PolicyChange{}, "")), cp.ErrInvalidInput},
		"limites na organização":      {fail(s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{Limits: &cp.TeamLimits{}}, "")), cp.ErrInvalidInput},
		"renomear para vazio":         {fail(s.Update(ctx, e.Admin, "web", "", teams.PolicyChange{}, "")), cp.ErrInvalidInput},
		"membro convida":              {fail(s.Add(ctx, e.Ana, "web", "bia@x.com", cp.TeamMember)), cp.ErrNotFound},
		"membro se promove":           {fail(s.SetRole(ctx, e.Ana, "web", e.Ana.ID, cp.TeamMaintainer)), cp.ErrNotFound},
		"membro tira outro":           {s.Remove(ctx, e.Ana, "web", leo.ID), cp.ErrNotFound},
		"de fora lista os membros":    {fail(s.Members(ctx, e.Bia, "web")), cp.ErrNotFound},
		"maintainer apaga o time":     {s.Delete(ctx, leo, "web"), cp.ErrNotFound},
		"time que não existe":         {fail(s.Add(ctx, e.Admin, "nao", "bia@x.com", cp.TeamMember)), cp.ErrNotFound},
		"papel que não existe":        {fail(s.Add(ctx, leo, "web", "bia@x.com", "dono")), cp.ErrInvalidInput},
		"mudar para papel inválido":   {fail(s.SetRole(ctx, leo, "web", e.Ana.ID, "dono")), cp.ErrInvalidInput},
		"e-mail desconhecido":         {fail(s.Add(ctx, leo, "web", "nao@x.com", cp.TeamMember)), cp.ErrInvalidInput},
		"e-mail vazio":                {fail(s.Add(ctx, leo, "web", "", cp.TeamMember)), cp.ErrInvalidInput},
		"pessoa bloqueada":            {fail(s.Add(ctx, leo, "web", "eva@x.com", cp.TeamMember)), cp.ErrInvalidInput},
		"duas contas com o e-mail":    {fail(s.Add(ctx, leo, "web", "gil@x.com", cp.TeamMember)), cp.ErrConflict},
		"quem já está":                {fail(s.Add(ctx, leo, "web", "ana@x.com", cp.TeamMaintainer)), cp.ErrConflict},
		"papel de quem não é do time": {fail(s.SetRole(ctx, leo, "web", e.Bia.ID, cp.TeamMember)), cp.ErrNotFound},
		"tirar quem não é do time":    {s.Remove(ctx, leo, "web", e.Bia.ID), cp.ErrNotFound},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v, esperado %v", name, c.err, c.want)
		}
	}
	if got := audited(t, e); got != "" {
		t.Errorf("o que foi recusado não vai para a auditoria como feito:\n%s", got)
	}
}

func TestLimitesDoTimeSoMudamSeVierem(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	web, err := s.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	hour := int64(3600)
	for _, limits := range []*cp.TeamLimits{{IdleSuspend: &hour}, nil} {
		if got, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{Limits: limits}, ""); err != nil || got.Policy.Limits.IdleSuspend == nil {
			t.Fatalf("limites do time: %+v %v", got, err)
		}
	}
	short := int64(1)
	if _, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{Limits: &cp.TeamLimits{IdleSuspend: &short}}, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("limite inválido: %v", err)
	}
	if got, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{Limits: &cp.TeamLimits{}}, ""); err != nil || got.Policy.Limits.IdleSuspend != nil {
		t.Fatalf("vazio volta a herdar: %+v %v", got, err)
	}
}

// As contas de time são ligadas na organização e recusadas no time; o pedido que
// não as conhece não muda nada, e tudo vai para a auditoria.
func TestQuemMudaAsContasDeTime(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	svc := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	on, off := true, false
	o, err := svc.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{TeamAccounts: &on, TeamAccountsAnyRepo: &on}, "")
	if err != nil || !o.Policy.TeamAccounts || !o.Policy.TeamAccountsAnyRepo {
		t.Fatalf("ligar: %+v %v", o, err)
	}
	if got := audited(t, e); !strings.Contains(got, "teamAccounts de herdado para true (afrouxou); teamAccountsAnyRepo de herdado para true (afrouxou)") {
		t.Errorf("auditoria: %s", got)
	}
	if o, err = svc.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{}, ""); err != nil || !o.Policy.TeamAccounts {
		t.Errorf("ausente, fica como está: %+v %v", o, err)
	}
	if o, err = svc.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{TeamAccountsAnyRepo: &off}, ""); err != nil || o.Policy.TeamAccountsAnyRepo {
		t.Errorf("desligar: %+v %v", o, err)
	}
	team, err := svc.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	if team, err = svc.Update(ctx, e.Admin, team.ID, "Web", teams.PolicyChange{NoTeamAccounts: &on}, ""); err != nil || !team.Policy.NoTeamAccounts {
		t.Errorf("recusar no time: %+v %v", team, err)
	}
	for name, err := range map[string]error{
		"o time não liga":          second(svc.Update(ctx, e.Admin, team.ID, "Web", teams.PolicyChange{TeamAccounts: &on}, "")),
		"nem libera todos":         second(svc.Update(ctx, e.Admin, team.ID, "Web", teams.PolicyChange{TeamAccountsAnyRepo: &on}, "")),
		"a organização não recusa": second(svc.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{NoTeamAccounts: &on}, "")),
	} {
		if !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Recusar tokens pessoais novos é só da organização, e a auditoria diz para que lado foi.
func TestQuemRecusaTokensPessoais(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	svc := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	on, off := true, false
	set := func(change teams.PolicyChange) cp.TeamPolicy {
		t.Helper()
		o, err := svc.SetOrganization(ctx, e.Admin, "Acme", change, "")
		if err != nil {
			t.Fatal(err)
		}
		return o.Policy
	}
	if !set(teams.PolicyChange{PersonalTokensOff: &on}).PersonalTokensOff || !set(teams.PolicyChange{}).PersonalTokensOff {
		t.Error("ligada, e ausente fica como está")
	}
	if got := audited(t, e); !strings.Contains(got, "personalTokensOff de herdado para true)") {
		t.Errorf("auditoria: %s", got)
	}
	if set(teams.PolicyChange{PersonalTokensOff: &off}).PersonalTokensOff {
		t.Error("deveria ter desligado")
	}
	if got := audited(t, e); !strings.Contains(got, "personalTokensOff de true para herdado (afrouxou)") {
		t.Errorf("auditoria: %s", got)
	}
	team, err := svc.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, e.Admin, team.ID, "Web", teams.PolicyChange{PersonalTokensOff: &on}, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("o time não decide pelas contas das pessoas: %v", err)
	}
	if _, err := svc.SetOrganization(ctx, e.Ana, "Acme", teams.PolicyChange{PersonalTokensOff: &on}, ""); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não administra: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// Compartilhar sessões é uma regra como as outras: ausente fica como está, vazia
// volta a herdar, e a mudança chega a quem precisa saber.
func TestRegraDeCompartilhar(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	told := 0
	s.AccessChanged = func(context.Context) { told++ }
	web, err := s.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	set := func(change teams.PolicyChange) cp.Sharing {
		t.Helper()
		got, err := s.Update(ctx, e.Admin, web.ID, "Web", change, "")
		if err != nil {
			t.Fatal(err)
		}
		return got.Policy.Sharing
	}
	off := cp.Sharing{Watch: new(false), MaxSeconds: new(int64(3600))}
	if got := set(teams.PolicyChange{Sharing: &off}); !reflect.DeepEqual(got, off) {
		t.Errorf("mudar: %+v", got)
	}
	if got := set(teams.PolicyChange{}); !reflect.DeepEqual(got, off) {
		t.Errorf("quem não conhece a regra a mudou: %+v", got)
	}
	if got := set(teams.PolicyChange{Sharing: &cp.Sharing{}}); !reflect.DeepEqual(got, cp.Sharing{}) {
		t.Errorf("voltar a herdar: %+v", got)
	}
	for _, seconds := range []int64{0, cp.MaxShareSeconds + 1} {
		if _, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{Sharing: &cp.Sharing{MaxSeconds: &seconds}}, ""); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("prazo de %d s: %v", seconds, err)
		}
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{Sharing: &off}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, e.Admin, web.ID, "ana@x.com", cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	before := told
	if err := errors.Join(s.Remove(ctx, e.Admin, web.ID, e.Ana.ID), s.Delete(ctx, e.Admin, web.ID)); err != nil {
		t.Fatal(err)
	}
	if before != 4 || told != 6 {
		t.Errorf("avisos: %d antes de tirar a pessoa, %d no fim", before, told)
	}
	if got := audited(t, e); !strings.Contains(got, "sharing.maxSeconds de 3600 para herdado (afrouxou)") {
		t.Errorf("auditoria: %s", got)
	}
}

// Quem guarda algo que acaba com a saída sabe dela antes, e só a encerra se ela
// aconteceu.
func TestSaidaDoTimeAvisaDepoisDeValer(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	s := teams.New(db, e.Svc, cptest.NoAccounts{})
	log := []string{}
	s.Leaving = func(_ context.Context, teamID, userID string) func(context.Context) {
		return func(context.Context) { log = append(log, teamID+"/"+userID) }
	}
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Admin: cp.TeamMaintainer})
	db.Fail("RemoveMember", "DeleteTeam")
	if s.Remove(ctx, e.Admin, "web", e.Ana.ID) == nil || s.Delete(ctx, e.Admin, "web") == nil || len(log) != 0 {
		t.Fatalf("avisou de uma saída que falhou: %v", log)
	}
	db.Fail()
	if err := errors.Join(s.Remove(ctx, e.Admin, "web", e.Ana.ID), s.Delete(ctx, e.Admin, "web")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"web/" + e.Ana.ID, "web/"}; !slices.Equal(log, want) {
		t.Errorf("avisos: %v", log)
	}
}

// held anota os pedidos de aviso e quando cada um foi cumprido.
type held struct {
	teams.Sandboxes
	got []string
}

func (h *held) TeamVariablesHeld(_ context.Context, teamID, userID string) func() {
	what := strings.TrimSpace(teamID + " " + userID)
	h.got = append(h.got, "antes "+what)
	return func() { h.got = append(h.got, "depois "+what) }
}

func (h *held) RefreshTaskVariables(teamID string) { h.got = append(h.got, "tarefas "+teamID) }

// dropper é um dono de segredos; fail o faz falhar antes de apagar o time.
type dropper struct {
	name string
	log  *[]string
	fail error
}

func (d dropper) DropTeam(_ context.Context, _ string, then func() error) error {
	*d.log = append(*d.log, d.name)
	if d.fail != nil {
		return d.fail
	}
	return then()
}

func TestQuemPerdeAsVariaveisDoTimeFicaSabendo(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	h := &held{Sandboxes: e.Svc}
	var dropped []string
	accounts, vars := dropper{name: "contas", log: &dropped}, dropper{name: "variáveis", log: &dropped, fail: cp.ErrSecretsUnavailable}
	s := teams.New(e.Store, h, accounts, vars)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	told := func(do func() error) string {
		t.Helper()
		h.got = nil
		if err := do(); err != nil {
			t.Fatal(err)
		}
		return strings.Join(h.got, ", ")
	}
	off := func(v bool) teams.PolicyChange {
		return teams.PolicyChange{Sandbox: &cp.SandboxRules{TeamVariables: &v}}
	}
	for name, c := range map[string]struct {
		do   func() error
		want string
	}{
		"nome": {func() error { _, err := s.Update(ctx, e.Admin, "web", "Web", teams.PolicyChange{}, ""); return err }, ""},
		"sair": {func() error { return s.Remove(ctx, e.Admin, "web", e.Bia.ID) }, "antes web " + e.Bia.ID + ", depois web " + e.Bia.ID},
	} {
		if got := told(c.do); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	for _, v := range []bool{false, true} { // desligar e religar
		if got := told(func() error { _, err := s.Update(ctx, e.Admin, "web", "Web", off(v), ""); return err }); got != "antes web, depois web" {
			t.Errorf("regra do time em %v: %q", v, got)
		}
		if got := told(func() error { _, err := s.SetOrganization(ctx, e.Admin, "Acme", off(v), ""); return err }); got != "antes , depois " {
			t.Errorf("regra da organização em %v: %q", v, got)
		}
	}

	// Um perfil ou arquivo aplicado troca a regra pelo mesmo caminho.
	for _, profile := range []string{policyfile.Restricted, policyfile.Standard, policyfile.Standard} {
		from := teams.PolicySource{Profile: profile}
		seen, err := s.ComparePolicy(ctx, e.Admin, from)
		if err != nil {
			t.Fatal(err)
		}
		want := "antes , depois , tarefas "
		if len(seen.Changes) == 0 {
			want = ""
		}
		if got := told(func() error { _, err := s.ApplyPolicy(ctx, e.Admin, from, seen.Revision); return err }); got != want {
			t.Errorf("perfil %s: %q, esperado %q", profile, got, want)
		}
	}

	tasks := teams.PolicyChange{Sandbox: &cp.SandboxRules{TaskVariables: new(false)}}
	if got := told(func() error { _, err := s.Update(ctx, e.Admin, "web", "Web", tasks, ""); return err }); got != "tarefas web" {
		t.Errorf("a regra das tarefas do time: %q", got)
	}
	if got := told(func() error { _, err := s.SetOrganization(ctx, e.Admin, "Acme", tasks, ""); return err }); got != "tarefas " {
		t.Errorf("a regra das tarefas da organização: %q", got)
	}

	// Sem apagar todos os segredos, o time fica, e as sandboxes conferem o que sobrou.
	h.got = nil
	if err := s.Delete(ctx, e.Admin, "web"); !errors.Is(err, cp.ErrSecretsUnavailable) || strings.Join(h.got, ", ") != "antes web, depois web" {
		t.Errorf("%v %q", err, h.got)
	}
	if _, err := e.Store.GetTeam(ctx, "web"); err != nil {
		t.Errorf("o time: %v", err)
	}
	vars.fail, dropped = nil, nil
	s = teams.New(e.Store, h, accounts, vars)
	if got := told(func() error { return s.Delete(ctx, e.Admin, "web") }); got != "antes web, depois web" || len(dropped) != 2 {
		t.Errorf("apagar: %q %v", got, dropped)
	}
}
