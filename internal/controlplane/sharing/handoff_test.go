package sharing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

const (
	repo    = "https://git.example.com/acme/loja"
	summary = "Feito: a validação.\nFalta: \"testes\" do marcador-do-resumo."
)

var tip = strings.Repeat("a1", 20)

// vault guarda coisas diferentes para cada pessoa.
type vault struct{}

func (vault) Env(_ context.Context, id string) (map[string]string, error) {
	return map[string]string{"SEGREDO": "variavel-de-" + id}, nil
}
func (vault) VariableValue(context.Context, cp.Variable) (string, bool, error) {
	return "", false, nil
}
func (vault) ConnectionToken(_ context.Context, c cp.Connection) (string, error) {
	return "token-de-" + c.OwnerID, nil
}

// workspace é o que o agentd da sandbox conta.
type workspace struct {
	protocol.Changes
	raw string
	err error
}

func (w *workspace) Workspace(_ context.Context, _, _ string, out any) error {
	if w.err != nil {
		return w.err
	}
	raw := []byte(w.raw)
	if w.raw == "" {
		raw, _ = json.Marshal(w.Changes)
	}
	return json.Unmarshal(raw, out)
}

// inbox junta os avisos.
type inbox struct {
	mu   sync.Mutex
	sent []string
}

func (b *inbox) Notify(_ context.Context, userID, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sent = append(b.sent, userID+" "+text)
	return nil
}

// handoffScene é a cena de sempre, com um branch enviado na sandbox da Ana e uma
// conta de código para cada pessoa.
type handoffScene struct {
	*scene
	work  *workspace
	inbox *inbox
	log   *bytes.Buffer
}

func newHandoffScene(t *testing.T) *handoffScene {
	t.Helper()
	h := &handoffScene{scene: newScene(t), inbox: &inbox{}, log: &bytes.Buffer{}}
	h.work = &workspace{Changes: protocol.Changes{Repo: true, Branch: "login", Sent: &tip, Origin: "https://GIT.example.com" + strings.TrimPrefix(repo, "https://git.example.com") + ".git", Unsent: &protocol.Unsent{}}}
	for _, u := range []cp.User{h.Ana, h.Bia, h.Admin, h.duda} {
		h.connect(u, cp.AllRepos)
	}
	h.edit(func(sb *cp.Sandbox) { sb.RepoURL = repo })
	log := slog.New(slog.NewTextHandler(h.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.db = storetest.NewFaulty(h.Store)
	h.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5, SandboxImage: "img"}, h.db, h.Prov, h.live, vault{})
	h.Svc.UseWorkspace(h.work)
	h.Svc.UseNotifier(h.inbox, "https://app.example.com")
	now := h.s.now
	h.s = New(h.db, h.Svc, h.live, &h.typist, &h.files, log)
	h.s.now = now
	return h
}

func (h *handoffScene) connect(u cp.User, repos cp.RepoRule) {
	h.Helper()
	h.must(h.Store.CreateConnection(ctx, cp.Connection{ID: "con-" + u.ID, OwnerID: u.ID, Provider: cp.ProviderGitLab, Name: "git", BaseURL: "https://git.example.com", Username: u.Name, Repositories: repos}, 0))
}

// edit troca a sandbox da Ana por outra com a mudança.
func (h *handoffScene) edit(change func(*cp.Sandbox)) {
	h.Helper()
	sb, err := h.Store.GetSandbox(ctx, sbx)
	h.must(err)
	h.must(h.Store.DeleteSandbox(ctx, sbx))
	change(&sb)
	h.must(h.Store.CreateSandbox(ctx, sb, cp.Quota{}))
}

func request(email string) HandoffRequest {
	return HandoffRequest{Email: email, Branch: "login", Commit: tip, Summary: summary}
}

func (h *handoffScene) offer(email string) *Offer {
	h.Helper()
	o, err := h.s.OfferHandoff(ctx, h.Ana, sbx, request(email))
	h.must(err)
	return o
}

func (h *handoffScene) received(user cp.User) []ReceivedHandoff {
	h.Helper()
	list, err := h.s.ReceivedHandoffs(ctx, user)
	h.must(err)
	return list
}

