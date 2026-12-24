package automation_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

func (e reviewing) fail(method string, err error) {
	e.set(func(f *cptest.FakeReviews) { f.Fails = map[string]error{method: err} })
}

func (e reviewing) close(action string) string { return e.hook(`"action":"` + action + `"`) }

// O evento atrasado de uma ponta antiga não faz a atual ser revisada de novo.
func TestEventoForaDeOrdemNaoRepeteARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.head("c2222222bbbb")
	e.push("c2222222bbbb")
	e.submit("um")
	e.push("c1111111aaaa")
	for range 5 { // pode ser o servidor que está atrasado
		e.state(cp.ReviewWaiting, "ainda não mostra")
		e.round()
	}
	if r := e.state(cp.ReviewDone, ""); r.Head != "c2222222bbbb" || r.Reviewed != "c2222222bbbb" {
		t.Fatalf("%+v", r)
	}
	e.push("c2222222bbbb")
	e.state(cp.ReviewDone, "")
	if len(e.Sessions.Created) != 1 {
		t.Errorf("revisões: %d", len(e.Sessions.Created))
	}
}

func TestFalhaNaoApagaOsComentariosDoResumo(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.set(func(f *cptest.FakeReviews) { f.Blocks = true })
	e.open("c1111111aaaa")
	e.submit("um", finding(2, "senha exposta"))
	e.head("c2222222bbbb")
	e.set(func(f *cptest.FakeReviews) { f.Files = []scm.FileDiff{{Path: "x.png"}} })
	e.push("c2222222bbbb")
	e.state(cp.ReviewFailed, "não acrescenta")
	notes, _ := e.Commenter.Posted()
	if len(notes) != 1 || !strings.Contains(notes[0], "senha exposta") || !strings.Contains(notes[0], "c1111111") || strings.Contains(notes[0], "nas linhas") {
		t.Errorf("%q", notes)
	}
}

func TestFalhaCitaAsLinhasQuandoHaComentarioNelas(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	e.submit("um", finding(2, "senha exposta"))
	e.head("c2222222bbbb")
	e.set(func(f *cptest.FakeReviews) { f.Files = []scm.FileDiff{{Path: "x.png"}} })
	e.push("c2222222bbbb")
	if notes, _ := e.Commenter.Posted(); !strings.Contains(notes[0], "estão nas linhas") || strings.Contains(notes[0], "senha exposta") {
		t.Errorf("%q", notes)
	}
}

// A conta nova não edita o que a antiga publicou: publica de novo, com o mesmo conteúdo.
func TestTrocarAContaEsqueceOsComentariosDaOutra(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	e.submit("um", finding(2, "senha"))
	e.put(func(r *cp.Review) {
		if r.Account == "" || r.Account == "/" {
			t.Fatalf("a conta não foi guardada: %q", r.Account)
		}
		r.Account = "outra/robo"
	})
	e.head("c2222222bbbb")
	e.push("c2222222bbbb")
	if c, err := e.Auto.ReadChange(context.Background(), e.review().SandboxID, "", 0); err != nil || len(c.Previous) != 1 {
		t.Fatalf("o agente ainda vê os anteriores: %+v %v", c, err)
	}
	e.submit("dois", finding(2, "senha de novo"))
	e.state(cp.ReviewDone, "")
	notes, lines := e.Commenter.Posted()
	if len(notes) != 2 || !strings.Contains(notes[0], "um") || len(lines) != 2 || strings.Contains(lines[0].Text, "de novo") || !strings.Contains(lines[1].Text, "de novo") {
		t.Errorf("%q %+v", notes, lines)
	}
}

func TestMRFechadoInterrompeARevisao(t *testing.T) {
	for _, action := range []string{"close", "merge"} {
		t.Run(action, func(t *testing.T) {
			e := setupReview(t, cp.TriggerReview{})
			e.open("c1111111aaaa")
			sandbox := e.review().SandboxID
			if out := e.close(action); !strings.Contains(out, "a revisão dela parou") {
				t.Error(out)
			}
			e.state(cp.ReviewFailed, "fechada ou mesclada")
			if err := e.Auto.SubmitReview(context.Background(), sandbox, cp.ReviewResult{Summary: "tarde"}); err == nil {
				t.Error("fechada, nada é aceito")
			}
			if notes, lines := e.Commenter.Posted(); len(notes)+len(lines) != 0 || len(e.reviewers()) != 0 {
				t.Errorf("%q %v", notes, lines)
			}
			if out := e.close(action); strings.Contains(out, "parou") {
				t.Errorf("não havia o que parar: %s", out)
			}
			// Reaberta, a mesma ponta é revisada.
			e.open("c1111111aaaa")
			e.state(cp.ReviewRunning, "")
		})
	}
}

