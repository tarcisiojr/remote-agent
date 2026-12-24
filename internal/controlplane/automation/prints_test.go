package automation_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

// printing é a tarefa da issue 7, com o MR 9 aberto e dois prints da sessão dela.
type printing struct {
	cptest.AutoEnv
	t    *testing.T
	db   *storetest.Faulty
	tr   cp.Trigger
	task cp.Task
}

func (p *printing) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

// allow muda a regra da organização.
func (p *printing) allow(rules cp.SandboxRules) {
	p.t.Helper()
	p.must(p.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: rules}}))
}

func setupPrinting(t *testing.T, prints *cp.TriggerPrints) *printing {
	t.Helper()
	ctx := context.Background()
	accounts := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok"}}
	p := &printing{AutoEnv: cptest.SetupAuto(t, cptest.Accounts{Username: "ana"}), t: t}
	p.db = storetest.NewFaulty(p.Store)
	p.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5, SCM: cptest.SCM(p.Commenter)}, p.db, p.Prov, cptest.LiveAll{Store: p.Store}, accounts)
	p.Connect(t, accounts)
	p.BuildAuto(p.db, cptest.Accounts{Username: "ana"})
	p.allow(cp.SandboxRules{PublishPrints: new(true)})
	if prints != nil && prints.Audience == "" {
		prints.Audience = scm.AudienceProject
	}
	var err error
	p.tr, _, err = p.Auto.CreateTrigger(ctx, p.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", Prints: prints})
	p.must(err)
	_, err = p.Auto.StartIssueTask(ctx, p.tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"})
	p.must(err)
	p.Auto.Wait()
	p.Svc.Wait()
	p.task, err = p.Store.FindTaskByIssue(ctx, p.tr.ID, 7)
	p.must(err)
	var shot bytes.Buffer
	p.must(png.Encode(&shot, image.NewGray(image.Rect(0, 0, 4, 3))))
	for id, session := range map[string]string{"p1": p.task.Session, "p2": p.task.Session, "outra": "outra", "sem-sessao": ""} {
		p.must(p.Store.AddPrint(ctx, cp.Print{ID: id, SandboxID: p.task.SandboxID, Session: session, MediaType: "image/png", CreatedAt: time.Now()}, shot.Bytes(), nil, 9))
	}
	p.branch(p.task.Branch)
	return p
}

func (p *printing) branch(name string) {
	p.Commenter.Set(func(f *cptest.FakeReviews) {
		f.Change = scm.Change{IID: 9, Open: true, SourceBranch: name, URL: "https://gitlab.com/grupo/api/-/merge_requests/9"}
	})
}

func (p *printing) publish(print string) (cp.PrintPost, error) {
	return p.Auto.PublishPrint(context.Background(), p.task.SandboxID, p.task.Session, print, "A tela nova")
}

func TestAgentePublicaPrintNoMRDaTarefa(t *testing.T) {
	ctx := context.Background()
	p := setupPrinting(t, &cp.TriggerPrints{Max: 1})
	if !p.Auto.PublishesPrints(ctx, p.task.SandboxID) || p.Auto.PublishesPrints(ctx, "sbx-nada") {
		t.Error("a ferramenta só existe nas tarefas de um gatilho que a liga")
	}
	post, err := p.publish("p1")
	if err != nil || !post.ByAgent || post.Ref != "!9" {
		t.Fatalf("publicar: %+v %v", post, err)
	}
	notes, _ := p.Commenter.Posted()
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "![A tela nova](/uploads/") || !strings.Contains(notes[0], "Agente: Claude Code (autônomo), acionado por uma issue") {
		t.Errorf("o comentário diz que foi o agente: %q", notes)
	}
	list, err := p.Store.PageAudit(ctx, cp.PageQuery{Limit: 5, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{"print.publish"}}}})
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Detail, "pelo agente") || !strings.Contains(list[0].Detail, "merge_requests/9") {
		t.Errorf("auditoria: %+v %v", list, err)
	}
	if _, err := p.publish("p2"); !errors.Is(err, cp.ErrPrintPostLimit) {
		t.Errorf("acima do limite do gatilho: %v", err)
	}
}

