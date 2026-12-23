package controlplane_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// tagged é um PNG com um texto escondido no arquivo.
func tagged(t *testing.T, secret string) []byte {
	t.Helper()
	data := pngImage(t, 10)
	chunk := append([]byte("tEXtComment\x00"), secret...)
	var extra bytes.Buffer
	_ = binary.Write(&extra, binary.BigEndian, uint32(len(chunk)-4))
	extra.Write(chunk)
	_ = binary.Write(&extra, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	const header = 8 + 25 // a assinatura e o IHDR
	return append(append(append([]byte{}, data[:header]...), extra.Bytes()...), data[header:]...)
}

// posting é a sandbox da Ana com um print e o MR 9 aberto.
type posting struct {
	cptest.Env
	t     *testing.T
	db    *storetest.Faulty
	code  *cptest.Commenter
	sb    cp.Sandbox
	print string
}

func setupPosting(t *testing.T) *posting {
	t.Helper()
	ctx := context.Background()
	p := &posting{Env: cptest.Setup(t, nil, nil), t: t, code: &cptest.Commenter{}}
	p.db = storetest.NewFaulty(p.Store)
	accounts := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok"}, GitHub: &cptest.Credential{BaseURL: "https://github.com", Token: "tok"}}
	p.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", MaxPerUser: 5, SCM: cptest.SCM(p.code)}, p.db, p.Prov, nil, accounts)
	p.Connect(t, accounts)
	p.sb = cp.Sandbox{ID: "sbx-1", OwnerID: p.Ana.ID, Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/loja.git", State: cp.StateRunning, Browser: true}
	p.print = "p1"
	must(t, p.Store.CreateSandbox(ctx, p.sb, cp.Quota{}))
	must(t, p.Store.AddPrint(ctx, cp.Print{ID: p.print, SandboxID: p.sb.ID, Session: "s1", Title: "Loja", MediaType: "image/png", CreatedAt: time.Now()}, tagged(t, "GPS da pessoa"), nil, 5))
	p.link("!9", "https://gitlab.com/acme/loja/-/merge_requests/9")
	p.code.Set(func(f *cptest.FakeReviews) {
		f.Change = scm.Change{IID: 9, Open: true, Title: "Muda a loja", URL: "https://gitlab.com/acme/loja/-/merge_requests/9", SourceBranch: "agent/x"}
	})
	return p
}

func (p *posting) link(ref, url string) {
	p.t.Helper()
	must(p.t, p.Store.PutLink(context.Background(), p.sb.ID, cp.Link{Kind: cp.LinkChange, Source: cp.ProviderGitLab, Ref: ref, URL: url, State: cp.LinkOpen, CreatedAt: time.Now()}))
}

func (p *posting) publish(alt string) (cp.PrintPost, error) {
	return p.Svc.PublishPrint(context.Background(), p.Ana, p.sb.ID, p.print, cp.PublishPrintRequest{Number: 9, Alt: alt, Audience: scm.AudienceProject})
}

func (p *posting) sent() (sent []scm.Image, dropped []string) {
	p.code.SetImages(func(f *cptest.FakeImages) { sent, dropped = f.Sent, f.Dropped })
	return sent, dropped
}

func auditOf(t *testing.T, e cptest.Env, action string) []cp.AuditEntry {
	t.Helper()
	list, err := e.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 50, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{action}}}})
	must(t, err)
	return list
}