func (h *handoffScene) trail() string {
	h.Helper()
	list, err := h.Store.PageAudit(ctx, cp.PageQuery{Limit: 200, Asc: true})
	h.must(err)
	out := []string{}
	for _, a := range list {
		if strings.HasPrefix(a.Action, "sandbox.handoff") {
			out = append(out, a.Actor+" "+a.Action+" "+a.Target+" "+a.Detail)
		}
	}
	return strings.Join(out, "\n")
}

func (h *handoffScene) notices() string {
	h.Svc.Wait()
	h.inbox.mu.Lock()
	defer h.inbox.mu.Unlock()
	return strings.Join(h.inbox.sent, "\n")
}

func TestPassarOTrabalhoAdiante(t *testing.T) {
	h := newHandoffScene(t)
	offer := h.offer(" BIA@x.com ")
	if offer.Name != "Bia" || offer.Commit != tip || !strings.HasPrefix(offer.ID, "hof-") || !offer.ExpiresAt.Equal(offer.CreatedAt.Add(handoffLife)) {
		t.Errorf("oferta: %+v", offer)
	}
	got, err := h.s.Handoff(ctx, h.Ana, sbx)
	if err != nil || got.Blocked != "" || got.Offer == nil || *got.Offer != *offer {
		t.Errorf("como a dona vê: %+v %v", got, err)
	}
	list := h.received(h.Bia)
	if len(list) != 1 || list[0].OwnerName != "Ana" || list[0].Title != "Loja" || list[0].RepoURL != repo || list[0].Summary != summary || fmt.Sprint(list[0].Teams) != "[web]" {
		t.Fatalf("como a Bia vê: %+v", list)
	}
	if raw, _ := json.Marshal(list); strings.Contains(string(raw), sbx) {
		t.Errorf("a oferta conta qual é a sandbox de origem: %s", raw)
	}
	for _, other := range []cp.User{h.Ana, h.Admin, h.duda, {}} {
		if list := h.received(other); len(list) != 0 {
			t.Errorf("%s vê a oferta da Bia", other.Name)
		}
		if _, err := h.s.AcceptHandoff(ctx, other, offer.ID, HandoffAcceptance{}); !errors.Is(err, cp.ErrHandoffGone) {
			t.Errorf("%s aceitou a oferta da Bia: %v", other.Name, err)
		}
		if err := h.s.RefuseHandoff(ctx, other, offer.ID); !errors.Is(err, cp.ErrHandoffGone) {
			t.Errorf("%s recusou a oferta da Bia: %v", other.Name, err)
		}
	}

	sb, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{})
	h.must(err)
	h.Svc.Wait()
	if sb.OwnerID != h.Bia.ID || sb.Branch != "login" || sb.RepoURL != repo || sb.TeamID != "web" || sb.OriginTeam != "web" || sb.Title != "Loja" || sb.AccountTeam != "" {
		t.Errorf("sandbox nova: %+v", sb)
	}
	if _, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{}); !errors.Is(err, cp.ErrHandoffGone) {
		t.Errorf("aceite repetido: %v", err)
	}
	if err := h.s.CancelHandoff(ctx, h.Ana, sbx); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("cancelar depois do aceite: %v", err)
	}
	// Nada da Ana entra na sandbox da Bia, e aceitar não abre a da Ana.
	if len(h.Prov.Specs) != 1 {
		now, _ := h.Store.GetSandbox(ctx, sb.ID)
		t.Fatalf("criadas: %d %s", len(h.Prov.Specs), now.LastError)
	}
	checkSpec(t, h.Prov.Specs[0], h.Ana, h.Bia)
	if _, err := h.Svc.Get(ctx, h.Bia, cp.OpenSandbox, sbx); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a Bia abre a sandbox da Ana: %v", err)
	}
	if source, err := h.Store.GetSandbox(ctx, sbx); err != nil || source.State != cp.StateRunning || source.OwnerID != h.Ana.ID {
		t.Errorf("a sandbox da Ana mudou: %+v %v", source, err)
	}
	if brief, err := h.Svc.Brief(ctx, h.Bia, sb.ID); err != nil || brief.Text != summary || brief.FromName != "Ana" {
		t.Errorf("resumo: %+v %v", brief, err)
	}

	notices, trail := h.notices(), h.trail()
	if !strings.Contains(notices, h.Bia.ID+" *Ana* quer passar") || !strings.Contains(notices, h.Ana.ID+" *Bia* aceitou") {
		t.Errorf("avisos: %s", notices)
	}
	want := "Ana sandbox.handoff " + sbx + " para=bia@x.com branch=login até=" + offer.ExpiresAt.Format(time.RFC3339) + "\n" +
		"Bia sandbox.handoff_accept " + sbx + " para=bia@x.com branch=login\n" +
		"Bia sandbox.handoff_accept " + sb.ID + " de=ana@x.com branch=login"
	if trail != want {
		t.Errorf("auditoria:\n%s\nesperado:\n%s", trail, want)
	}
	// O texto é só de quem oferece e de quem recebe.
	everything, _ := h.Store.PageAudit(ctx, cp.PageQuery{Limit: 200})
	for name, text := range map[string]string{"auditoria": fmt.Sprint(everything), "avisos": notices, "log": h.log.String(), "sandbox": fmt.Sprintf("%+v", sb), "spec": fmt.Sprintf("%+v", h.Prov.Specs)} {
		if strings.Contains(text, "marcador-do-resumo") {
			t.Errorf("o resumo saiu em %s", name)
		}
	}
}

