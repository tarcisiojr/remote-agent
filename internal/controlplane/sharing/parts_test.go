package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// attachments é a sandbox com um anexo em cada sessão: "nota.txt".
type attachments struct {
	err   error
	asked []string
	// opening roda entre pedir o anexo e recebê-lo.
	opening func()
	list    []protocol.Attachment
	body    io.Reader
}

func (f *attachments) Attachments(_ context.Context, sandboxID, session string, at time.Time) ([]protocol.Attachment, error) {
	f.asked = append(f.asked, sandboxID+"/"+session+"/"+at.UTC().Format(time.RFC3339))
	if f.opening != nil {
		f.opening()
	}
	if f.list != nil {
		return f.list, f.err
	}
	return []protocol.Attachment{{ID: "nota.txt", Name: "nota.txt", Size: 3}}, f.err
}

func (f *attachments) OpenAttachment(ctx context.Context, sandboxID, session string, at time.Time, id string) (cp.AttachmentFile, error) {
	f.asked = append(f.asked, sandboxID+"/"+session+"/"+at.UTC().Format(time.RFC3339)+"/"+id)
	if f.opening != nil {
		f.opening()
	}
	if f.err != nil {
		return cp.AttachmentFile{}, f.err
	}
	if f.body != nil {
		return cp.AttachmentFile{Body: io.NopCloser(f.body), Size: 3}, nil
	}
	return cp.AttachmentFile{Body: io.NopCloser(strings.NewReader("oi!")), Size: 3}, nil
}

// changed é o que a sandbox conta, com o que quem acompanha não pode receber.
type changed struct {
	paths []string
	err   error
	reply string
	// asking roda antes de a sandbox responder.
	asking func()
}

const wholeChanges = `{"repo":true,"branch":"login","base":"origin/main","sent":"abc","origin":"https://git.example.com/acme/api",
	"commits":[{"hash":"a1","subject":"feat: login"}],"files":[{"path":"a.go","status":"M"}],"unsent":{"commits":3},
	"activity":[{"kind":"prompt","session":"outra","detail":"a senha é x"}],"novo":"campo que ninguém conferiu"}`

func (w *changed) Workspace(_ context.Context, _, path string, out any) error {
	w.paths = append(w.paths, path)
	if w.asking != nil {
		w.asking()
	}
	if w.err != nil {
		return w.err
	}
	reply := w.reply
	if path != "" {
		reply = `{"path":"` + path + `","patch":"+oi","novo":"x"}`
	}
	return json.Unmarshal([]byte(reply), out)
}

// partsScene é a cena com o convite da Bia e as regras que deixam mostrar tudo.
type partsScene struct {
	*scene
	work  *changed
	share Share
	moved *moved
}

func newPartsScene(t *testing.T) *partsScene {
	t.Helper()
	c := &partsScene{scene: newScene(t), work: &changed{reply: wholeChanges}}
	c.moved = &moved{Store: c.db}
	c.restart()
	c.Svc.UseWorkspace(c.work)
	c.policy(cp.Sharing{Attachments: new(true)}, cp.Sharing{})
	c.share = c.invite("bia@x.com")
	return c
}

func (c *partsScene) give(changes, files bool) {
	c.Helper()
	c.must(c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{ShareID: c.share.ID, Changes: new(changes), Attachments: new(files)}))
}

func (c *partsScene) changes(user cp.User) error {
	_, err := c.s.Changes(ctx, user, c.share.ID, "", signedIn)
	return err
}

func (c *partsScene) shown(user cp.User) error {
	_, err := c.s.Attachments(ctx, user, c.share.ID, signedIn)
	return err
}

// reading abre uma leitura de cada parte, e as deixa no meio.
func (c *partsScene) reading() map[cp.SharePart]*Watch {
	c.Helper()
	out := map[cp.SharePart]*Watch{}
	for _, p := range []cp.SharePart{cp.ShareChanges, cp.ShareAttachments} {
		w, _, err := c.s.read(ctx, c.Bia, c.share.ID, p, signedIn)
		c.must(err)
		c.Cleanup(w.Close)
		out[p] = w
	}
	return out
}

// codeOf é o código da recusa, ou vazio.
func codeOf(err error) string {
	if r, ok := errors.AsType[*Refusal](err); ok {
		return r.Code
	}
	return ""
}