func TestPublicarPrintNoMR(t *testing.T) {
	ctx := context.Background()
	p := setupPosting(t)
	targets, err := p.Svc.PrintTargets(ctx, p.Ana, p.sb.ID)
	if err != nil || targets.Change != "MR" || targets.Project != "acme/loja" || targets.Audience != scm.AudienceProject || targets.Account != "ana" || targets.Unavailable != "" ||
		len(targets.Targets) != 1 || targets.Targets[0] != (cp.PrintTarget{Number: 9, Ref: "!9", Title: "Muda a loja", URL: "https://gitlab.com/acme/loja/-/merge_requests/9", Branch: "agent/x"}) {
		t.Fatalf("destinos: %+v %v", targets, err)
	}
	post, err := p.publish("Tela ](https://example.com) <img> @ana /merge\n![x]")
	if err != nil || post.Ref != "!9" || post.ByAgent {
		t.Fatalf("publicar: %+v %v", post, err)
	}
	sent, _ := p.sent()
	if len(sent) != 1 || sent[0].MediaType != "image/png" || !regexp.MustCompile(`^print-[0-9a-f]{16}\.png$`).MatchString(sent[0].Name) || bytes.Contains(sent[0].Data, []byte("GPS")) {
		t.Fatalf("a imagem que saiu: %+v", sent)
	}
	if img, err := png.Decode(bytes.NewReader(sent[0].Data)); err != nil || img.Bounds().Dx() != 10 {
		t.Errorf("a imagem refeita: %v", err)
	}
	notes, _ := p.code.Posted()
	if want := "![Tela https example.com img ana merge x](/uploads/00000000000000000000000000000001/" + sent[0].Name + ")\n\n<!-- remote-agents -->"; len(notes) != 1 || notes[0] != want {
		t.Errorf("comentário: %q\nesperado %q", notes, want)
	}
	list, err := p.Svc.Prints(ctx, p.Ana, p.sb.ID)
	if err != nil || len(list) != 1 || len(list[0].Posts) != 1 || list[0].Posts[0].Ref != "!9" {
		t.Errorf("a lista diz onde ele saiu: %+v %v", list, err)
	}
	entries := auditOf(t, p.Env, "print.publish")
	if len(entries) != 1 || entries[0].ActorID != p.Ana.ID || !strings.Contains(entries[0].Detail, "merge_requests/9 print=p1 visível=project pela pessoa") {
		t.Errorf("auditoria: %+v", entries)
	}
	if _, err := p.publish(""); !errors.Is(err, cp.ErrPrintPosted) {
		t.Errorf("duas vezes no mesmo MR: %v", err)
	}
}

func TestSoODonoPublica(t *testing.T) {
	ctx := context.Background()
	p := setupPosting(t)
	for _, u := range []cp.User{p.Bia, p.Admin} {
		if _, err := p.Svc.PrintTargets(ctx, u, p.sb.ID); err == nil {
			t.Errorf("%s viu os destinos", u.Name)
		}
		if _, err := p.Svc.PublishPrint(ctx, u, p.sb.ID, p.print, cp.PublishPrintRequest{Number: 9, Audience: scm.AudienceProject}); err == nil {
			t.Errorf("%s publicou", u.Name)
		}
		if _, _, err := p.Svc.PrintThumb(ctx, u, p.sb.ID, p.print); err == nil {
			t.Errorf("%s viu a miniatura", u.Name)
		}
	}
	if sent, _ := p.sent(); len(sent) != 0 {
		t.Errorf("saiu: %+v", sent)
	}
}

func TestPublicacaoRecusada(t *testing.T) {
	ctx := context.Background()
	refusal := &scm.HTTPError{Server: "GitLab", Status: http.StatusForbidden}
	for name, c := range map[string]struct {
		change func(p *posting)
		want   error
	}{
		"o MR fechou":                {func(p *posting) { p.code.Set(func(f *cptest.FakeReviews) { f.Change.Open = false }) }, cp.ErrConflict},
		"o MR vem de um fork":        {func(p *posting) { p.code.Set(func(f *cptest.FakeReviews) { f.Change.Fork = true }) }, cp.ErrConflict},
		"o repositório ficou aberto": {func(p *posting) { p.code.SetImages(func(f *cptest.FakeImages) { f.Audience = scm.AudiencePublic }) }, cp.ErrConflict},
		"o print foi apagado":        {func(p *posting) { must(t, p.Store.DeletePrint(ctx, p.sb.ID, p.print)) }, cp.ErrNotFound},
		"não se sabe quem veria": {func(p *posting) {
			p.code.SetImages(func(f *cptest.FakeImages) { f.Fails = map[string]error{"ImageAudience": refusal} })
		}, refusal},
		"o servidor não respondeu sobre o MR do vínculo": {func(p *posting) {
			p.code.Set(func(f *cptest.FakeReviews) { f.Fails = map[string]error{"GetChange": refusal} })
		}, refusal},
		"o banco não reserva":    {func(p *posting) { p.db.Fail("AddPrintPost") }, storetest.ErrInjected},
		"o banco não diz os MRs": {func(p *posting) { p.db.Fail("ListLinks") }, storetest.ErrInjected},
	} {
		t.Run(name, func(t *testing.T) {
			p := setupPosting(t)
			c.change(p)
			if _, err := p.publish(""); !errors.Is(err, c.want) {
				t.Errorf("erro: %v", err)
			}
			if sent, _ := p.sent(); len(sent) != 0 {
				t.Errorf("a imagem saiu: %+v", sent)
			}
		})
	}
}