// checkSpec confere que a sandbox foi montada só com o que é de quem recebe.
func checkSpec(t *testing.T, spec provider.Spec, from, to cp.User) {
	t.Helper()
	all := fmt.Sprintf("%+v", spec)
	for _, mine := range []string{from.ID, from.Email, "variavel-de-" + from.ID, sbx} {
		if strings.Contains(all, mine) {
			t.Errorf("a sandbox nova tem %q de quem passou o trabalho: %s", mine, all)
		}
	}
	if spec.OwnerID != to.ID || spec.Env["SEGREDO"] != "variavel-de-"+to.ID || spec.TemplateVolume != "" || spec.LoginVolume != cp.LoginVolume(to.ID) {
		t.Errorf("faltou o que é de quem recebe: %s", all)
	}
}

func TestOQueImpedeOferecer(t *testing.T) {
	no, two := false, protocol.Unsent{Commits: 2}
	empty := ""
	for name, c := range map[string]struct {
		change func(*handoffScene, *HandoffRequest)
		want   error
		code   string
		say    string
	}{
		"política do time":        {func(h *handoffScene, _ *HandoffRequest) { h.policy(cp.Sharing{}, cp.Sharing{Handoff: &no}) }, cp.ErrForbidden, "", "O time não deixa"},
		"política da organização": {func(h *handoffScene, _ *HandoffRequest) { h.policy(cp.Sharing{Handoff: &no}, cp.Sharing{}) }, cp.ErrForbidden, "", "A organização não deixa"},
		"sem repositório":         {func(h *handoffScene, _ *HandoffRequest) { h.edit(func(sb *cp.Sandbox) { sb.RepoURL = "" }) }, cp.ErrConflict, "", "não tem repositório"},
		"de dois times": {func(h *handoffScene, _ *HandoffRequest) {
			h.edit(func(sb *cp.Sandbox) { sb.OriginTeam = cp.ManyTeams })
		}, cp.ErrConflict, "", "mais de um time"},
		"suspensa": {func(h *handoffScene, _ *HandoffRequest) {
			h.edit(func(sb *cp.Sandbox) { sb.State = cp.StateSuspended })
		}, cp.ErrConflict, "", "ligue a sandbox"},
		"e-mail desconhecido": {func(_ *handoffScene, r *HandoffRequest) { r.Email = "ninguem@x.com" }, toReceive.unknown, "", ""},
		"pessoa fora do time": {func(_ *handoffScene, r *HandoffRequest) { r.Email = "duda@x.com" }, toReceive.unknown, "", ""},
		"a própria pessoa":    {func(_ *handoffScene, r *HandoffRequest) { r.Email = "ana@x.com" }, toReceive.own, "", ""},
		"repositório retirado": {func(h *handoffScene, _ *HandoffRequest) {
			h.must(h.Store.SetOrganizationRepos(ctx, cp.AllRepos, cp.RepoRule{Only: []string{"git.example.com/acme/outro"}}))
		}, nil, "", "a organização não deixa"},
		"repositório que o time retirou": {func(h *handoffScene, _ *HandoffRequest) {
			h.must(cptest.SetTeamRepos(ctx, h.Store, "web", cp.RepoRule{Only: []string{"git.example.com/acme/outro"}}))
		}, nil, "", "o time"},
		"credencial no título": {func(h *handoffScene, _ *HandoffRequest) {
			h.edit(func(sb *cp.Sandbox) { sb.Title = "usar glpat-abcdefghijkl" })
		}, cp.ErrInvalidInput, "", "o título da sandbox parece"},
		"variável no título": {func(h *handoffScene, _ *HandoffRequest) {
			h.edit(func(sb *cp.Sandbox) { sb.Title = "é variavel-de-" + h.Ana.ID })
		}, cp.ErrInvalidInput, "", "o título da sandbox tem o valor da variável SEGREDO"},
		"origin num fork":          {func(h *handoffScene, _ *HandoffRequest) { h.work.Origin = "https://git.example.com/ana/loja" }, cp.ErrConflict, "", "não é o repositório desta sandbox"},
		"origin que não se sabe":   {func(h *handoffScene, _ *HandoffRequest) { h.work.Origin = "" }, cp.ErrConflict, "", "não é o repositório desta sandbox"},
		"resumo vazio":             {func(_ *handoffScene, r *HandoffRequest) { r.Summary = " " }, cp.ErrInvalidInput, "", "escreva"},
		"variável no resumo":       {func(h *handoffScene, r *HandoffRequest) { r.Summary = "é variavel-de-" + h.Ana.ID }, cp.ErrInvalidInput, "", "SEGREDO"},
		"sandbox que não responde": {func(h *handoffScene, _ *HandoffRequest) { h.work.err = errors.New("fora") }, cp.ErrConflict, "", "não respondeu"},
		"resposta estranha":        {func(h *handoffScene, _ *HandoffRequest) { h.work.raw = `{"branch":1}` }, cp.ErrConflict, "", "o que mudou"},
		"pasta sem git":            {func(h *handoffScene, _ *HandoffRequest) { h.work.Repo = false }, cp.ErrConflict, "", "pasta de trabalho"},
		"agentd antigo":            {func(h *handoffScene, _ *HandoffRequest) { h.work.Sent = nil }, cp.ErrConflict, "", "versão anterior"},
		"branch não enviado":       {func(h *handoffScene, _ *HandoffRequest) { h.work.Sent = &empty }, nil, BranchNotSent, "envie-o"},
		"sem branch":               {func(h *handoffScene, _ *HandoffRequest) { h.work.Branch = "HEAD" }, nil, BranchNotSent, "crie um"},
		"branch trocado":           {func(h *handoffScene, _ *HandoffRequest) { h.work.Branch = "outro" }, nil, BranchChanged, ""},
		"branch que andou":         {func(_ *handoffScene, r *HandoffRequest) { r.Commit = strings.Repeat("b", 40) }, nil, BranchChanged, ""},
		"branch com nome ruim":     {func(h *handoffScene, r *HandoffRequest) { h.work.Branch, r.Branch = "-x", "-x" }, cp.ErrInvalidInput, "", "nome do branch"},
		"falta enviar":             {func(h *handoffScene, _ *HandoffRequest) { h.work.Unsent = &two }, nil, UnsentWork, "só existe nesta sandbox"},
		"não se sabe o que falta":  {func(h *handoffScene, _ *HandoffRequest) { h.work.Unsent = nil }, nil, UnsentWork, "não foi possível conferir"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandoffScene(t)
			req := request("bia@x.com")
			c.change(h, &req)
			_, err := h.s.OfferHandoff(ctx, h.Ana, sbx, req)
			refusal, _ := errors.AsType[*Refusal](err)
			if err == nil || c.want != nil && !errors.Is(err, c.want) || c.code != "" && (refusal == nil || refusal.Code != c.code) || !strings.Contains(err.Error(), c.say) {
				t.Errorf("recusa: %v", err)
			}
			if left, _ := h.Store.Handoffs(ctx, cp.HandoffFilter{}); len(left) != 0 || h.notices() != "" || h.trail() != "" {
				t.Error("a recusa deixou rastro")
			}
		})
	}
	// Quem confirma passa, sem a plataforma dizer que estava tudo enviado.
	for _, unsent := range []*protocol.Unsent{nil, &two} {
		h := newHandoffScene(t)
		h.work.Unsent = unsent
		req := request("bia@x.com")
		req.LeaveUnsent = true
		if _, err := h.s.OfferHandoff(ctx, h.Ana, sbx, req); err != nil {
			t.Errorf("com a confirmação: %v", err)
		}
	}
}