// O convite sozinho não mostra nada, e cada permissão mostra só a parte dela.
func TestCadaPermissaoAbreUmaParte(t *testing.T) {
	for name, given := range map[string]struct{ changes, files bool }{
		"nenhuma": {}, "mudanças": {changes: true}, "anexos": {files: true}, "as duas": {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := newPartsScene(t)
			if given.changes || given.files {
				c.give(given.changes, given.files)
			}
			for what, r := range map[string]struct {
				err  error
				want bool
			}{"mudanças": {c.changes(c.Bia), given.changes}, "anexos": {c.shown(c.Bia), given.files}} {
				if (r.err == nil) != r.want || r.err != nil && codeOf(r.err) != PartNotGiven {
					t.Errorf("%s: %v", what, r.err)
				}
			}
			list, err := c.list(c.Ana, sbx, "main")
			if err != nil || list[0].Changes != given.changes || list[0].Attachments != given.files || !list[0].ByName {
				t.Errorf("a dona vê: %+v %v", list, err)
			}
			got, err := c.s.Received(ctx, c.Bia)
			if err != nil || got[0].CanSeeChanges != given.changes || got[0].CanSeeAttachments != given.files {
				t.Errorf("a convidada vê: %+v %v", got, err)
			}
			// Quem administra não ganha nada com o convite de outra pessoa.
			for who, user := range map[string]cp.User{"administrador": c.Admin, "de fora": c.duda, "a própria dona": c.Ana, "ninguém": {}} {
				if a, b := c.changes(user), c.shown(user); !errors.Is(a, cp.ErrNotFound) || !errors.Is(b, cp.ErrNotFound) {
					t.Errorf("%s: %v / %v", who, a, b)
				}
			}
			token := c.Bia
			token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
			if a, b := c.changes(token), c.shown(token); !errors.Is(a, cp.ErrForbidden) || !errors.Is(b, cp.ErrForbidden) {
				t.Errorf("token de API: %v / %v", a, b)
			}
		})
	}
}

func TestQuemAdministraSoLePeloNome(t *testing.T) {
	c := newPartsScene(t)
	c.share = c.invite("ops@x.com")
	c.give(true, true)
	if a, b := c.changes(c.Admin), c.shown(c.Admin); a != nil || b != nil {
		t.Errorf("convidado pelo nome: %v / %v", a, b)
	}
}

// As mudanças vão sem o diário, que traz as instruções de todas as sessões, e sem o que a
// sandbox passar a contar depois.
func TestMudancasDeQuemAcompanha(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, false)
	got, err := c.s.Changes(ctx, c.Bia, c.share.ID, "", signedIn)
	c.must(err)
	body, _ := json.Marshal(got)
	for _, want := range []string{"feat: login", "a.go", "origin/main"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("sem %q: %s", want, body)
		}
	}
	for _, leak := range []string{"senha", "git.example.com", "unsent", "abc", "novo"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("vazou %q: %s", leak, body)
		}
	}
	diff, err := c.s.Changes(ctx, c.Bia, c.share.ID, "a.go", signedIn)
	if d, ok := diff.(protocol.FileDiff); err != nil || !ok || d != (protocol.FileDiff{Path: "a.go", Patch: "+oi"}) {
		t.Errorf("diff: %+v %v", diff, err)
	}
	asked := len(c.work.paths)
	if _, err := c.s.Changes(ctx, c.Bia, c.share.ID, protocol.ReplyPath("s1"), signedIn); !errors.Is(err, cp.ErrNotFound) || len(c.work.paths) != asked {
		t.Errorf("a resposta do agente não é uma mudança: %v", err)
	}
	if _, err := c.s.Changes(ctx, c.Bia, c.share.ID, protocol.TrialPath, signedIn); !errors.Is(err, cp.ErrNotFound) || len(c.work.paths) != asked {
		t.Errorf("o resultado do teste do blueprint: %v", err)
	}
	c.work.reply = `{"commits":"x"}`
	if err := c.changes(c.Bia); codeOf(err) != SandboxAway {
		t.Errorf("resposta que não se entende: %v", err)
	}
	c.work.err = errors.New("fatal: /home/dev/segredo")
	if err := c.changes(c.Bia); codeOf(err) != SandboxAway || strings.Contains(err.Error(), "segredo") {
		t.Errorf("a falha da sandbox: %v", err)
	}
}