func TestAgenteNaoPublicaForaDoQueOGatilhoDeixa(t *testing.T) {
	var refused *cp.BrowserError
	for name, c := range map[string]struct {
		change func(p *printing)
		print  string
		want   string
	}{
		"de outra sessão":        {func(*printing) {}, "outra", "não há um print desta sessão"},
		"de sessão nenhuma":      {func(*printing) {}, "sem-sessao", "não há um print desta sessão"},
		"inventado":              {func(*printing) {}, "nada", "não há um print desta sessão"},
		"o MR é de outro branch": {func(p *printing) { p.branch("main") }, "p1", "ainda não tem um MR aberto"},
		"a organização fechou":   {func(p *printing) { p.allow(cp.SandboxRules{PublishPrints: new(false)}) }, "p1", "não deixa o agente publicar"},
		"de fábrica":             {func(p *printing) { p.allow(cp.SandboxRules{}) }, "p1", "não deixa o agente publicar"},
		"sem o navegador":        {func(p *printing) { p.allow(cp.SandboxRules{PublishPrints: new(true), Browser: new(false)}) }, "p1", "não deixa o agente publicar"},
		"o gatilho desligou": {func(p *printing) {
			_, err := p.Auto.UpdateTrigger(context.Background(), p.Ana, p.tr.ID, automation.TriggerPatch{PrintsOff: true})
			p.must(err)
		}, "p1", "o gatilho desta tarefa não deixa"},
	} {
		t.Run(name, func(t *testing.T) {
			p := setupPrinting(t, &cp.TriggerPrints{})
			c.change(p)
			if _, err := p.publish(c.print); !errors.As(err, &refused) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("erro: %v", err)
			}
			p.Commenter.SetImages(func(f *cptest.FakeImages) {
				if len(f.Sent) != 0 {
					t.Error("a imagem saiu")
				}
			})
		})
	}

	p := setupPrinting(t, nil)
	if p.Auto.PublishesPrints(context.Background(), p.task.SandboxID) {
		t.Error("desligado de fábrica")
	}
	if _, err := p.Auto.PublishPrint(context.Background(), "sbx-nada", "s1", "p1", ""); !errors.As(err, &refused) {
		t.Errorf("sem tarefa: %v", err)
	}
	p = setupPrinting(t, &cp.TriggerPrints{})
	for _, method := range []string{"GetTrigger", "PrintImage", "ListTasks", "Organization"} {
		p.db.Fail(method)
		if _, err := p.publish("p1"); err == nil {
			t.Errorf("%s falhou, e o print saiu", method)
		}
	}
	p.db.Fail("GetSandbox")
	if p.Auto.PublishesPrints(context.Background(), p.task.SandboxID) {
		t.Error("sem saber a regra, a ferramenta não aparece")
	}
}

func TestOpcaoDePrintsNoGatilho(t *testing.T) {
	ctx := context.Background()
	p := setupPrinting(t, &cp.TriggerPrints{})
	if p.tr.Prints == nil || p.tr.Prints.Max != cp.DefaultPrintPosts {
		t.Errorf("o limite padrão: %+v", p.tr.Prints)
	}
	patch := func(id string, change automation.TriggerPatch) error {
		_, err := p.Auto.UpdateTrigger(ctx, p.Ana, id, change)
		return err
	}
	p.must(patch(p.tr.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{Max: 5, Audience: scm.AudienceProject}}))
	if got, _ := p.Store.GetTrigger(ctx, p.tr.ID); got.Prints == nil || got.Prints.Max != 5 {
		t.Errorf("mudado: %+v", got.Prints)
	}
	schedule := cptest.NewSchedule(t, p.AutoEnv)
	for name, err := range map[string]error{
		"liga e desliga":    patch(p.tr.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{}, PrintsOff: true}),
		"acima do máximo":   patch(p.tr.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{Max: cp.MaxPrintPosts + 1, Audience: scm.AudienceProject}}),
		"sem dizer quem vê": patch(p.tr.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{}}),
		"num agendamento":   patch(schedule.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{}}),
	} {
		if !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	create := func(repo string) error {
		_, _, err := p.Auto.CreateTrigger(ctx, p.Ana, automation.CreateTriggerRequest{RepoURL: repo, Blueprint: "linux-claude", Prints: &cp.TriggerPrints{}})
		return err
	}
	if err := create("https://github.com/acme/loja"); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "não tem uma API documentada") {
		t.Errorf("no GitHub: %v", err)
	}
	p.allow(cp.SandboxRules{})
	if err := create("https://gitlab.com/grupo/outro"); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("com a regra fechada: %v", err)
	}
	p.must(patch(p.tr.ID, automation.TriggerPatch{PrintsOff: true})) // desligar sempre pode
	p.db.Fail("SetTriggerPrints")
	if err := patch(p.tr.ID, automation.TriggerPatch{PrintsOff: true}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora do ar: %v", err)
	}
}