func TestSoADonaPassaAdiante(t *testing.T) {
	h := newHandoffScene(t)
	h.offer("bia@x.com")
	for _, user := range []cp.User{h.Bia, h.Admin, h.duda} {
		_, seen := h.s.Handoff(ctx, user, sbx)
		_, offered := h.s.OfferHandoff(ctx, user, sbx, request("ana@x.com"))
		for what, err := range map[string]error{"ver": seen, "oferecer": offered, "cancelar": h.s.CancelHandoff(ctx, user, sbx)} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s conseguiu %s: %v", user.Name, what, err)
			}
		}
	}
	// Uma oferta por sandbox, até ela ser cancelada.
	_, err := h.s.OfferHandoff(ctx, h.Ana, sbx, request("ops@x.com"))
	if refusal, _ := errors.AsType[*Refusal](err); refusal == nil || refusal.Code != HandoffPending {
		t.Errorf("segunda oferta: %v", err)
	}
	h.must(h.s.CancelHandoff(ctx, h.Ana, sbx))
	if len(h.received(h.Bia)) != 0 || !strings.Contains(h.trail(), "Ana sandbox.handoff_cancel "+sbx+" para=bia@x.com branch=login") {
		t.Errorf("depois de cancelar: %s", h.trail())
	}
	// Quem administra a plataforma recebe como qualquer pessoa.
	offer := h.offer("ops@x.com")
	h.must(h.s.RefuseHandoff(ctx, h.Admin, offer.ID))
	if !strings.Contains(h.notices(), h.Ana.ID+" *Ops* recusou") || !strings.Contains(h.trail(), "Ops sandbox.handoff_refuse") {
		t.Errorf("recusa: %s\n%s", h.notices(), h.trail())
	}
	if err := h.s.RefuseHandoff(ctx, h.Admin, offer.ID); !errors.Is(err, cp.ErrHandoffGone) {
		t.Errorf("recusa repetida: %v", err)
	}
	h.must(h.Store.SetUserAccess(ctx, h.Bia.ID, cp.RoleAuditor, false))
	if _, err := h.s.OfferHandoff(ctx, h.Ana, sbx, request("bia@x.com")); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "só audita") {
		t.Errorf("oferta a quem só audita: %v", err)
	}
}