func TestAnexosDeQuemAcompanha(t *testing.T) {
	c := newPartsScene(t)
	c.give(false, true)
	c.must(c.shown(c.Bia))
	file, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota.txt", signedIn)
	c.must(err)
	data, _ := io.ReadAll(file.Body)
	file.Close()
	if string(data) != "oi!" || file.Size != 3 || file.Name != "nota.txt" {
		t.Errorf("baixado: %q %+v", data, file)
	}
	at := sbx + "/main/" + born.UTC().Format(time.RFC3339)
	if want := []string{at, at + "/nota.txt"}; !slices.Equal(c.files.asked, want) { // a sessão vem do convite
		t.Errorf("pedido à sandbox: %v", c.files.asked)
	}
	if n := strings.Count(c.audited(), `Bia session.attachment_download sessão=main dono=ana@x.com arquivo="nota.txt"`); n != 1 {
		t.Errorf("auditoria:\n%s", c.audited())
	}
	if _, err := c.s.Download(ctx, c.Bia, c.share.ID, "../x", signedIn); !errors.Is(err, cp.ErrNotFound) || len(c.files.asked) != 2 {
		t.Errorf("fora da pasta: %v %v", err, c.files.asked)
	}
	for want, failure := range map[string]error{SandboxOutdated: cp.ErrSandboxOutdated, SandboxAway: errors.New("caiu")} {
		c.files.err = failure
		_, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota.txt", signedIn)
		if codeOf(err) != want || codeOf(c.shown(c.Bia)) != want {
			t.Errorf("%v: %v", failure, err)
		}
	}
	c.files.err = cp.ErrNotFound
	if _, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota.txt", signedIn); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("anexo que não existe: %v", err)
	}
	if strings.Count(c.audited(), "attachment_download") != 1 {
		t.Error("registrou um download que não houve")
	}
}

// Tirar o acesso enquanto a sandbox responde: a resposta pronta não é entregue.
func TestRespostaProntaDepoisDoFimNaoSai(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, true)
	c.files.opening = func() { c.give(true, false) }
	if _, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota.txt", signedIn); !errors.Is(err, PartOff) {
		t.Errorf("download: %v", err)
	}
	if strings.Contains(c.audited(), "attachment_download") {
		t.Error("registrou um download que não saiu")
	}
}

func TestQuemLigaUmaPermissao(t *testing.T) {
	c := newPartsScene(t)
	all := AccessRequest{ShareID: c.share.ID, Changes: new(true), Attachments: new(true)}
	for name, user := range map[string]cp.User{"convidada": c.Bia, "administrador e maintainer": c.Admin, "de fora": c.duda} {
		if err := c.s.SetAccess(ctx, user, sbx, "main", all); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	token := c.Ana
	token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	if err := c.s.SetAccess(ctx, token, sbx, "main", all); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de API: %v", err)
	}
	for name, r := range map[string]struct {
		session string
		req     AccessRequest
		want    error
	}{
		"ninguém":            {"main", AccessRequest{Changes: new(true)}, cp.ErrInvalidInput},
		"os dois":            {"main", AccessRequest{ShareID: c.share.ID, TeamID: "web"}, cp.ErrInvalidInput},
		"outra sessão":       {"outra", all, cp.ErrNotFound},
		"nada a mudar":       {"main", AccessRequest{ShareID: c.share.ID}, cp.ErrInvalidInput},
		"convite sem dono":   {"main", AccessRequest{ShareID: "shr-nao", Changes: new(true)}, cp.ErrNotFound},
		"time sem convidado": {"main", AccessRequest{TeamID: "web", Changes: new(true)}, cp.ErrNotFound}, // ela veio pelo nome
	} {
		if err := c.s.SetAccess(ctx, c.Ana, sbx, r.session, r.req); !errors.Is(err, r.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A política diz o que se pode oferecer; o resto continua podendo mudar.
	c.policy(cp.Sharing{}, cp.Sharing{Changes: new(false)})
	for name, req := range map[string]AccessRequest{
		"anexos, que vêm desligados": {ShareID: c.share.ID, Attachments: new(true)}, "mudanças, que o time desligou": {ShareID: c.share.ID, Changes: new(true)},
	} {
		if err := c.s.SetAccess(ctx, c.Ana, sbx, "main", req); codeOf(err) != PartNotOffered {
			t.Errorf("%s: %v", name, err)
		}
	}
	c.give(false, false)
	c.pass(2 * time.Hour)
	if err := c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{ShareID: c.share.ID, Changes: new(false)}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("convite vencido: %v", err)
	}
	for _, method := range []string{"GetSandbox", "SessionShares", "GetUser", "SetSharePart"} {
		c := newPartsScene(t)
		c.db.Fail(method)
		if err := c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{ShareID: c.share.ID, Changes: new(true)}); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("sem %s: %v", method, err)
		}
	}
}