// O que se sabe que não saiu pode ser tentado de novo; o que pode ter saído, não.
func TestEnvioQueParaNoMeio(t *testing.T) {
	refusal := &scm.HTTPError{Server: "GitLab", Status: http.StatusForbidden}
	images := func(p *posting, fails map[string]error) {
		p.code.SetImages(func(f *cptest.FakeImages) { f.Fails = fails })
	}
	notes := func(p *posting, fails map[string]error) { p.code.Set(func(f *cptest.FakeReviews) { f.Fails = fails }) }

	p := setupPosting(t)
	images(p, map[string]error{"UploadImage": refusal})
	if _, err := p.publish(""); !errors.Is(err, refusal) {
		t.Errorf("envio recusado: %v", err)
	}
	images(p, map[string]error{"DropImage": refusal})
	notes(p, map[string]error{"PutChangeNote": refusal})
	if _, err := p.publish(""); !errors.Is(err, refusal) {
		t.Errorf("comentário recusado: %v", err)
	}
	if _, dropped := p.sent(); len(dropped) != 1 || len(auditOf(t, p.Env, "print.publish_failed")) != 1 {
		t.Errorf("a imagem sem comentário precisa ser retirada e auditada: %v", dropped)
	}
	notes(p, nil)
	if _, err := p.publish(""); err != nil {
		t.Errorf("de novo: %v", err)
	}

	p = setupPosting(t)
	notes(p, map[string]error{"PutChangeNote": context.DeadlineExceeded})
	if _, err := p.publish(""); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("sem resposta: %v", err)
	}
	if _, dropped := p.sent(); len(dropped) != 0 {
		t.Error("o comentário pode ter saído: a imagem dele fica")
	}
	notes(p, nil)
	if _, err := p.publish(""); !errors.Is(err, cp.ErrPrintPending) {
		t.Errorf("repetir publicaria duas vezes: %v", err)
	}

	p = setupPosting(t)
	p.db.Fail("FinishPrintPost")
	if _, err := p.publish(""); err != nil {
		t.Errorf("o print saiu, e a pessoa precisa saber: %v", err)
	}
}

func TestOndeNaoDaParaPublicar(t *testing.T) {
	ctx := context.Background()
	p := setupPosting(t)
	for id, c := range map[string]struct{ repo, want string }{
		"sem repositório": {"", "não tem um repositório"},
		"no GitHub":       {"https://github.com/acme/loja", "não tem uma API documentada"},
		"sem conta":       {"https://git.example.com/acme/loja", "nenhuma conta conectada"},
	} {
		must(t, p.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: p.Ana.ID, Blueprint: "linux-claude", RepoURL: c.repo, State: cp.StateRunning}, cp.Quota{}))
		must(t, p.Store.AddPrint(ctx, cp.Print{ID: id, SandboxID: id, CreatedAt: time.Now()}, pngImage(t, 1), nil, 5))
		got, err := p.Svc.PrintTargets(ctx, p.Ana, id)
		if err != nil || !strings.Contains(got.Unavailable, c.want) || got.Targets == nil {
			t.Errorf("%s: %+v %v", id, got, err)
		}
		if _, err := p.Svc.PublishPrint(ctx, p.Ana, id, id, cp.PublishPrintRequest{Number: 9}); err == nil {
			t.Errorf("%s: publicou", id)
		}
	}
	// O agente também grava vínculos: os de outro lugar não viram destino.
	p.link("!10", "https://example.com/acme/loja/-/merge_requests/10")
	p.link("#11", "https://gitlab.com/acme/loja/-/issues/11")
	p.link("!x", "https://gitlab.com/x")
	if got, err := p.Svc.PrintTargets(ctx, p.Ana, p.sb.ID); err != nil || len(got.Targets) != 1 {
		t.Errorf("destinos: %+v %v", got.Targets, err)
	}
	p.code.Set(func(f *cptest.FakeReviews) {
		f.Fails = map[string]error{"GetChange": &scm.HTTPError{Server: "GitLab", Status: http.StatusNotFound}}
	})
	if got, err := p.Svc.PrintTargets(ctx, p.Ana, p.sb.ID); err != nil || len(got.Targets) != 0 {
		t.Errorf("um MR que não existe: %+v %v", got.Targets, err)
	}
}

