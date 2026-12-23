package controlplane_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// browserStub responde as ações como o Relay.
type browserStub struct {
	reply   protocol.BrowserReply
	err     error
	session string
	calls   int
}

func (b *browserStub) Browser(_ context.Context, _, session string, _ protocol.BrowserRequest) (protocol.BrowserReply, error) {
	b.session = session
	b.calls++
	return b.reply, b.err
}

func pngImage(t *testing.T, width int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, 5))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// browserEnv é um control plane com o navegador e um blueprint que o liga, sobre um
// banco que o teste pode fazer falhar.
func browserEnv(t *testing.T) (cptest.Env, *storetest.Faulty, *browserStub) {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", BrowserImage: "remote-agents/browser:1", MaxPerUser: 5}, db, e.Prov, nil, nil)
	stub := &browserStub{reply: protocol.BrowserReply{URL: "http://ana:x@localhost:3000/a?token=1#x", Title: "Lo\u202eja", Image: pngImage(t, 10)}}
	e.Svc.UseBrowser(stub)
	if err := e.Store.CreateBlueprint(context.Background(), cp.Blueprint{ID: "tela", Name: "Tela", SessionInit: "claude", Browser: true, Source: cp.BlueprintSnapshot}); err != nil {
		t.Fatal(err)
	}
	return e, db, stub
}

func browserSandbox(t *testing.T, e cptest.Env) cp.Sandbox {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "tela"})
	if err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, e, sb.ID, cp.StateRunning)
}

func allowBrowser(t *testing.T, e cptest.Env, on bool) {
	t.Helper()
	org, err := e.Store.Organization(context.Background())
	org.Policy.Sandbox.Browser = &on
	if err := errors.Join(err, e.Store.SetOrganization(context.Background(), org)); err != nil {
		t.Fatal(err)
	}
}

var shoot = protocol.BrowserRequest{Action: protocol.BrowserScreenshot}

func TestNavegadorSoOndeOBlueprintLiga(t *testing.T) {
	ctx := context.Background()
	e, _, _ := browserEnv(t)
	with := browserSandbox(t, e)
	if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; spec.Browser != "remote-agents/browser:1" || !strings.Contains(spec.Env["AGENTD_CONTEXT"], "browser_screenshot") {
		t.Errorf("a sandbox do blueprint: %q %s", spec.Browser, spec.Env["AGENTD_CONTEXT"])
	}
	plain := cptest.RunningSandbox(t, e)
	if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; spec.Browser != "" || strings.Contains(spec.Env["AGENTD_CONTEXT"], "browser_screenshot") {
		t.Errorf("quem não usa não recebe nada: %q", spec.Browser)
	}
	if !e.Svc.AgentHasBrowser(ctx, with.ID) || e.Svc.AgentHasBrowser(ctx, plain.ID) || e.Svc.AgentHasBrowser(ctx, "sbx-nada") {
		t.Error("as ferramentas só existem onde o blueprint as liga")
	}
	e.Svc.UseBrowser(nil)
	if e.Svc.AgentHasBrowser(ctx, with.ID) {
		t.Error("sem o Relay não há ferramentas")
	}
	if _, _, err := e.Svc.AgentBrowse(ctx, with.ID, "s1", shoot); !errors.Is(err, cp.ErrNoBrowser) {
		t.Errorf("sem o Relay: %v", err)
	}
}