// Ligar para o time alcança quem veio por ele, e não quem foi convidado pelo nome.
func TestPermissaoParaOTime(t *testing.T) {
	c := newPartsScene(t)
	c.must(c.Store.AddMember(ctx, "web", c.duda.ID, cp.TeamMember))
	made, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web", Seconds: 3600})
	c.must(err)
	c.must(c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{TeamID: "web", Changes: new(true)}))
	list, err := c.list(c.Ana, sbx, "main")
	c.must(err)
	if len(made) != 2 || len(list) != 2 {
		t.Fatalf("convites: %+v", list)
	}
	for _, o := range list {
		if o.ByName != (o.Name == "Bia") || o.Changes == o.ByName || o.Attachments {
			t.Errorf("%s: %+v", o.Name, o)
		}
	}
	if log := c.audited(); strings.Count(log, "access_on") != 1 || !strings.Contains(log, "Ana session.access_on sessão=main com=duda@x.com acesso=mudanças") {
		t.Errorf("auditoria:\n%s", log)
	}
}

// Convidar de novo mantém o que está ligado, e a troca de uma permissão não mexe na tela
// nem na outra.
func TestDesligarUmaPermissao(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, true)
	c.give(true, true) // de novo, não registra
	screen, reads := c.open(c.Bia, c.share.ID), c.reading()
	if again := c.invite("bia@x.com"); !again.Changes || !again.Attachments {
		t.Errorf("convite refeito: %+v", again)
	}
	if list, err := c.list(c.Ana, sbx, "main"); err != nil || !list[0].Watching {
		t.Errorf("presença: %+v %v", list, err)
	}
	c.give(true, false)
	c.ended(reads[cp.ShareAttachments], PartOff)
	c.alive(reads[cp.ShareChanges])
	c.give(false, false)
	c.ended(reads[cp.ShareChanges], PartOff)
	c.alive(screen)
	screen.Close()
	if list, err := c.list(c.Ana, sbx, "main"); err != nil || list[0].Watching {
		t.Errorf("ler não é ver a tela: %+v %v", list, err)
	}
	log := c.audited()
	for _, what := range []string{"mudanças", "anexos"} {
		for _, action := range []string{"on", "off"} {
			if n := strings.Count(log, "Ana session.access_"+action+" sessão=main com=bia@x.com acesso="+what); n != 1 {
				t.Errorf("access_%s de %s, %d vezes:\n%s", action, what, n, log)
			}
		}
	}
}

