package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

// claudeState é o login do Claude Code como a pessoa o vê.
func claudeState(t *testing.T, e cptest.Env, user cp.User) cp.AgentLoginView {
	t.Helper()
	list, err := e.Svc.AgentLogins(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Items, func(v cp.AgentLoginView) bool { return v.Agent == "claude" })
	return list.Items[i]
}

// open pede uma sandbox e devolve como ela terminou.
func openSandbox(t *testing.T, e cptest.Env, user cp.User) cp.Sandbox {
	t.Helper()
	ctx := context.Background()
	sb, err := e.Svc.CreateSandbox(ctx, user, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	sb, err = e.Store.GetSandbox(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.Delete(ctx, user, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	return sb
}

func confirmLogin(t *testing.T, e cptest.Env, on bool) {
	t.Helper()
	org := cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{ConfirmLogin: &on}}}
	if err := e.Store.SetOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}
}

func TestTrocaDeContaEsperaAPessoa(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	to := &chat{}
	e.Svc.UseNotifier(to, "https://ra.example.com")
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginNone || got.SeenAt != nil || got.Hint == "" {
		t.Errorf("antes de qualquer sandbox: %+v", got)
	}
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Fatalf("sem login: %+v", sb)
	}

	// A primeira conta que se vê não pergunta: é também o que acontece ao atualizar a plataforma.
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Fatalf("primeira conta: %+v", sb)
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginKnown || got.Account != "org-a" {
		t.Errorf("primeira conta: %+v", got)
	}

	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	for range 2 { // insistir não passa, nem avisa de novo
		sb := openSandbox(t, e, e.Ana)
		if sb.State != cp.StateFailed || !strings.Contains(sb.LastError, "mudou de conta") || strings.Contains(sb.LastError, "org-") {
			t.Fatalf("a troca deveria parar, sem dizer as contas a quem vê a sandbox: %+v", sb)
		}
	}
	if len(e.Prov.Specs) != 2 {
		t.Errorf("nenhuma sandbox nova recebe o login: %d", len(e.Prov.Specs))
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginAsked || got.Previous != "org-a" || got.Account != "org-b" || got.AskedAt == nil {
		t.Errorf("a pergunta: %+v", got)
	}
	if sent := to.all(); len(sent) != 1 || !strings.HasPrefix(sent[0], e.Ana.ID+"|") || !strings.Contains(sent[0], "Foi você?") || strings.Contains(sent[0], "org-") {
		t.Errorf("um aviso só, ao dono: %q", sent)
	}
	if got := auditOf(t, e, "agent_login.changed"); len(got) != 1 || !strings.Contains(got[0].Detail, "agente=claude de=org-a para=org-b") {
		t.Errorf("auditoria da troca: %+v", got)
	}
	if sb := openSandbox(t, e, e.Bia); sb.State != cp.StateRunning {
		t.Errorf("a pergunta é só da Ana: %+v", sb)
	}

	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-c"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a resposta é sobre a conta que a pessoa viu: %v", err)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Bia, "claude", "org-b"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("ninguém responde por outra pessoa: %v", err)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-b"); err != nil {
		t.Fatal(err)
	}
	if got := auditOf(t, e, "agent_login.confirm"); len(got) != 1 || got[0].ActorID != e.Ana.ID || !strings.Contains(got[0].Detail, "para=org-b") {
		t.Errorf("auditoria da resposta: %+v", got)
	}
	// As duas são dela: alternar não pergunta de novo.
	for _, account := range []string{"org-b", "org-a", "org-b"} {
		e.Prov.SetLogin(e.Ana.ID, "claude", account)
		if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
			t.Errorf("%s: %+v", account, sb)
		}
	}
}