// Uma recusa de quem cria mantém a oferta: a pessoa resolve e tenta de novo.
func TestAceiteRecusadoMantemAOferta(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*handoffScene)
		req    HandoffAcceptance
		want   error
	}{
		"blueprint que não existe": {nil, HandoffAcceptance{Blueprint: "outro"}, cp.ErrInvalidInput},
		"conta que não é dela":     {nil, HandoffAcceptance{ConnectionID: "con-x"}, nil},
		"tamanho que não existe":   {nil, HandoffAcceptance{Size: "enorme"}, cp.ErrInvalidInput},
		"outro time":               {nil, HandoffAcceptance{TeamID: "outro"}, cp.ErrInvalidInput},
		"repositório que a conta dela não deixa": {func(h *handoffScene) {
			h.must(h.Store.DeleteConnection(ctx, "con-"+h.Bia.ID))
			h.connect(h.Bia, cp.RepoRule{Only: []string{"git.example.com/acme/outro"}})
		}, HandoffAcceptance{}, nil},
		"limite de sandboxes": {func(h *handoffScene) {
			for i := range 5 {
				h.must(h.Store.CreateSandbox(ctx, cp.Sandbox{ID: fmt.Sprint("sbx-b", i), OwnerID: h.Bia.ID, Blueprint: "linux-claude", State: cp.StateSuspended}, cp.Quota{}))
			}
		}, HandoffAcceptance{}, cp.ErrConflict},
		"falha do banco": {func(h *handoffScene) { h.db.Fail("AcceptHandoff") }, HandoffAcceptance{}, storetest.ErrInjected},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandoffScene(t)
			offer := h.offer("bia@x.com")
			before, _ := h.Store.ListSandboxes(ctx, cp.Reach{All: true})
			if c.change != nil {
				c.change(h)
				before, _ = h.Store.ListSandboxes(ctx, cp.Reach{All: true})
			}
			_, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, c.req)
			if err == nil || c.want != nil && !errors.Is(err, c.want) || errors.Is(err, cp.ErrNotFound) {
				t.Errorf("recusa: %v", err)
			}
			after, _ := h.Store.ListSandboxes(ctx, cp.Reach{All: true})
			if len(h.received(h.Bia)) != 1 || len(after) != len(before) || strings.Contains(h.notices(), "aceitou") || strings.Contains(h.trail(), "accept") {
				t.Errorf("a recusa gastou a oferta ou deixou uma sandbox: %d %d", len(before), len(after))
			}
		})
	}
}