// Quem liga lê quem verá as imagens. Se o projeto fica mais aberto, nada sai, a opção se
// desliga e o dono é avisado; se fica mais fechado, segue.
func TestProjetoQueFicaMaisAberto(t *testing.T) {
	ctx := context.Background()
	open := func(p *printing, a scm.Audience) {
		p.Commenter.SetImages(func(f *cptest.FakeImages) { f.Audience = a })
	}
	p := setupPrinting(t, &cp.TriggerPrints{})
	if got, err := p.Auto.TriggerPrintAudience(ctx, p.Ana, p.tr.ID); err != nil || got.Audience != scm.AudienceProject {
		t.Errorf("quem vê hoje: %+v %v", got, err)
	}
	if _, err := p.Auto.TriggerPrintAudience(ctx, p.Bia, p.tr.ID); err == nil {
		t.Error("só quem muda o gatilho pergunta")
	}
	if got, err := p.Auto.NewPrintAudience(ctx, p.Ana, p.tr.RepoURL, "", ""); err != nil || got.Audience != scm.AudienceProject {
		t.Errorf("antes de criar: %+v %v", got, err)
	}
	for _, repo := range []string{"", "ftp://x", "https://github.com/acme/loja"} {
		if _, err := p.Auto.NewPrintAudience(ctx, p.Ana, repo, "", ""); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%q: %v", repo, err)
		}
	}
	if _, err := p.Auto.NewPrintAudience(ctx, p.Ana, p.tr.RepoURL, "time-alheio", ""); err == nil {
		t.Error("num time de que a pessoa não é")
	}
	if _, err := p.Auto.TriggerPrintAudience(ctx, p.Ana, cptest.NewSchedule(t, p.AutoEnv).ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("num agendamento: %v", err)
	}
	open(p, scm.AudiencePublic)
	if _, err := p.Auto.UpdateTrigger(ctx, p.Ana, p.tr.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{Audience: scm.AudienceProject}}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a pessoa leu outra coisa: %v", err)
	}

	told := &notices{}
	p.Svc.UseNotifier(told, "")
	var refused *cp.BrowserError
	if _, err := p.publish("p1"); !errors.As(err, &refused) || !strings.Contains(err.Error(), "mais aberto") {
		t.Errorf("publicou num projeto mais aberto: %v", err)
	}
	p.Svc.Wait()
	if got, _ := p.Store.GetTrigger(ctx, p.tr.ID); got.Prints != nil || told.about("não publica mais prints") != 1 {
		t.Errorf("a opção: %+v, avisos %v", got.Prints, told.got)
	}
	p.Commenter.SetImages(func(f *cptest.FakeImages) {
		if len(f.Sent) != 0 {
			t.Error("a imagem saiu")
		}
	})

	p = setupPrinting(t, &cp.TriggerPrints{})
	open(p, scm.AudiencePublic)
	p.db.Fail("SetTriggerPrints")
	if _, err := p.publish("p1"); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem conseguir desligar: %v", err)
	}
	p = setupPrinting(t, &cp.TriggerPrints{})
	p.Commenter.SetImages(func(f *cptest.FakeImages) { f.Fails = map[string]error{"ImageAudience": scm.ErrRateLimited} })
	if _, err := p.Auto.TriggerPrintAudience(ctx, p.Ana, p.tr.ID); !errors.Is(err, scm.ErrRateLimited) {
		t.Errorf("sem saber quem vê: %v", err)
	}
}

func TestProjetoQueFicaMaisFechado(t *testing.T) {
	p := setupPrinting(t, nil)
	p.Commenter.SetImages(func(f *cptest.FakeImages) { f.Audience = scm.AudiencePublic })
	_, err := p.Auto.UpdateTrigger(context.Background(), p.Ana, p.tr.ID, automation.TriggerPatch{Prints: &cp.TriggerPrints{Audience: scm.AudiencePublic}})
	p.must(err)
	p.Commenter.SetImages(func(f *cptest.FakeImages) { f.Audience = scm.AudienceProject })
	if _, err := p.publish("p1"); err != nil {
		t.Errorf("menos gente vê: %v", err)
	}
}