func TestNaoFuiEuApagaOLogin(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", ""); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("nada a apagar: %v", err)
	}
	for _, account := range []string{"org-a", "org-b"} {
		e.Prov.SetLogin(e.Ana.ID, "claude", account)
		openSandbox(t, e, e.Ana)
	}
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "org-a"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a conta guardada é outra: %v", err)
	}
	e.Prov.Fail["erase-login"] = errors.New("sem disco")
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "org-b"); err == nil || claudeState(t, e, e.Ana).State != cp.AgentLoginAsked {
		t.Errorf("sem apagar, a pergunta continua: %v", err)
	}
	delete(e.Prov.Fail, "erase-login")
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "org-b"); err != nil {
		t.Fatal(err)
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginNone || len(auditOf(t, e, "agent_login.erase")) != 1 {
		t.Errorf("depois de apagar: %+v", got)
	}
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Errorf("sem login, ela liga e a pessoa entra de novo: %+v", sb)
	}
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateFailed || claudeState(t, e, e.Ana).Previous != "org-a" {
		t.Errorf("a conta recusada continua perguntando: %+v", sb)
	}
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning || claudeState(t, e, e.Ana).State != cp.AgentLoginKnown {
		t.Errorf("a de sempre volta sem perguntar: %+v", sb)
	}
}

// Apagada a única conta conhecida, a próxima pergunta, seja de quem for.
func TestDepoisDeApagarAProximaContaPergunta(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	openSandbox(t, e, e.Ana)
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "org-a"); err != nil {
		t.Fatal(err)
	}
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Errorf("sem login, ela liga: %+v", sb)
	}
	for _, account := range []string{"org-b", "org-a"} {
		e.Prov.SetLogin(e.Ana.ID, "claude", account)
		sb, got := openSandbox(t, e, e.Ana), claudeState(t, e, e.Ana)
		if sb.State != cp.StateFailed || got.State != cp.AgentLoginAsked || !got.Fresh || got.Previous != "" || got.Account != account {
			t.Errorf("%s: %+v %+v", account, sb, got)
		}
	}
	if got := auditOf(t, e, "agent_login.changed"); len(got) != 2 || !strings.Contains(got[0].Detail, "de=nenhuma") {
		t.Errorf("auditoria: %+v", got)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-a"); err != nil {
		t.Fatal(err)
	}
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Errorf("depois da resposta: %+v", sb)
	}
}

// Entre a leitura e o clique, uma sandbox pode ter posto outro login no lugar.
func TestApagarNaoTiraOLoginDeOutraConta(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	for _, account := range []string{"org-a", "org-b"} {
		e.Prov.SetLogin(e.Ana.ID, "claude", account)
		openSandbox(t, e, e.Ana)
	}
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "org-b"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a pessoa quis apagar outra: %v", err)
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginKnown || got.Account != "org-a" || len(e.Prov.Logins[cp.LoginVolume(e.Ana.ID)]) != 1 {
		t.Errorf("a tela passa a dizer a de agora: %+v", got)
	}
	if len(auditOf(t, e, "agent_login.erase")) != 0 {
		t.Error("nada foi apagado")
	}
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	e.Prov.Fail["logins"] = errors.New("sem resposta")
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "org-a"); err == nil || errors.Is(err, cp.ErrConflict) {
		t.Errorf("sem ler a de agora: %v", err)
	}
}

// Um link no lugar do login não é uma conta que se aceite: só dá para apagar.
func TestOQueNaoEUmLoginNaoSeConfirma(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	odd := func() {
		e.Prov.SetLogin(e.Ana.ID, "claude", "")
		e.Prov.Logins[cp.LoginVolume(e.Ana.ID)][0].Odd = true
	}
	odd()
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateFailed || !claudeState(t, e, e.Ana).Odd {
		t.Errorf("nem na primeira vez: %+v", sb)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", ""); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "apagá-lo") {
		t.Errorf("confirmar: %v", err)
	}
	if err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", ""); err != nil {
		t.Fatal(err)
	}
	e.Prov.SetLogin(e.Ana.ID, "claude", "") // este é um login, que só não diz a conta
	openSandbox(t, e, e.Ana)
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", ""); err != nil {
		t.Fatal(err)
	}
	odd()
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateFailed {
		t.Errorf("aceitar o que não diz a conta não aceita um link: %+v", sb)
	}
}

// Uma versão do agente passa a dizer a pessoa, ou deixa de dizer: a conta é a mesma.
func TestAContaQueDizMaisNaoEOutra(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	for _, c := range []struct {
		account string
		want    cp.SandboxState
	}{
		{"org-a", cp.StateRunning}, {"org-a/ana", cp.StateRunning}, {"org-a", cp.StateRunning},
		{"org-a/bia", cp.StateFailed}, // a que não diz a pessoa não abre a porta a outra
		{"org-a/ana", cp.StateRunning}, {"org-b", cp.StateFailed},
	} {
		e.Prov.SetLogin(e.Ana.ID, "claude", c.account)
		if sb := openSandbox(t, e, e.Ana); sb.State != c.want {
			t.Errorf("%s: %+v", c.account, sb)
		}
	}
}