// cuts é tudo o que tira o acesso às mudanças e aos anexos, um caso por regra.
var cuts = map[string]struct {
	why Reason
	do  func(c *partsScene)
	// kept diz que o convite fica: só a permissão acabou.
	kept bool
}{
	"a dona encerra o convite": {why: Revoked, do: func(c *partsScene) { c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{ID: c.share.ID})) }},
	"a dona encerra todos":     {why: Revoked, do: func(c *partsScene) { c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{Session: "main"})) }},
	"a dona tira a permissão": {why: PartOff, kept: true, do: func(c *partsScene) {
		c.must(c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{ShareID: c.share.ID, Changes: new(false), Attachments: new(false), PreviewPort: new(0)}))
	}},
	"o prazo vence":              {why: Expired, do: func(c *partsScene) { c.pass(time.Hour) }},
	"a convidada sai do time":    {why: Lost, do: func(c *partsScene) { c.must(c.Store.RemoveMember(ctx, "web", c.Bia.ID)) }},
	"a dona sai do time":         {why: Lost, do: func(c *partsScene) { c.must(c.Store.RemoveMember(ctx, "web", c.Ana.ID)) }},
	"apagam o time":              {why: Lost, do: func(c *partsScene) { c.must(c.Store.DeleteTeam(ctx, "web")) }},
	"bloqueiam a convidada":      {why: Lost, do: func(c *partsScene) { c.must(c.Store.SetUserAccess(ctx, c.Bia.ID, cp.RoleDev, true)) }},
	"bloqueiam a dona":           {why: Lost, do: func(c *partsScene) { c.must(c.Store.SetUserAccess(ctx, c.Ana.ID, cp.RoleDev, true)) }},
	"a sandbox muda de dono":     {why: Lost, do: func(c *partsScene) { c.moved.owner = c.Admin.ID }},
	"a sandbox muda de time":     {why: Lost, do: func(c *partsScene) { c.moved.team = new("outro") }},
	"a sandbox sai do time":      {why: PartOff, kept: true, do: func(c *partsScene) { c.moved.team = new("") }},
	"a organização desliga tudo": {why: Lost, do: func(c *partsScene) { c.policy(cp.Sharing{Watch: new(false)}, cp.Sharing{}) }},
	"a organização desliga cada uma": {why: PartOff, kept: true, do: func(c *partsScene) {
		c.policy(cp.Sharing{Changes: new(false), Attachments: new(false), Preview: new(false)}, cp.Sharing{})
	}},
	"o time desliga cada uma": {why: PartOff, kept: true, do: func(c *partsScene) {
		c.policy(cp.Sharing{Attachments: new(true), Preview: new(true)}, cp.Sharing{Changes: new(false), Attachments: new(false), Preview: new(false)})
	}},
	"a sandbox suspende": {why: SessionEnded, do: func(c *partsScene) {
		c.must(c.Store.UpdateSandbox(ctx, sbx, cp.StateRunning, cp.StateSuspending, "", ""))
	}},
	"a sessão é encerrada": {why: SessionEnded, do: func(c *partsScene) { c.must(c.s.EndSession(ctx, sbx, "main")) }},
}

// moved é a sandbox como outro caminho a deixou: nenhuma rota de hoje troca o dono.
type moved struct {
	Store
	owner string
	team  *string
}

func (m *moved) GetSandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	sb, err := m.Store.GetSandbox(ctx, id)
	if m.owner != "" {
		sb.OwnerID = m.owner
	}
	if m.team != nil {
		sb.TeamID = *m.team
	}
	return sb, err
}

// restart é a plataforma que caiu e voltou: outro serviço, com o mesmo banco.
func (c *partsScene) restart() {
	now := c.s.now
	c.s = New(c.moved, c.Svc, c.live, &c.typist, &c.files, cptest.QuietLog())
	c.s.now = now
	c.s.UsePreview()
}

func (c *partsScene) refused(why string, kept bool) {
	c.Helper()
	for what, err := range map[string]error{"mudanças": c.changes(c.Bia), "anexos": c.shown(c.Bia)} {
		if kept && codeOf(err) != PartNotGiven || !kept && !errors.Is(err, cp.ErrNotFound) {
			c.Errorf("%s, %s: %v", why, what, err)
		}
	}
}

func (c *partsScene) nothingGiven() {
	c.Helper()
	shares, err := c.Store.SessionShares(ctx, cp.ShareFilter{})
	c.must(err)
	for _, o := range shares {
		if slices.ContainsFunc(cp.ShareParts, o.Gives) {
			c.Errorf("a permissão ficou: %+v", o)
		}
	}
}

// Cada fim derruba na hora o que está aberto, e desfazê-lo não devolve o acesso.
func TestOQueCortaMudancasEAnexos(t *testing.T) {
	for name, cut := range cuts {
		t.Run(name, func(t *testing.T) {
			c := newPartsScene(t)
			c.give(true, true)
			reads := c.reading()
			c.must(c.s.Refresh(ctx))
			for _, w := range reads {
				c.alive(w)
			}
			cut.do(c)
			c.s.Recheck(ctx) // o que quem muda acesso, times ou política chama
			for _, w := range reads {
				c.ended(w, cut.why)
			}
			c.refused("depois do fim", cut.kept)
			c.nothingGiven()
			*c.moved = moved{Store: c.db}
			c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{Attachments: new(true), Preview: new(true)}}}))
			if err := c.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web"}); err != nil && !errors.Is(err, cp.ErrNotFound) {
				t.Fatal(err)
			}
			c.refused("desfeito", cut.kept)
		})
	}
}