// Desligar o gatilho ou a regra com a imagem a caminho impede o comentário.
func TestDesligarDuranteOEnvioDoAgente(t *testing.T) {
	for name, change := range map[string]func(p *printing){
		"a regra": func(p *printing) { p.allow(cp.SandboxRules{PublishPrints: new(false)}) },
		"o gatilho": func(p *printing) {
			_, err := p.Auto.UpdateTrigger(context.Background(), p.Ana, p.tr.ID, automation.TriggerPatch{PrintsOff: true})
			p.must(err)
		},
		"o print": func(p *printing) { p.must(p.Store.DeletePrint(context.Background(), p.task.SandboxID, "p1")) },
	} {
		p := setupPrinting(t, &cp.TriggerPrints{})
		p.Commenter.SetImages(func(f *cptest.FakeImages) { f.OnUpload = func() { change(p) } })
		if _, err := p.publish("p1"); err == nil {
			t.Errorf("%s mudou, e o print saiu", name)
		}
		notes, _ := p.Commenter.Posted()
		p.Commenter.SetImages(func(f *cptest.FakeImages) {
			if len(notes) != 0 || len(f.Dropped) != 1 {
				t.Errorf("%s: %d comentários, %d imagens apagadas", name, len(notes), len(f.Dropped))
			}
		})
	}
}

// Um 502 não prova que o comentário não saiu: ele gasta a vez do agente, e repetir não duplica.
func TestAgenteSemConfirmacaoDoComentario(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
		p := setupPrinting(t, &cp.TriggerPrints{Max: 1})
		p.Commenter.Set(func(f *cptest.FakeReviews) {
			f.Fails, f.NoteLost = map[string]error{"PutChangeNote": &scm.HTTPError{Server: "GitLab", Status: status}}, true
		})
		if _, err := p.publish("p1"); scm.StatusOf(err) != status {
			t.Fatalf("%d: %v", status, err)
		}
		p.Commenter.Set(func(f *cptest.FakeReviews) { f.Fails = nil })
		if _, err := p.publish("p1"); !errors.Is(err, cp.ErrPrintPending) {
			t.Errorf("%d: o mesmo print: %v", status, err)
		}
		p.Svc.UseClock(func() time.Time { return time.Now().Add(time.Hour) })
		if _, err := p.publish("p2"); !errors.Is(err, cp.ErrPrintPostLimit) {
			t.Errorf("%d: o primeiro conta no limite: %v", status, err)
		}
		if _, err := p.publish("p1"); err != nil {
			t.Errorf("%d: o comentário foi achado: %v", status, err)
		}
		notes, _ := p.Commenter.Posted()
		p.Commenter.SetImages(func(f *cptest.FakeImages) {
			if len(notes) != 1 || len(f.Sent) != 1 || len(f.Dropped) != 0 {
				t.Errorf("%d: %d comentários, %d imagens, %d apagadas", status, len(notes), len(f.Sent), len(f.Dropped))
			}
		})
	}
}

// A plataforma que cai entre reservar e enviar não gasta a vez do agente para sempre.
func TestReservaInterrompidaVence(t *testing.T) {
	p := setupPrinting(t, &cp.TriggerPrints{Max: 1})
	now := time.Now()
	_, err := p.Store.AddPrintPost(context.Background(), cp.PrintPost{ID: "caiu", SandboxID: p.task.SandboxID, PrintID: "p2", Ref: "!9", URL: "https://gitlab.com/grupo/api/-/merge_requests/9", ByAgent: true, CreatedAt: now}, 1, now.Add(-time.Hour), now.Add(-time.Hour))
	p.must(err)
	if _, err := p.publish("p1"); !errors.Is(err, cp.ErrPrintPostLimit) {
		t.Errorf("a reserva ainda vale: %v", err)
	}
	p.Svc.UseClock(func() time.Time { return now.Add(11 * time.Minute) })
	if _, err := p.publish("p1"); err != nil {
		t.Errorf("a reserva venceu: %v", err)
	}
}

func TestTrocaDeSandboxMantemOMRDoAgente(t *testing.T) {
	ctx := context.Background()
	p := setupPrinting(t, &cp.TriggerPrints{})
	bigger(t, p.AutoEnv)
	_, err := p.Auto.MoveSandbox(ctx, p.task.SandboxID, "", "maior", "preciso de Docker")
	p.must(err)
	p.Auto.Wait()
	p.Svc.Wait()
	old := p.task.SandboxID
	p.task, err = p.Store.FindTaskByIssue(ctx, p.tr.ID, 7)
	p.must(err)
	if p.task.SandboxID == old {
		t.Fatal("a tarefa não trocou de sandbox")
	}
	if post, err := p.publish("p1"); err != nil || post.Ref != "!9" {
		t.Errorf("pelo agente: %+v %v", post, err)
	}
	if post, err := p.Svc.PublishPrint(ctx, p.Ana, p.task.SandboxID, "p2", cp.PublishPrintRequest{Number: 9, Audience: scm.AudienceProject}); err != nil || post.Ref != "!9" {
		t.Errorf("pelo dono: %+v %v", post, err)
	}
}