// A sandbox que pede a troca ainda está ligada na primeira conferência, e escolhe a hora.
func TestTrocaDeSandboxConfereDeNovoComAAnteriorParada(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	sb := cptest.RunningSandbox(t, e)
	e.Prov.Hook = func(call string) {
		if strings.HasPrefix(call, "stop ") {
			e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
		}
	}
	created := len(e.Prov.Specs)
	var r result
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, r.done); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	var changed *cp.LoginChangedError
	var refused *cp.MoveRefusedError
	if !errors.As(r.err, &changed) || errors.As(r.err, &refused) || len(e.Prov.Specs) != created {
		t.Errorf("a nova não pode receber o login trocado: %v", r.err)
	}
}

func TestLoginQueNaoDizDeQuemE(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Prov.SetLogin(e.Ana.ID, "claude", "")
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning || claudeState(t, e, e.Ana).State != cp.AgentLoginUnknown {
		t.Errorf("sem nada com que comparar, passa e a tela diz: %+v", sb)
	}
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	openSandbox(t, e, e.Ana)
	e.Prov.SetLogin(e.Ana.ID, "claude", "")
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateFailed {
		t.Errorf("deixar de dizer a conta também é uma troca: %+v", sb)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Errorf("aceita pela pessoa: %+v", sb)
	}
}

func TestRetomarEReservaTambemConferem(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	sb := cptest.RunningSandbox(t, e)
	warm, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", Pool: "trg-1", Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, warm.ID, cp.StateRunning)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")

	var changed *cp.LoginChangedError
	if got, err := e.Svc.ClaimWarm(ctx, e.Ana, "trg-1", warm.Blueprint, warm.ConnectionID, "", cp.VariableChoice{}); !errors.As(err, &changed) || got.ID != warm.ID {
		t.Errorf("a reserva que já estava ligada: %+v %v", got, err)
	}

	// Trocar de sandbox não derruba a que está ligada para nada.
	var r result
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, r.done); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if !errors.As(r.err, &changed) {
		t.Errorf("a troca de sandbox: %v", r.err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)

	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	if got := cptest.WaitState(t, e, sb.ID, cp.StateSuspended); !strings.Contains(got.LastError, "mudou de conta") {
		t.Errorf("continua suspensa, com o motivo: %+v", got)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	if got := cptest.WaitState(t, e, sb.ID, cp.StateRunning); got.LastError != "" {
		t.Errorf("depois da resposta: %+v", got)
	}
}

func TestSemConferirASandboxNaoLiga(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	e.Prov.Fail["logins"] = errors.New("sem resposta")
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateFailed || !strings.Contains(sb.LastError, "não deu para conferir") {
		t.Errorf("%+v", sb)
	}
	confirmLogin(t, e, false)
	if sb := openSandbox(t, e, e.Ana); sb.State != cp.StateRunning {
		t.Errorf("com a regra desligada, nem lê: %+v", sb)
	}
	if list, err := e.Svc.AgentLogins(context.Background(), e.Ana); err != nil || list.Confirm.Value || list.Confirm.Origin != cp.FromOrganization {
		t.Errorf("a tela diz que ninguém confere: %+v %v", list, err)
	}
}

// A organização desligou, e um time da pessoa ligou: a pergunta ainda vale para ela.
func TestPerguntaValePorUmTime(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	confirmLogin(t, e, false)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	team, err := e.Store.GetTeam(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	if list, err := e.Svc.AgentLogins(ctx, e.Ana); err != nil || list.Confirm.Value {
		t.Errorf("nem ela nem o time: %+v %v", list, err)
	}
	team.Policy.Sandbox.ConfirmLogin = new(true)
	if err := e.Store.UpdateTeam(ctx, team); err != nil {
		t.Fatal(err)
	}
	if list, err := e.Svc.AgentLogins(ctx, e.Ana); err != nil || !list.Confirm.Value || list.Confirm.Origin != cp.FromTeam {
		t.Errorf("o time liga: %+v %v", list, err)
	}
}

func TestQuemRespondePeloLogin(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	for _, agent := range []string{"opencode", "inventado"} {
		if err := errors.Join(e.Svc.ConfirmAgentLogin(ctx, e.Ana, agent, "")); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s não divide o login: %v", agent, err)
		}
	}
	list, err := e.Svc.AgentLogins(ctx, e.Ana)
	if i := slices.IndexFunc(list.Items, func(v cp.AgentLoginView) bool { return v.Agent == "opencode" }); err != nil || i < 0 || list.Items[i].State != cp.AgentLoginApart {
		t.Errorf("o OpenCode: %+v %v", list, err)
	}
	token := cp.User{ID: e.Ana.ID, Role: e.Ana.Role, Token: &cp.TokenUse{}}
	_, err = e.Svc.AgentLogins(ctx, token)
	for what, err := range map[string]error{
		"ver": err, "confirmar": e.Svc.ConfirmAgentLogin(ctx, token, "claude", ""), "apagar": e.Svc.EraseAgentLogin(ctx, token, "claude", ""),
	} {
		if !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s com um token de API: %v", what, err)
		}
	}
}