// Uma imagem que as regras impedem recusa o aceite antes de gravar qualquer coisa: a
// oferta continua, com o motivo para quem aceita, e serve quando a imagem voltar a valer.
func TestAceiteComImagemImpedida(t *testing.T) {
	h := newHandoffScene(t)
	offer := h.offer("bia@x.com")
	_, _, err := h.Blueprints.Update(ctx, h.Admin, "linux-claude", blueprints.UpdateRequest{Devcontainer: `{"name":"Linux","image":"example.com/dev:1"}`})
	h.must(err)
	rule := func(unverified bool) {
		org, err := h.Store.Organization(ctx)
		h.must(err)
		org.Policy.Blueprints.Unverified = &unverified
		h.must(h.Store.SetOrganization(ctx, org))
	}
	rule(true)
	before, _ := h.Store.ListSandboxes(ctx, cp.Reach{All: true})
	_, err = h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{Blueprint: "linux-claude"})
	if refusal, ok := errors.AsType[*cp.ImageError](err); !ok || refusal.Code != cp.ImageUnverified || !strings.Contains(refusal.Message, "não está verificada") {
		t.Fatalf("recusa: %v", err)
	}
	after, _ := h.Store.ListSandboxes(ctx, cp.Reach{All: true})
	if len(h.received(h.Bia)) != 1 || len(after) != len(before) || strings.Contains(h.notices(), "aceitou") || strings.Contains(h.trail(), "accept") {
		t.Fatalf("a recusa gastou a oferta ou deixou uma sandbox: %d %d", len(before), len(after))
	}
	rule(false)
	sb, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{Blueprint: "linux-claude"})
	h.must(err)
	if got := cptest.WaitState(t, h.Env, sb.ID, cp.StateRunning); len(h.received(h.Bia)) != 0 {
		t.Fatalf("aceita, a oferta acaba: %+v", got)
	}
}

// O que é de um time não sai dele no aceite.
func TestTimeDaSandboxNova(t *testing.T) {
	yes := true
	for name, c := range map[string]struct {
		team, origin, account string
		outside               bool
		to, choice            string
		teams                 string
		wantTeam, wantOrigin  string
		refused               bool
	}{
		"do time":                          {team: "web", to: "bia", teams: "[web]", wantTeam: "web", wantOrigin: "web"},
		"do time, com conta dele":          {team: "web", account: "web", to: "bia", teams: "[web]", wantTeam: "web", wantOrigin: "web"},
		"pessoal":                          {to: "bia", teams: "[]"},
		"pessoal, posta no time":           {to: "bia", choice: "web", teams: "[]", wantTeam: "web"},
		"pessoal, com conteúdo do time":    {origin: "web", to: "bia", teams: "[ web]", wantOrigin: "web"},
		"com conteúdo do time, posta nele": {origin: "web", to: "bia", choice: "web", teams: "[ web]", wantTeam: "web", wantOrigin: "web"},
		"de fora do time":                  {team: "web", outside: true, to: "duda", teams: "[]", wantOrigin: "web"},
		"de fora, posta num time":          {team: "web", outside: true, to: "duda", choice: "web", teams: "[]", refused: true},
		"de fora, com conteúdo do time":    {origin: "web", outside: true, to: "duda", teams: "[]", wantOrigin: "web"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandoffScene(t)
			h.edit(func(sb *cp.Sandbox) { sb.TeamID, sb.OriginTeam, sb.AccountTeam = c.team, c.origin, c.account })
			if c.outside {
				h.policy(cp.Sharing{OutsideTeam: &yes}, cp.Sharing{})
			}
			offer := h.offer(c.to + "@x.com")
			to := map[string]cp.User{"bia": h.Bia, "duda": h.duda}[c.to]
			if list := h.received(to); len(list) != 1 || fmt.Sprint(list[0].Teams) != c.teams {
				t.Fatalf("times para escolher: %+v", list)
			}
			sb, err := h.s.AcceptHandoff(ctx, to, offer.ID, HandoffAcceptance{TeamID: c.choice})
			if c.refused != errors.Is(err, cp.ErrInvalidInput) || !c.refused && err != nil {
				t.Fatalf("aceite: %v", err)
			}
			if sb.TeamID != c.wantTeam || sb.OriginTeam != c.wantOrigin || sb.AccountTeam != c.account {
				t.Errorf("time %q, origem %q, conta %q", sb.TeamID, sb.OriginTeam, sb.AccountTeam)
			}
		})
	}
}