// O blueprint muda depois; a sandbox continua com o que tem.
func TestSandboxGuardaSeNasceuComONavegador(t *testing.T) {
	ctx := context.Background()
	e, db, stub := browserEnv(t)
	with, plain := browserSandbox(t, e), cptest.RunningSandbox(t, e)
	change := func(id string, on bool) {
		t.Helper()
		bp := cp.Blueprint{ID: id, Name: id, SessionInit: "claude", Browser: on, Source: cp.BlueprintSnapshot}
		if err := errors.Join(e.Store.DeleteBlueprint(ctx, id), e.Store.CreateBlueprint(ctx, bp)); err != nil {
			t.Fatal(err)
		}
	}
	change("tela", false)
	if !e.Svc.AgentHasBrowser(ctx, with.ID) {
		t.Error("a sandbox perdeu as ferramentas porque o blueprint mudou")
	}
	if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-antiga", OwnerID: e.Ana.ID, Blueprint: "tela", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	change("tela", true)
	if e.Svc.AgentHasBrowser(ctx, "sbx-antiga") {
		t.Error("ganhou ferramentas de um navegador que não tem")
	}
	if _, _, err := e.Svc.AgentBrowse(ctx, plain.ID, "s1", shoot); !errors.Is(err, cp.ErrNoBrowser) || stub.calls != 0 {
		t.Errorf("sem navegador: %v", err)
	}
	allowBrowser(t, e, false)
	if e.Svc.AgentHasBrowser(ctx, with.ID) {
		t.Error("a regra o proíbe, e as ferramentas continuam")
	}
	allowBrowser(t, e, true)

	// Refeita, ela tem o que o ambiente novo tiver.
	change("tela", false)
	remake := func() cp.Sandbox {
		t.Helper()
		if _, err := e.Svc.Suspend(ctx, e.Ana, with.ID); err != nil {
			t.Fatal(err)
		}
		sb := cptest.WaitState(t, e, with.ID, cp.StateSuspended)
		e.Prov.Remove(sb.ProviderRef)
		if _, err := e.Svc.Resume(ctx, e.Ana, with.ID); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		sb, err := e.Store.GetSandbox(ctx, with.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sb
	}
	if sb := remake(); sb.State != cp.StateRunning || sb.Browser {
		t.Errorf("refeita sem o navegador: %+v", sb)
	}
	change("tela", true)
	db.Fail("SetSandboxBrowser")
	if sb := remake(); sb.State == cp.StateRunning {
		t.Errorf("refeita sem se saber o que ela tem: %+v", sb)
	}
}

// Trocar de sandbox não perde os prints; se eles não forem, a anterior fica.
func TestTrocaDeSandboxLevaOsPrints(t *testing.T) {
	ctx := context.Background()
	for _, fails := range []bool{false, true} {
		e, db, _ := browserEnv(t)
		old := browserSandbox(t, e)
		if _, saved, err := e.Svc.AgentBrowse(ctx, old.ID, "s1", shoot); err != nil || saved == "" {
			t.Fatal(err)
		}
		if fails {
			db.Fail("MovePrints")
		}
		moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "linux-claude", true, nil)
		if err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		_, oldErr := e.Store.GetSandbox(ctx, old.ID)
		id := moved.ID
		if fails {
			id = old.ID
		}
		list, err := e.Svc.Prints(ctx, e.Ana, id)
		if err != nil || len(list) != 1 || fails == errors.Is(oldErr, cp.ErrNotFound) {
			t.Errorf("falha=%v: %d prints em %s, anterior %v, %v", fails, len(list), id, oldErr, err)
		}
	}
}

func TestLimiteDePrintsPorMinuto(t *testing.T) {
	ctx := context.Background()
	e, _, stub := browserEnv(t)
	now := time.Now()
	e.Svc.UseClock(func() time.Time { return now })
	sb := browserSandbox(t, e)
	for range 10 {
		if _, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); err != nil || saved == "" {
			t.Fatalf("dentro do limite: %v", err)
		}
	}
	var known *cp.BrowserError
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); !errors.As(err, &known) || !strings.Contains(err.Error(), "no último minuto") || stub.calls != 10 {
		t.Errorf("além do limite: %v, com %d chamadas", err, stub.calls)
	}
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", protocol.BrowserRequest{Action: protocol.BrowserRead}); err != nil {
		t.Errorf("ler não tem esse limite: %v", err)
	}
	now = now.Add(time.Minute + time.Second)
	if _, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); err != nil || saved == "" {
		t.Errorf("um minuto depois: %v", err)
	}
}