func TestFalhasDoBancoNosLogins(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	a.Prov.SetLogin(a.Ana.ID, "claude", "org-a")
	for _, method := range []string{"AgentLogins", "PutAgentLogin"} {
		db.Fail(method)
		sb, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
		if err := a.Svc.Delete(ctx, a.Ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
	}
	db.Fail("AgentLogins")
	_, listed := a.Svc.AgentLogins(ctx, a.Ana)
	for what, err := range map[string]error{
		"ver": listed, "confirmar": a.Svc.ConfirmAgentLogin(ctx, a.Ana, "claude", "x"), "apagar": a.Svc.EraseAgentLogin(ctx, a.Ana, "claude", "x"),
	} {
		if !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", what, err)
		}
	}
	db.Fail("Organization")
	if _, err := a.Svc.AgentLogins(ctx, a.Ana); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem saber a regra: %v", err)
	}
}

// Duas sandboxes que ligam juntas gravam a mesma leitura: nenhuma falha por isso.
func TestSandboxesQueLigamJuntas(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	var ids []string
	for range 2 {
		sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sb.ID)
	}
	for _, id := range ids {
		cptest.WaitState(t, e, id, cp.StateRunning)
	}
	if got := auditOf(t, e, "agent_login.first"); len(got) != 1 {
		t.Errorf("a primeira conta entra uma vez: %+v", got)
	}
}

// Um agente cadastrado que divide o login entre as sandboxes, sem adaptador que leia a
// conta, aparece como não conferido: a tela não pode dar a entender que ele é conferido.
func TestAgenteCadastradoQueDivideOLoginApareceSemConferencia(t *testing.T) {
	e := twins(t, "claude")
	list, err := e.Svc.AgentLogins(context.Background(), e.Ana)
	if err != nil {
		t.Fatal(err)
	}
	var unchecked []string
	for _, l := range list.Items {
		if l.State == cp.AgentLoginUnchecked {
			unchecked = append(unchecked, l.Name)
		}
	}
	if !slices.Equal(unchecked, []string{"Acme", "Acme (cópia)"}) {
		t.Fatalf("sem conferência: %v", unchecked)
	}
}

// Onde a plataforma não roda como root, o que o Docker da sandbox gravou não sai: a pessoa lê o
// que fazer, e a pergunta continua de pé.
func TestApagarOLoginDeOutroUsuarioDizOQueFazer(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Prov.SetLogin(e.Ana.ID, "claude", "")
	e.Prov.Logins[cp.LoginVolume(e.Ana.ID)][0].Odd = true
	openSandbox(t, e, e.Ana)
	e.Prov.Fail["erase-login"] = provider.ErrLoginNotOwned
	err := e.Svc.EraseAgentLogin(ctx, e.Ana, "claude", "")
	if !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "a pasta claude") || !strings.Contains(err.Error(), cp.LoginVolume(e.Ana.ID)) {
		t.Errorf("%v", err)
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginAsked {
		t.Errorf("nada foi apagado: %+v", got)
	}
}