// lostRead é o banco que cai logo depois de gravar o aceite.
type lostRead struct{ *storetest.Faulty }

func (l lostRead) AcceptHandoff(ctx context.Context, id string, now time.Time, sb cp.Sandbox, brief cp.SandboxBrief, quota cp.Quota) error {
	err := l.Faulty.AcceptHandoff(ctx, id, now, sb, brief, quota)
	l.Fail("GetSandbox")
	return err
}

// O aceite gravado fica registrado e avisado, mesmo que não dê para ler a sandbox.
func TestAceiteGravadoSemLeitura(t *testing.T) {
	h := newHandoffScene(t)
	h.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5, SandboxImage: "img"}, lostRead{h.db}, h.Prov, h.live, vault{})
	h.Svc.UseWorkspace(h.work)
	h.Svc.UseNotifier(h.inbox, "https://app.example.com")
	h.s.audit = h.Svc
	offer := h.offer("bia@x.com")
	sb, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{})
	h.db.Fail()
	if err != nil || sb.ID == "" || sb.OwnerID != h.Bia.ID || sb.CreatedAt.IsZero() {
		t.Fatalf("aceite: %+v %v", sb, err)
	}
	if !strings.Contains(h.trail(), "Bia sandbox.handoff_accept "+sbx) || !strings.Contains(h.trail(), "Bia sandbox.handoff_accept "+sb.ID) || !strings.Contains(h.notices(), "aceitou") {
		t.Errorf("sem registro: %s\n%s", h.trail(), h.notices())
	}
}

// Apagar a origem registra o fim da oferta antes de o banco a levar junto; suspender
// não a encerra.
func TestApagarAOrigemRegistraOFim(t *testing.T) {
	h := newHandoffScene(t)
	h.Svc.UseSharing(h.s.EndSession)
	h.offer("bia@x.com")
	_, err := h.Svc.Suspend(ctx, h.Ana, sbx)
	h.must(err)
	h.Svc.Wait()
	if len(h.received(h.Bia)) != 1 {
		t.Error("suspender encerrou a oferta")
	}
	h.must(h.Svc.Delete(ctx, h.Ana, sbx))
	h.Svc.Wait()
	h.must(h.s.Refresh(ctx))
	if n := strings.Count(h.trail(), "sandbox.handoff_end "+sbx+" para=bia@x.com branch=login motivo="+string(handoffGone)); n != 1 {
		t.Errorf("auditoria: %s", h.trail())
	}
}