func TestInstalacaoSemNavegador(t *testing.T) {
	e, _, _ := browserEnv(t)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", MaxPerUser: 5}, e.Store, e.Prov, nil, nil)
	_, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "tela"})
	if !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "CP_BROWSER_IMAGE") {
		t.Errorf("criar: %v", err)
	}
}

func TestRegraDesligaONavegador(t *testing.T) {
	ctx := context.Background()
	e, db, stub := browserEnv(t)
	sb := browserSandbox(t, e)
	allowBrowser(t, e, false)
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "tela"}); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "a organização não deixa usar o navegador") {
		t.Errorf("criar: %v", err)
	}
	// Vale na hora também para a que já tem o navegador montado.
	var known *cp.BrowserError
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); !errors.As(err, &known) || !strings.Contains(err.Error(), "a organização não deixa") || stub.calls != 0 {
		t.Errorf("usar: %v, com %d chamadas", err, stub.calls)
	}
	// A que já existe volta a ligar, sem ele.
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	allowBrowser(t, e, true)
	db.Fail("Organization")
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); err == nil || stub.calls != 0 {
		t.Errorf("sem saber a regra, não usa: %v", err)
	}
}

func TestPrintsSaoDoDono(t *testing.T) {
	ctx := context.Background()
	e, db, stub := browserEnv(t)
	now := time.Now()
	e.Svc.UseClock(func() time.Time { return now })
	sb := browserSandbox(t, e)
	if _, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", protocol.BrowserRequest{Action: protocol.BrowserRead}); saved != "" || err != nil {
		t.Errorf("ler não guarda nada: %v %v", saved, err)
	}
	reply, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot)
	if err != nil || saved == "" || len(reply.Image) == 0 || stub.session != "s1" {
		t.Fatalf("print: %v %v %q", saved, err, stub.session)
	}
	list, err := e.Svc.Prints(ctx, e.Ana, sb.ID)
	if err != nil || len(list) != 1 || list[0].URL != "http://localhost:3000/a" || list[0].Title != "Loja" || list[0].MediaType != "image/png" || list[0].Width != 10 || list[0].Height != 5 {
		t.Fatalf("prints = %+v %v", list, err)
	}
	if _, data, err := e.Svc.PrintImage(ctx, e.Ana, sb.ID, list[0].ID); err != nil || !bytes.Equal(data, reply.Image) {
		t.Errorf("imagem: %v", err)
	}
	// Nem outra pessoa, nem quem administra.
	for name, user := range map[string]cp.User{"outra pessoa": e.Bia, "quem administra": e.Admin} {
		_, listed := e.Svc.Prints(ctx, user, sb.ID)
		_, _, seen := e.Svc.PrintImage(ctx, user, sb.ID, list[0].ID)
		if deleted := e.Svc.DeletePrint(ctx, user, sb.ID, list[0].ID); listed == nil || seen == nil || deleted == nil {
			t.Errorf("%s: %v %v %v", name, listed, seen, deleted)
		}
	}
	// O vencido some antes de a rotina o apagar.
	now = now.Add(7*24*time.Hour + time.Second)
	if list, err := e.Svc.Prints(ctx, e.Ana, sb.ID); err != nil || len(list) != 0 {
		t.Errorf("vencidos: %+v %v", list, err)
	}
	if err := e.Svc.PrunePrints(ctx); err != nil {
		t.Fatal(err)
	}
	if left, _ := e.Store.Prints(ctx, sb.ID, time.Time{}); len(left) != 0 {
		t.Errorf("a rotina deixou %+v", left)
	}
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "nome ruim", shoot); err != nil || stub.session != "" {
		t.Errorf("sessão que não é uma: %q %v", stub.session, err)
	}
	list, _ = e.Svc.Prints(ctx, e.Ana, sb.ID)
	if err := e.Svc.DeletePrint(ctx, e.Ana, sb.ID, list[0].ID); err != nil {
		t.Error(err)
	}
	db.Fail("AddPrint")
	if reply, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); err != nil || saved != "" || len(reply.Image) == 0 {
		t.Errorf("sem guardar, o agente ainda recebe: %v %v", saved, err)
	}
	for _, method := range []string{"Limits", "ListTeams", "PrunePrints"} {
		db.Fail(method)
		if e.Svc.PrunePrints(ctx) == nil {
			t.Errorf("a rotina escondeu a falha de %s", method)
		}
	}
}