func TestMiniatura(t *testing.T) {
	ctx := context.Background()
	e, db, stub := browserEnv(t)
	sb := browserSandbox(t, e)
	tall := image.NewRGBA(image.Rect(0, 0, 1280, 4000))
	for y := range 720 {
		for x := range 1280 {
			tall.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	var out bytes.Buffer
	must(t, png.Encode(&out, tall))
	stub.reply = protocol.BrowserReply{Image: out.Bytes()}
	_, id, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot)
	must(t, err)
	data, kind, err := e.Svc.PrintThumb(ctx, e.Ana, sb.ID, id)
	if err != nil || kind != "image/jpeg" || len(data) == 0 || len(data) > 20<<10 {
		t.Fatalf("miniatura: %s %d %v", kind, len(data), err)
	}
	small, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || small.Bounds() != image.Rect(0, 0, 480, 270) {
		t.Fatalf("tamanho: %v %v", small, err)
	}
	if r, _, _, _ := small.At(240, 265).RGBA(); r>>8 < 190 || r>>8 > 210 {
		t.Errorf("ela mostra o topo da página: %d", r>>8)
	}
	// O print de antes das miniaturas vem inteiro.
	must(t, e.Store.AddPrint(ctx, cp.Print{ID: "antigo", SandboxID: sb.ID, MediaType: "image/png", CreatedAt: time.Now()}, []byte("inteiro"), nil, 5))
	if data, kind, err := e.Svc.PrintThumb(ctx, e.Ana, sb.ID, "antigo"); err != nil || kind != "image/png" || string(data) != "inteiro" {
		t.Errorf("sem miniatura: %q %s %v", data, kind, err)
	}
	db.Fail("PrintPosts")
	if _, err := e.Svc.Prints(ctx, e.Ana, sb.ID); err == nil {
		t.Error("a lista não esconde que falta dizer onde os prints saíram")
	}
}

// Um 502 pode vir depois do comentário: a imagem fica, repetir logo não publica de novo, e
// depois do prazo a plataforma procura o comentário antes de fazer outro.
func TestComentarioSemConfirmacao(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
		for _, saved := range []bool{true, false} {
			p := setupPosting(t)
			now := time.Now()
			p.Svc.UseClock(func() time.Time { return now })
			down := &scm.HTTPError{Server: "GitLab", Status: status}
			p.code.Set(func(f *cptest.FakeReviews) { f.Fails, f.NoteLost = map[string]error{"PutChangeNote": down}, saved })
			if _, err := p.publish(""); !errors.Is(err, down) {
				t.Fatalf("%d: %v", status, err)
			}
			p.code.Set(func(f *cptest.FakeReviews) { f.Fails = nil })
			if _, err := p.publish(""); !errors.Is(err, cp.ErrPrintPending) {
				t.Errorf("%d: repetir logo: %v", status, err)
			}
			sent, dropped := p.sent()
			if len(sent) != 1 || len(dropped) != 0 {
				t.Errorf("%d: o comentário pode usar a imagem: %d enviadas, %d apagadas", status, len(sent), len(dropped))
			}
			now = now.Add(11 * time.Minute)
			p.code.Set(func(f *cptest.FakeReviews) { f.Fails = map[string]error{"Mentions": down} })
			if !saved {
				if _, err := p.publish(""); !errors.Is(err, down) {
					t.Errorf("%d: sem saber se saiu, não repete: %v", status, err)
				}
				now = now.Add(11 * time.Minute)
			}
			p.code.Set(func(f *cptest.FakeReviews) { f.Fails = nil })
			if _, err := p.publish(""); err != nil {
				t.Errorf("%d: depois do prazo: %v", status, err)
			}
			sent, _ = p.sent()
			if notes, _ := p.code.Posted(); len(notes) != 1 || len(sent) != 1 || !strings.Contains(notes[0], sent[0].Name) {
				t.Errorf("%d: um comentário e uma imagem, a do primeiro pedido: %q", status, notes)
			}
			if _, err := p.publish(""); !errors.Is(err, cp.ErrPrintPosted) {
				t.Errorf("%d: confirmado: %v", status, err)
			}
		}
	}
}