// Sem o evento, a conferência antes de publicar pega o MR fechado.
func TestMRFechadoNaoRecebeARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.set(func(f *cptest.FakeReviews) { f.Change.Open = false })
	e.submit("resumo", finding(2, "senha"))
	e.state(cp.ReviewFailed, "fechada")
	if notes, lines := e.Commenter.Posted(); len(notes)+len(lines) != 0 {
		t.Errorf("%q %v", notes, lines)
	}
}

func TestRascunhoDeNovoNaoPerdeARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.set(func(f *cptest.FakeReviews) { f.Change.Draft = true })
	e.open("c1111111aaaa")
	e.state(cp.ReviewFailed, "rascunho")
	e.set(func(f *cptest.FakeReviews) { f.Change.Draft = false })
	e.open("c1111111aaaa")
	e.state(cp.ReviewRunning, "")
}

func TestPedidoComOServidorForaNaoSePerde(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.fail("GetChange", errors.New("fora do ar"))
	if out := e.comment("ana", "/agent revisar"); !strings.HasPrefix(out, "ok") {
		t.Fatal(out)
	}
	if r := e.state(cp.ReviewWaiting, "fora do ar"); r.RequestedBy != "ana" {
		t.Errorf("%+v", r)
	}
	e.set(func(f *cptest.FakeReviews) { f.Fails = nil })
	e.round()
	if r := e.state(cp.ReviewRunning, ""); r.Head != "c1111111aaaa" {
		t.Errorf("%+v", r)
	}
}

// Num fork, o pedido de quem não administra não derruba o de quem administra.
func TestPedidosDeDuasPessoasNumFork(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	on := true
	if err := e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Review: cp.ReviewRules{ForkLogin: &on}}}); err != nil {
		t.Fatal(err)
	}
	e.set(func(f *cptest.FakeReviews) {
		f.Change.Fork, f.Maintainers = true, []string{"ana"}
		f.Fails = map[string]error{"GetChange": errors.New("fora do ar")}
	})
	e.comment("ana", "/agent revisar")
	e.put(func(r *cp.Review) { r.RequestedBy = "bia" }) // quem pediu primeiro não administra
	e.comment("ana", "/agent revisar")
	if r := e.review(); r.RequestedBy != "bia" || r.NextBy != "ana" {
		t.Fatalf("%+v", r)
	}
	e.set(func(f *cptest.FakeReviews) { f.Fails = nil })
	e.round()
	e.state(cp.ReviewRunning, "")
}

func TestPushNaoApagaOPedidoQueEspera(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	e.comment("ana", "/agent revisar")
	e.push("c2222222bbbb")
	if r := e.review(); r.Next != "c2222222bbbb" || r.NextBy != "ana" {
		t.Fatalf("%+v", r)
	}
	e.head("c2222222bbbb")
	e.submit("um")
	if r := e.state(cp.ReviewRunning, ""); r.RequestedBy != "ana" || r.Head != "c2222222bbbb" {
		t.Errorf("%+v", r)
	}
}