// O time encurta o prazo, e só o das sandboxes dele.
func TestPrazoDosPrintsPorTime(t *testing.T) {
	ctx := context.Background()
	e, _, _ := browserEnv(t)
	hour := int64(3600)
	if err := e.Store.CreateTeam(ctx, cp.Team{ID: "loja", Name: "Loja", Policy: cp.TeamPolicy{Limits: cp.TeamLimits{PrintKeep: &hour}}}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	for id, team := range map[string]string{"sbx-time": "loja", "sbx-minha": ""} {
		if err := errors.Join(e.Store.AddMember(ctx, "loja", e.Ana.ID, cp.TeamMember),
			e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, TeamID: team, Blueprint: "tela", State: cp.StateRunning}, cp.Quota{}),
			e.Store.AddPrint(ctx, cp.Print{ID: id, SandboxID: id, MediaType: "image/png", CreatedAt: old}, []byte("x"), nil, 5)); err != nil && !errors.Is(err, cp.ErrConflict) {
			t.Fatal(err)
		}
	}
	if err := e.Svc.PrunePrints(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{"sbx-time": 0, "sbx-minha": 1} {
		if left, _ := e.Store.Prints(ctx, id, time.Time{}); len(left) != want {
			t.Errorf("%s ficou com %d", id, len(left))
		}
	}
}

// A sandbox não é confiável: o que ela chama de print é conferido.
func TestPrintEstranhoNaoEntra(t *testing.T) {
	ctx := context.Background()
	e, _, stub := browserEnv(t)
	sb := browserSandbox(t, e)
	var known *cp.BrowserError
	for name, data := range map[string][]byte{
		"HTML": []byte("<script>alert(1)</script>"), "vazio": nil, "larga demais": pngImage(t, 5000), "pesada demais": append(pngImage(t, 1), make([]byte, protocol.MaxPrintSize)...),
	} {
		stub.reply = protocol.BrowserReply{Image: data, ImageType: "image/png"}
		if reply, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); !errors.As(err, &known) || saved != "" || reply.Image != nil {
			t.Errorf("%s: %v %v", name, saved, err)
		}
	}
	stub.reply = protocol.BrowserReply{Image: pngImage(t, 1), URL: "http://localhost/%zz", Title: strings.Repeat("é", 500)}
	if _, saved, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); saved == "" || err != nil {
		t.Fatalf("print: %v", err)
	}
	if list, _ := e.Svc.Prints(ctx, e.Ana, sb.ID); len(list) != 1 || list[0].URL != "" || len([]rune(list[0].Title)) != 120 {
		t.Errorf("endereço e título: %+v", list)
	}
	stub.err = errors.New("Relay fora do ar")
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); !errors.Is(err, stub.err) {
		t.Errorf("Relay fora do ar: %v", err)
	}
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", protocol.BrowserRequest{Action: "eval"}); !errors.As(err, &known) || strings.Contains(err.Error(), protocol.ErrInvalidMessage.Error()) {
		t.Errorf("ação inventada: %v", err)
	}
	if _, _, err := e.Svc.AgentBrowse(ctx, "sbx-nada", "s1", shoot); err == nil {
		t.Error("de uma sandbox que não existe")
	}
}