// O que muda com a imagem a caminho impede o comentário, e ela é retirada.
func TestOQueMudaDuranteOEnvio(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(p *posting)
		want   error
	}{
		"o print foi apagado":        {func(p *posting) { must(t, p.Svc.DeletePrint(ctx, p.Ana, p.sb.ID, p.print)) }, cp.ErrNotFound},
		"o repositório ficou aberto": {func(p *posting) { p.code.SetImages(func(f *cptest.FakeImages) { f.Audience = scm.AudiencePublic }) }, cp.ErrPrintAudience},
		"o banco não registra":       {func(p *posting) { p.db.Fail("SendPrintPost") }, storetest.ErrInjected},
	} {
		p := setupPosting(t)
		p.code.SetImages(func(f *cptest.FakeImages) { f.OnUpload = func() { c.change(p) } })
		if _, err := p.publish(""); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		_, dropped := p.sent()
		if notes, _ := p.code.Posted(); len(notes) != 0 || len(dropped) != 1 || len(auditOf(t, p.Env, "print.publish_failed")) != 1 {
			t.Errorf("%s: %d comentários, %d imagens apagadas", name, len(notes), len(dropped))
		}
	}
}

// Sem uma recusa, a imagem pode ter ficado no servidor: a auditoria diz.
func TestEnvioSemRespostaFicaNaAuditoria(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{&scm.HTTPError{Server: "GitLab", Status: http.StatusBadGateway}, 1}, {context.DeadlineExceeded, 1}, {scm.ErrUploadAddress, 1},
		{&scm.HTTPError{Server: "GitLab", Status: http.StatusForbidden}, 0}, {scm.ErrRateLimited, 0},
	} {
		p := setupPosting(t)
		p.code.SetImages(func(f *cptest.FakeImages) { f.Fails = map[string]error{"UploadImage": c.err} })
		if _, err := p.publish(""); !errors.Is(err, c.err) {
			t.Errorf("%v: %v", c.err, err)
		}
		if got := auditOf(t, p.Env, "print.publish_failed"); len(got) != c.want || c.want > 0 && !strings.Contains(got[0].Detail, "pode ter sido enviada") {
			t.Errorf("%v: auditoria %+v", c.err, got)
		}
		p.code.SetImages(func(f *cptest.FakeImages) { f.Fails = nil })
		if _, err := p.publish(""); err != nil {
			t.Errorf("%v: nada saiu no MR, e dá para repetir: %v", c.err, err)
		}
	}
}