func TestEsperaCresceERespeitaOServidor(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.Auto.ReviewRetry = time.Minute
	e.fail("GetChange", errors.New("fora do ar"))
	e.open("c1111111aaaa")
	for i, want := range []time.Duration{time.Minute, 4 * time.Minute, 16 * time.Minute, time.Hour} {
		r := e.state(cp.ReviewWaiting, "fora do ar")
		if wait := time.Until(*r.RetryAt); r.Tries != i+1 || wait > want || wait < want-5*time.Second {
			t.Errorf("tentativa %d: espera de %s, esperava %s", r.Tries, wait, want)
		}
		e.round() // antes da hora, nada acontece
		if again := e.review(); again.Tries != r.Tries {
			t.Fatal("tentou antes da hora")
		}
		e.put(func(r *cp.Review) { r.RetryAt = new(time.Now().Add(-time.Second)) })
		e.round()
	}
	e.state(cp.ReviewFailed, "fora do ar")
	if notes, _ := e.Commenter.Posted(); len(notes) != 1 || !strings.Contains(notes[0], "não foi possível ler") || strings.Contains(notes[0], "fora do ar") {
		t.Errorf("ao desistir, o MR fica sabendo: %q", notes)
	}

	e = setupReview(t, cp.TriggerReview{})
	asked := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	e.fail("GetChange", &scm.HTTPError{Server: "x", Status: 429, Retry: asked})
	e.open("c1111111aaaa")
	if r := e.state(cp.ReviewWaiting, "429"); !r.RetryAt.Equal(asked) {
		t.Errorf("a hora que o servidor pediu: %v", r.RetryAt)
	}
}

func TestDiffAindaCalculadoNaoContaComoFalha(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.fail("GetChange", scm.ErrChangeNotReady)
	e.open("c1111111aaaa")
	for range 8 {
		e.round()
	}
	if r := e.state(cp.ReviewWaiting, "não calculou"); r.Tries != 0 || r.Unready != 9 {
		t.Errorf("%d tentativas, %d esperas", r.Tries, r.Unready)
	}
	e.put(func(r *cp.Review) { r.Unready = 60 }) // mas não para sempre
	e.round()
	e.state(cp.ReviewFailed, "não calculou")
}

func TestPublicacaoQueDesisteAvisaNoMR(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.fail("PutLineComment", errors.New("fora do ar"))
	e.submit("resumo", finding(2, "senha"))
	for range 4 {
		e.round()
	}
	e.state(cp.ReviewFailed, "não foi publicada")
	if notes, _ := e.Commenter.Posted(); len(notes) != 1 || !strings.Contains(notes[0], "não puderam ser publicados") {
		t.Errorf("%q", notes)
	}
}

// slowCount demora a responder quantas revisões começaram: quem contar sem travar decide
// com um número velho.
type slowCount struct{ cp.Store }

func (s slowCount) TriggerReviews(ctx context.Context, id string, since time.Time, limit int) ([]cp.Review, error) {
	list, err := s.Store.TriggerReviews(ctx, id, since, limit)
	time.Sleep(50 * time.Millisecond)
	return list, err
}

// Três MRs que chegam juntos, com o limite em dois: um espera.
func TestLimitePorHoraValeParaAsQueComecamJuntas(t *testing.T) {
	e, ctx := setupReview(t, cp.TriggerReview{}), context.Background()
	limits, _ := e.Svc.Limits(ctx)
	limits.EventsPerHour, limits.RunningPerUser = 2, 0
	if err := e.Store.SetLimits(ctx, &limits); err != nil {
		t.Fatal(err)
	}
	e.BuildAuto(slowCount{e.Store}, cptest.Accounts{Username: "ana"})
	for iid := range 3 {
		if _, err := e.Store.PutReview(ctx, cp.Review{ID: fmt.Sprint("rev-", iid), Repo: "gitlab.com/grupo/api", IID: iid + 1, TriggerID: e.tr.ID, State: cp.ReviewWaiting, Head: "c1111111aaaa"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Auto.Reviews(ctx); err != nil {
		t.Fatal(err)
	}
	e.wait()
	if n := len(e.reviewers()); n != 2 {
		t.Errorf("começaram %d", n)
	}
}

// Com uma vaga só, o revisor nunca roda: a tela diz por quê, e o servidor não é relido.
func TestVagaContadaComoNaCriacao(t *testing.T) {
	e, ctx := setupReview(t, cp.TriggerReview{}), context.Background()
	limits, _ := e.Svc.Limits(ctx)
	limits.RunningPerUser = 1
	if err := e.Store.SetLimits(ctx, &limits); err != nil {
		t.Fatal(err)
	}
	e.fail("GetChange", errors.New("não deveria ler a mudança"))
	e.open("c1111111aaaa")
	e.round()
	e.state(cp.ReviewWaiting, "o limite é de uma sandbox ligada")

	// Com duas e uma ligada, falta a de folga.
	limits.RunningPerUser = 2
	if err := e.Store.SetLimits(ctx, &limits); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.round()
	e.state(cp.ReviewWaiting, "esperando uma vaga")
}

func TestResumoCabeNoServidor(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	most := int64(100)
	if err := e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Review: cp.ReviewRules{MaxComments: &most}}}); err != nil {
		t.Fatal(err)
	}
	e.set(func(f *cptest.FakeReviews) { f.Blocks = true })
	e.open("c1111111aaaa")
	findings := make([]cp.Finding, 100)
	for i := range findings {
		findings[i] = finding(2, fmt.Sprintf("%d %s", i, strings.Repeat("@", 1900)))
		findings[i].Severity = cp.FindingLow
	}
	findings[99].Severity = cp.FindingCritical
	e.submit(strings.Repeat("@", 4000), findings...)
	e.state(cp.ReviewDone, "")
	notes, _ := e.Commenter.Posted()
	if len(notes[0]) > 65_536 || !strings.Contains(notes[0], "não couberam") || !strings.Contains(notes[0], "**Crítica**") || !strings.Contains(notes[0], "não aprova") {
		t.Errorf("%d bytes", len(notes[0]))
	}
}