// O mesmo fim com a plataforma fora do ar: a leitura caiu com ela, e quando volta o acesso
// não vale mais, antes mesmo da primeira conferência.
func TestCorteComAPlataformaForaDoAr(t *testing.T) {
	for name, cut := range cuts {
		t.Run(name, func(t *testing.T) {
			c := newPartsScene(t)
			c.give(true, true)
			cut.do(c)
			c.restart()
			c.refused("ao voltar", cut.kept)
			c.must(c.s.Refresh(ctx))
			c.nothingGiven()
			c.refused("depois da conferência", cut.kept)
		})
	}
}

// E com o banco fora do ar: nada novo abre, e o que está aberto cai em até um minuto. O que
// não acabou volta a abrir quando ele responde.
func TestSemOBancoALeituraFecha(t *testing.T) {
	for _, method := range []string{"SessionShares", "GetSandbox", "GetUser", "Organization"} {
		t.Run(method, func(t *testing.T) {
			c := newPartsScene(t)
			c.give(true, true)
			reads := c.reading()
			c.db.Fail(method)
			for what, err := range map[string]error{"mudanças": c.changes(c.Bia), "anexos": c.shown(c.Bia)} {
				if !errors.Is(err, storetest.ErrInjected) {
					t.Errorf("%s: %v", what, err)
				}
			}
			c.pass(61 * time.Second)
			_ = c.s.Refresh(ctx)
			for _, w := range reads {
				c.ended(w, Unavailable)
			}
			c.db.Fail()
			if a, b := c.changes(c.Bia), c.shown(c.Bia); a != nil || b != nil {
				t.Errorf("com o banco de volta: %v / %v", a, b)
			}
		})
	}
	// A permissão que não pôde ser apagada não segura quem lia, nem abre outra leitura.
	c := newPartsScene(t)
	c.give(true, true)
	reads := c.reading()
	c.policy(cp.Sharing{Changes: new(false)}, cp.Sharing{})
	c.db.Fail("SetSharePart")
	if err := c.s.Refresh(ctx); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("a falha precisa aparecer: %v", err)
	}
	for _, w := range reads {
		c.ended(w, PartOff)
	}
	c.refused("sem poder apagar", true)
	// Sem contato com a sandbox, não dá para saber se a sessão é a mesma.
	c.db.Fail()
	c.live.err = errors.New("Relay fora do ar")
	if err := c.changes(c.Bia); !errors.Is(err, Unavailable) {
		t.Errorf("sem o Relay: %v", err)
	}
}

func TestPrazoELoginFechamALeitura(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, true)
	c.pass(time.Hour - 50*time.Millisecond)
	for _, w := range c.reading() {
		c.ended(w, Expired) // sozinha, sem conferência
	}
	c = newPartsScene(t)
	c.give(true, true)
	w, _, err := c.s.read(ctx, c.Bia, c.share.ID, cp.ShareAttachments, func(context.Context) error { return cp.ErrLoginEnded })
	c.must(err)
	defer w.Close()
	c.must(c.s.Refresh(ctx))
	c.ended(w, SignedOut)
}

func TestLeiturasAoMesmoTempo(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, true)
	c.open(c.Bia, c.share.ID)
	open := []*Watch{}
	for range maxReads {
		w, _, err := c.s.read(ctx, c.Bia, c.share.ID, cp.ShareAttachments, signedIn)
		c.must(err)
		open = append(open, w)
	}
	if err := c.changes(c.Bia); !errors.Is(err, TooManyReads) {
		t.Errorf("uma a mais: %v", err)
	}
	open[0].Close()
	c.must(c.changes(c.Bia))
	for range maxWindows - 1 { // ler não gasta janelas da tela
		c.open(c.Bia, c.share.ID)
	}
}