// Os vínculos de outros projetos não escondem o MR certo nem viram destino.
func TestVinculosDeOutrosProjetos(t *testing.T) {
	p := setupPosting(t)
	for i := range 8 {
		p.link("!9", fmt.Sprintf("https://gitlab.com/acme/outro-%d/-/merge_requests/9", i))
		p.link("!9", fmt.Sprintf("https://gitlab.com/x-%d/acme/loja/-/merge_requests/9", i))
	}
	got, err := p.Svc.PrintTargets(context.Background(), p.Ana, p.sb.ID)
	if err != nil || len(got.Targets) != 1 || got.Targets[0].Number != 9 {
		t.Fatalf("destinos: %+v %v", got.Targets, err)
	}
	other := setupPosting(t)
	must(t, other.Store.CreateSandbox(context.Background(), cp.Sandbox{ID: "sbx-2", OwnerID: other.Ana.ID, Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/site.git", State: cp.StateRunning}, cp.Quota{}))
	must(t, other.Store.PutLink(context.Background(), "sbx-2", cp.Link{Kind: cp.LinkChange, Source: cp.ProviderGitLab, Ref: "!9", URL: "https://gitlab.com/acme/loja/-/merge_requests/9"}))
	if got, err := other.Svc.PrintTargets(context.Background(), other.Ana, "sbx-2"); err != nil || len(got.Targets) != 0 {
		t.Errorf("o MR 9 do outro projeto: %+v %v", got.Targets, err)
	}
}

// O MR do branch da tarefa vale sem vínculo nenhum: aberto com git push -o, por exemplo.
func TestMRDoBranchDaTarefaSemVinculo(t *testing.T) {
	ctx := context.Background()
	p := setupPosting(t)
	must(t, p.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-2", OwnerID: p.Ana.ID, Blueprint: "linux-claude", RepoURL: p.sb.RepoURL, State: cp.StateRunning}, cp.Quota{}))
	none := func(what string) {
		t.Helper()
		if got, err := p.Svc.PrintTargets(ctx, p.Ana, "sbx-2"); err != nil || len(got.Targets) != 0 {
			t.Errorf("%s: %+v %v", what, got.Targets, err)
		}
	}
	none("sem tarefa nem vínculo")
	must(t, p.Store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: p.Ana.ID, RepoURL: p.sb.RepoURL, Blueprint: "linux-claude"}))
	must(t, p.Store.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: p.Ana.ID, SandboxID: "sbx-2", IssueIID: 7, Branch: "agent/x", State: cp.TaskRunning}))
	if got, err := p.Svc.PrintTargets(ctx, p.Ana, "sbx-2"); err != nil || len(got.Targets) != 1 || got.Targets[0].Ref != "!9" {
		t.Errorf("pelo branch: %+v %v", got.Targets, err)
	}
	p.code.Set(func(f *cptest.FakeReviews) { f.Change.Fork = true })
	none("o branch de mesmo nome num fork")
	for _, method := range []string{"ListTasks", "ListLinks"} {
		p.db.Fail(method)
		if _, err := p.Svc.PrintTargets(ctx, p.Ana, "sbx-2"); err == nil {
			t.Errorf("%s falhou, e a lista veio", method)
		}
	}
}

func TestTrocaDeSandboxMantemODestino(t *testing.T) {
	ctx := context.Background()
	p := setupPosting(t)
	withBigger(t, p.Env)
	moved, err := p.Svc.MoveSandbox(ctx, p.Ana, p.sb.ID, "maior", true, nil)
	must(t, err)
	p.Svc.Wait()
	if _, err := p.Store.GetSandbox(ctx, p.sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a anterior: %v", err)
	}
	p.sb = moved
	if post, err := p.publish(""); err != nil || post.Ref != "!9" {
		t.Errorf("o MR aberto antes da troca: %+v %v", post, err)
	}
}

func TestImagemQueNaoSeAbre(t *testing.T) {
	ctx := context.Background()
	e, _, stub := browserEnv(t)
	sb := browserSandbox(t, e)
	var deep bytes.Buffer
	must(t, png.Encode(&deep, image.NewNRGBA64(image.Rect(0, 0, 4, 4))))
	stub.reply = protocol.BrowserReply{Image: deep.Bytes()}
	if _, _, err := e.Svc.AgentBrowse(ctx, sb.ID, "s1", shoot); err == nil {
		t.Error("16 bits por cor ocupam o dobro da memória")
	}
}