// Exigir conversas resolvidas depois da primeira revisão não deixa as dela no caminho.
func TestRegraLigadaDepoisLevaAsConversasAoResumo(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	e.submit("um", finding(2, "senha"), finding(3, "número"))
	e.set(func(f *cptest.FakeReviews) { f.Blocks = true })
	e.head("c2222222bbbb")
	e.push("c2222222bbbb")
	e.submit("dois", finding(2, "senha ainda"))
	notes, lines := e.Commenter.Posted()
	if len(lines) != 2 || !lines[0].Settled || !lines[1].Settled || !strings.Contains(lines[0].Text, "Agora no resumo") || !strings.Contains(notes[0], "senha ainda") {
		t.Errorf("%q %+v", notes, lines)
	}
}

func TestReferenciasNaoAvisamOutrasIssues(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.submit("Ver #12 e acme/api#3", finding(2, "Igual a !45"))
	notes, lines := e.Commenter.Posted()
	if strings.Contains(notes[0], "#12") || strings.Contains(notes[0], "#3") || strings.Contains(lines[0].Text, "!45") {
		t.Errorf("%q %q", notes, lines[0].Text)
	}
}

func TestChaveDoAgenteNaoSaiNoComentario(t *testing.T) {
	const key = "sk-chave-do-modelo-1234"
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{Vars: map[string]string{"MODEL_KEY": key}, GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "glpat"}})
	ctx := context.Background()
	if _, err := a.Svc.SaveAgent(ctx, a.Admin, cp.Agent{ID: "robo", Name: "Robô", Args: []string{"robo"}, Prompt: cp.PromptArgument, Env: []string{"MODEL_KEY"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.SetAgents(ctx, a.Admin, &cp.AgentSettings{Enabled: []string{"claude", "robo"}, Default: "robo"}); err != nil {
		t.Fatal(err)
	}
	e := reviewing{AutoEnv: a, t: t}
	e.tr, e.secret = cptest.NewTrigger(t, a)
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, e.tr.ID, automation.TriggerPatch{Agent: new("robo"), Review: &cp.TriggerReview{}}); err != nil {
		t.Fatal(err)
	}
	e.head("c1111111aaaa")
	e.open("c1111111aaaa")
	id := e.state(cp.ReviewRunning, "").SandboxID
	b64 := base64.StdEncoding.EncodeToString([]byte("a chave é " + key + ", guarde"))
	for name, result := range map[string]cp.ReviewResult{
		"como é":             {Summary: "x " + key},
		"em base64":          {Summary: b64},
		"em linhas":          {Summary: b64[:15] + "\n" + b64[15:]},
		"num comentário":     {Summary: "x", Findings: []cp.Finding{finding(2, key)}},
		"entre os dois":      {Summary: key[:9], Findings: []cp.Finding{finding(2, key[9:])}},
		"base64 de endereço": {Summary: base64.URLEncoding.EncodeToString([]byte("??" + key))},
	} {
		if err := e.Auto.SubmitReview(ctx, id, result); !errors.Is(err, cp.ErrInvalidInput) || strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.submit("tudo certo")
	e.state(cp.ReviewDone, "")
}