func TestFimDeUmaOferta(t *testing.T) {
	no := false
	for name, c := range map[string]struct {
		end func(*handoffScene)
		// why vazio é a oferta que o banco apagou.
		why handoffEnd
	}{
		"prazo":                   {func(h *handoffScene) { h.pass(handoffLife) }, handoffExpired},
		"política desligada":      {func(h *handoffScene) { h.policy(cp.Sharing{Handoff: &no}, cp.Sharing{}) }, handoffLost},
		"quem recebe bloqueada":   {func(h *handoffScene) { h.must(h.Store.SetUserAccess(ctx, h.Bia.ID, cp.RoleDev, true)) }, handoffLost},
		"quem recebe audita":      {func(h *handoffScene) { h.must(h.Store.SetUserAccess(ctx, h.Bia.ID, cp.RoleAuditor, false)) }, handoffLost},
		"quem ofereceu bloqueada": {func(h *handoffScene) { h.must(h.Store.SetUserAccess(ctx, h.Ana.ID, cp.RoleDev, true)) }, handoffLost},
		"sandbox sendo apagada": {func(h *handoffScene) {
			h.must(h.Store.UpdateSandbox(ctx, sbx, cp.StateRunning, cp.StateDeleting, "", ""))
		}, handoffGone},
		"sandbox apagada": {func(h *handoffScene) { h.must(h.Store.DeleteSandbox(ctx, sbx)) }, ""},
		"saída do time": {func(h *handoffScene) {
			left := h.s.Leaving(ctx, "web", h.Bia.ID)
			h.must(h.Store.RemoveMember(ctx, "web", h.Bia.ID))
			left(ctx)
		}, handoffLost},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandoffScene(t)
			offer := h.offer("bia@x.com")
			c.end(h)
			// Antes mesmo de a conferência passar, ela já não vale.
			if list := h.received(h.Bia); len(list) != 0 {
				t.Errorf("ainda aparece: %+v", list)
			}
			if _, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{}); !errors.Is(err, cp.ErrHandoffGone) {
				t.Errorf("aceite: %v", err)
			}
			h.must(h.s.Refresh(ctx))
			h.must(h.s.Refresh(ctx))
			if left, _ := h.Store.Handoffs(ctx, cp.HandoffFilter{}); len(left) != 0 {
				t.Errorf("continua guardada: %+v", left)
			}
			if n := strings.Count(h.trail(), "sandbox.handoff_end "+sbx+" para=bia@x.com branch=login motivo="+string(c.why)); c.why != "" && n != 1 {
				t.Errorf("auditoria: %s", h.trail())
			}
			if strings.Contains(h.notices(), "venceu") != (c.why == handoffExpired) {
				t.Errorf("avisos: %s", h.notices())
			}
		})
	}
	// Suspender não encerra: o branch está no servidor de código.
	h := newHandoffScene(t)
	offer := h.offer("bia@x.com")
	h.must(h.Store.UpdateSandbox(ctx, sbx, cp.StateRunning, cp.StateSuspended, "", ""))
	h.must(h.s.Refresh(ctx))
	if _, err := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{}); err != nil {
		t.Errorf("com a origem suspensa: %v", err)
	}
	// A vencida não ocupa o lugar de uma nova, mesmo antes da conferência.
	h = newHandoffScene(t)
	h.offer("bia@x.com")
	h.pass(handoffLife)
	if got, err := h.s.Handoff(ctx, h.Ana, sbx); err != nil || got.Offer != nil {
		t.Errorf("a vencida como a dona vê: %+v %v", got, err)
	}
	h.offer("ops@x.com")
}

// Sem conseguir conferir, nada é liberado e nada é apagado.
func TestFalhaAoConferirNaoLibera(t *testing.T) {
	h := newHandoffScene(t)
	offer := h.offer("bia@x.com")
	for _, method := range []string{"Handoffs", "GetSandbox", "GetUser", "GetTeam", "Organization"} {
		h.db.Fail(method)
		_, seen := h.s.Handoff(ctx, h.Ana, sbx)
		_, received := h.s.ReceivedHandoffs(ctx, h.Bia)
		_, accepted := h.s.AcceptHandoff(ctx, h.Bia, offer.ID, HandoffAcceptance{})
		for what, err := range map[string]error{"ver": seen, "receber": received, "aceitar": accepted, "conferir": h.s.Refresh(ctx)} {
			if !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s sem %s: %v", what, method, err)
			}
		}
		h.db.Fail()
		if len(h.received(h.Bia)) != 1 {
			t.Fatalf("sem %s, a oferta sumiu", method)
		}
	}
	h.db.Fail("DeleteHandoffs")
	if err := h.s.CancelHandoff(ctx, h.Ana, sbx); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("cancelar: %v", err)
	}
	if err := h.s.RefuseHandoff(ctx, h.Bia, offer.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("recusar: %v", err)
	}
	h.pass(handoffLife)
	if err := h.s.Refresh(ctx); !errors.Is(err, storetest.ErrInjected) || strings.Contains(h.notices()+h.trail(), "venceu") {
		t.Errorf("vencer sem apagar: %v", err)
	}
	h.db.Fail()
	h.must(h.s.Refresh(ctx))
	h.db.Fail("PutHandoff")
	if _, err := h.s.OfferHandoff(ctx, h.Ana, sbx, request("bia@x.com")); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("oferecer: %v", err)
	}
	h.db.Fail("Handoffs")
	h.s.Leaving(ctx, "web", h.Bia.ID)(ctx)
	if !strings.Contains(h.log.String(), "ofertas do time") {
		t.Errorf("log: %s", h.log)
	}
}
