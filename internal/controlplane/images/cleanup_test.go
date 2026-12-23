package images_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

const day = 24 * time.Hour

// cleaner é um control plane com uma imagem que nada usa.
func cleaner(t *testing.T, mode string) *env {
	t.Helper()
	e := setup(t)
	e.prov.Size = 5e6
	e.prov.Push("remote-agents/sandbox:v1", cptest.DigestOf("plataforma")) // divide a base com as outras
	e.prov.Push(oldImage, cptest.DigestOf(oldImage))
	if mode != cp.CleanupOff {
		e.configure(t, cp.CleanupReport)
		e.clean(t)
	}
	if mode == cp.CleanupDelete {
		e.configure(t, mode)
	}
	return e
}

func (e *env) configure(t *testing.T, mode string) {
	t.Helper()
	if err := e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: mode}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) clean(t *testing.T) {
	t.Helper()
	if err := e.Images.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (e *env) after(t *testing.T, wait time.Duration) {
	t.Helper()
	e.now = e.now.Add(wait)
	e.clean(t)
}

func (e *env) cleanup(t *testing.T) images.Cleanup {
	t.Helper()
	c, err := e.Images.Cleanup(t.Context(), e.Admin)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) listed(t *testing.T) []string {
	t.Helper()
	refs := []string{}
	for _, l := range e.cleanup(t).Leftovers {
		refs = append(refs, l.Ref)
	}
	return refs
}

// Desligada, ela não lê nem apaga nada; só relatando, nunca apaga.
func TestLimpezaRelataAntesDeApagar(t *testing.T) {
	e := cleaner(t, cp.CleanupOff)
	e.after(t, 30*day)
	if c := e.cleanup(t); c.Mode != cp.CleanupOff || !c.Supported || c.WaitDays != 7 || len(c.Leftovers) != 0 || slices.Contains(e.Prov.Calls, "images") {
		t.Fatalf("desligada: %+v", c)
	}
	if err := e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupDelete}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("apagar sem relatório: %v", err)
	}
	e.configure(t, cp.CleanupReport)
	if err := e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupDelete}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("apagar antes da primeira lista: %v", err)
	}
	e.clean(t)
	since := e.now
	e.after(t, 30*day)
	c := e.cleanup(t)
	if len(c.Leftovers) != 1 || c.Leftovers[0].Ref != oldImage || c.Leftovers[0].Bytes != 5e6 || !c.Leftovers[0].Since.Equal(since) || c.Leftovers[0].DeletesAt != nil || c.TotalBytes != 5e6 || !e.exists(t, oldImage) {
		t.Fatalf("só relata: %+v", c)
	}
	// Quem desliga e liga de novo recomeça a contagem.
	e.configure(t, cp.CleanupOff)
	e.configure(t, cp.CleanupReport)
	e.clean(t)
	e.configure(t, cp.CleanupDelete)
	e.after(t, 6*day)
	if at := e.cleanup(t).Leftovers[0].DeletesAt; !e.exists(t, oldImage) || at == nil || !at.Equal(e.now.Add(day)) {
		t.Fatalf("faltava um dia: %v", at)
	}
	e.after(t, day)
	if e.exists(t, oldImage) || len(e.listed(t)) != 0 {
		t.Fatal("sete dias sem uso: ela sai")
	}
	if got := e.audited(t, "images.cleanup"); len(got) != 1 || got[0] != "apagadas=1, MB=5: "+oldImage {
		t.Fatalf("auditoria: %q", got)
	}
	// Quem lê a auditoria vê o que a plataforma apagou.
	page, err := e.Svc.PageAudit(t.Context(), e.Admin, cp.PageQuery{Limit: 200})
	if i := slices.IndexFunc(page, func(a cp.AuditEntry) bool { return a.Action == "images.cleanup" }); err != nil || i < 0 || page[i].DetailHidden {
		t.Fatalf("detalhe da auditoria: %v %v", page, err)
	}
	if got := e.audited(t, "images.cleanup_mode"); len(got) != 4 || !slices.Contains(got, "só relatar → apagar") {
		t.Fatalf("auditoria do modo: %q", got)
	}
	if got := e.audited(t, "images.compact"); len(got) != 0 {
		t.Fatalf("no Docker o disco já voltou: %q", got)
	}
}

// Uma lista por dia, e a que falha tenta de novo antes disso.
func TestLimpezaUmaVezPorDia(t *testing.T) {
	e := cleaner(t, cp.CleanupReport)
	lists := func() int {
		return strings.Count(strings.Join(e.Prov.Calls, "|")+"|", "images|")
	}
	e.after(t, 23*time.Hour)
	if lists() != 1 {
		t.Fatalf("antes de um dia: %d", lists())
	}
	e.Prov.Fail["images"] = errors.New("registry fora: " + strings.Repeat("x", 500))
	e.now = e.now.Add(time.Hour)
	if err := e.Images.Clean(t.Context()); err == nil {
		t.Fatal("a falha aparece na rotina")
	}
	if c := e.cleanup(t); !strings.HasPrefix(c.LastError, "registry fora") || len(c.LastError) > 300 || len(c.Leftovers) != 1 || !c.LastRunAt.Equal(e.now.Add(-day)) {
		t.Fatalf("a lista anterior continua: %+v", c)
	}
	delete(e.Prov.Fail, "images")
	e.after(t, time.Minute)
	if lists() != 2 {
		t.Fatalf("espera uma hora depois da falha: %d", lists())
	}
	e.after(t, time.Hour)
	if c := e.cleanup(t); lists() != 3 || c.LastError != "" || !c.LastRunAt.Equal(e.now) {
		t.Fatalf("de volta: %d %+v", lists(), c)
	}
}

// O que está em uso nunca entra na lista, nem o que a plataforma não reconhece.
func TestListaSoTemOQueNinguemUsa(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	current := e.build(t, "linux-claude").Image
	digest := func(name string) string { return cptest.DigestOf(name) }
	for _, name := range []string{oldImage, "remote-agents/agent-claude:v1", "remote-agents/agent-opencode:v1", "remote-agents/sandbox:v1", "remote-agents/base:abc", "remote-agents/trivy-db:2",
		"acme/loja:1", "remote-agents/agent-acme:velha", "remote-agents/agent-acme:atual", "remote-agents/agent-apagado:1", "remote-agents/blueprint-montada:1",
		"remote-agents/blueprint-suspensa:1", "remote-agents/blueprint-reserva:1"} {
		e.prov.Push(name, digest(name))
	}
	e.prov.InUse = map[string]bool{"remote-agents/blueprint-montada:1": true}
	for id, sb := range map[string]cp.Sandbox{"suspensa": {State: cp.StateSuspended}, "reserva": {State: cp.StateRunning, Pool: "trg-1"}} {
		sb.ID, sb.OwnerID, sb.Blueprint, sb.ImageDigest = "sbx-"+id, e.Ana.ID, "linux-claude", digest("remote-agents/blueprint-"+id+":1")
		if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(e.Store.SaveCustomAgent(ctx, cp.Agent{ID: "acme", Custom: true, Image: "remote-agents/agent-acme:atual"}),
		e.Store.AddAgentLeftover(ctx, "remote-agents/agent-apagado:1")); err != nil {
		t.Fatal(err)
	}
	e.configure(t, cp.CleanupReport)
	e.clean(t)
	want := []string{"remote-agents/agent-acme:velha", "remote-agents/agent-apagado:1", oldImage}
	if got := e.listed(t); !slices.Equal(got, want) {
		t.Fatalf("lista: %v", got)
	}
	e.configure(t, cp.CleanupDelete)
	e.after(t, 7*day)
	for _, name := range want {
		if e.exists(t, name) {
			t.Errorf("sobrou %s", name)
		}
	}
	for _, name := range []string{current, "remote-agents/blueprint-suspensa:1", "remote-agents/blueprint-reserva:1", "remote-agents/blueprint-montada:1", "remote-agents/agent-acme:atual",
		"remote-agents/agent-claude:v1", "remote-agents/sandbox:v1", "remote-agents/base:abc", "acme/loja:1"} {
		if !e.exists(t, name) {
			t.Errorf("apagou %s", name)
		}
	}
	// Sem a sandbox, a imagem dela entra na lista e espera os sete dias dela.
	if err := e.Store.DeleteSandbox(ctx, "sbx-suspensa"); err != nil {
		t.Fatal(err)
	}
	e.after(t, day)
	if got := e.listed(t); !slices.Equal(got, []string{"remote-agents/blueprint-suspensa:1"}) || !e.exists(t, got[0]) {
		t.Fatalf("depois da suspensa: %v", got)
	}
}

// O que voltou a ser usado depois da lista é poupado na hora de apagar.
func TestUsoEConferidoDeNovoAntesDeApagar(t *testing.T) {
	e := cleaner(t, cp.CleanupReport)
	ctx := t.Context()
	if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-volta", OwnerID: e.Ana.ID, Blueprint: "linux-claude", State: cp.StateSuspended, ImageDigest: cptest.DigestOf(oldImage)}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); !errors.Is(err, cp.ErrConflict) || !e.exists(t, oldImage) || len(e.listed(t)) != 0 {
		t.Fatalf("voltou a ser usada: %v", err)
	}
	// O provider também recusa, pelo que só ele vê.
	e.prov.Push(twin, cptest.DigestOf(twin))
	e.after(t, day)
	e.Prov.Fail["rmi"] = provider.ErrInUse
	if err := e.Images.DeleteNow(ctx, e.Admin, twin); !errors.Is(err, cp.ErrConflict) || !e.exists(t, twin) {
		t.Fatalf("recusada pelo provider: %v", err)
	}
	delete(e.Prov.Fail, "rmi")
}

// O registry apaga o conteúdo com todos os nomes: o prazo é o do nome mais recente.
func TestMesmoConteudoEsperaONomeMaisRecente(t *testing.T) {
	e := cleaner(t, cp.CleanupDelete)
	e.now = e.now.Add(3 * day)
	other := "remote-agents/blueprint-antigo:2-cccc"
	e.prov.Push(other, cptest.DigestOf(oldImage))
	e.clean(t)
	if c := e.cleanup(t); len(c.Leftovers) != 2 || c.TotalBytes != 5e6 || !c.Leftovers[0].DeletesAt.Equal(e.now.Add(7*day)) {
		t.Fatalf("o mesmo espaço conta uma vez: %+v", c)
	}
	e.after(t, 5*day)
	if !e.exists(t, oldImage) {
		t.Fatal("o outro nome só está sem uso há cinco dias")
	}
	e.after(t, 2*day)
	if e.exists(t, oldImage) || e.exists(t, other) || len(e.listed(t)) != 0 {
		t.Fatalf("os dois saem: %v", e.listed(t))
	}
}

func TestApagarAgora(t *testing.T) {
	e := cleaner(t, cp.CleanupReport)
	ctx := t.Context()
	for _, user := range []cp.User{e.Ana, e.Bia} {
		_, err := e.Images.Cleanup(ctx, user)
		for _, err := range []error{err, e.Images.DeleteNow(ctx, user, oldImage), e.Images.Configure(ctx, user, images.CleanupSettings{Mode: cp.CleanupOff}), e.Images.RequestCompact(ctx, user)} {
			if !errors.Is(err, cp.ErrForbidden) {
				t.Fatalf("só a administração: %v", err)
			}
		}
	}
	if err := e.Images.DeleteNow(ctx, e.Admin, "remote-agents/sandbox:v1"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("fora da lista: %v", err)
	}
	e.Prov.Fail["rmi"] = errors.New("registry fora")
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); err == nil || len(e.listed(t)) != 1 {
		t.Fatalf("a falha a deixa na lista: %v", err)
	}
	delete(e.Prov.Fail, "rmi")
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); err != nil || e.exists(t, oldImage) || len(e.listed(t)) != 0 {
		t.Fatalf("apagar: %v", err)
	}
	if got := e.audited(t, "images.cleanup"); len(got) != 1 {
		t.Fatalf("auditoria: %q", got)
	}
}

// Uma leitura que falha para a passada, e nada é apagado.
func TestLimpezaComFalhaNaoApagaNada(t *testing.T) {
	for _, method := range []string{"ListSandboxes", "ListBlueprints", "ImageVersions", "CustomAgents", "AgentLeftovers", "SyncImageLeftovers", "ImageLeftovers", "ImageCleanup", "UpdateImageCleanup"} {
		e := cleaner(t, cp.CleanupDelete)
		e.now = e.now.Add(8 * day)
		e.db.Fail(method)
		if err := e.Images.Clean(t.Context()); !errors.Is(err, storetest.ErrInjected) || !e.exists(t, oldImage) {
			t.Errorf("%s: %v", method, err)
		}
	}
	e := cleaner(t, cp.CleanupDelete)
	e.now = e.now.Add(8 * day)
	e.Prov.Fail["rmi"] = errors.New("registry fora")
	if err := e.Images.Clean(t.Context()); err == nil || len(e.listed(t)) != 1 {
		t.Fatalf("a que falha continua na lista: %v", err)
	}
}

// Uma imagem que não sai não segura as outras, e a tela diz por quê.
func TestImagemQueNaoSaiNaoTravaAsSeguintes(t *testing.T) {
	e := cleaner(t, cp.CleanupOff)
	e.prov.Push(twin, cptest.DigestOf(twin))
	e.configure(t, cp.CleanupReport)
	e.clean(t)
	e.configure(t, cp.CleanupDelete)
	e.now = e.now.Add(7 * day)
	e.Prov.Hook = func(call string) { // só a primeira falha
		delete(e.Prov.Fail, "rmi")
		if call == "rmi "+oldImage {
			e.Prov.Fail["rmi"] = errors.New("manifesto quebrado")
		}
	}
	if err := e.Images.Clean(t.Context()); err == nil || !e.exists(t, oldImage) || e.exists(t, twin) {
		t.Fatalf("a seguinte deveria sair: %v", err)
	}
	if c := e.cleanup(t); !strings.Contains(c.LastError, oldImage+": manifesto quebrado") || len(c.Leftovers) != 1 || c.LastRunAt == nil {
		t.Fatalf("a tela precisa dizer: %+v", c)
	}
	e.Prov.Hook = nil
	e.after(t, time.Hour)
	if c := e.cleanup(t); c.LastError != "" || e.exists(t, oldImage) {
		t.Fatalf("uma hora depois: %+v", c)
	}
}

// Sem conseguir ler o uso logo antes de apagar, nada sai, e a tela também diz.
func TestUsoQueNaoSeLeApareceNaTela(t *testing.T) {
	e := cleaner(t, cp.CleanupDelete)
	current := e.build(t, "linux-claude").Image
	e.now = e.now.Add(7 * day)
	e.during("resolve "+current, func() { // o da lista responde; o seguinte, não
		e.during("resolve "+current, func() { e.Prov.Fail["resolve"] = errors.New("registry fora") })
	})
	err := e.Images.Clean(t.Context())
	delete(e.Prov.Fail, "resolve")
	if c := e.cleanup(t); err == nil || !strings.Contains(c.LastError, "registry fora") || !e.exists(t, oldImage) {
		t.Fatalf("%v, na tela: %q", err, c.LastError)
	}
}

// audits guarda se cada registro chegou com o pedido ainda de pé.
type audits struct{ alive []bool }

func (a *audits) Audit(ctx context.Context, _ cp.User, _, _, _ string) {
	a.alive = append(a.alive, ctx.Err() == nil)
}

// O control plane desligando no meio não apaga o registro do que já saiu.
func TestExclusaoERegistradaComOPedidoCancelado(t *testing.T) {
	e := cleaner(t, cp.CleanupDelete)
	e.now = e.now.Add(7 * day)
	seen := &audits{}
	e.Images.Audit = seen
	ctx, cancel := context.WithCancel(t.Context())
	e.during("rmi", cancel)
	_ = e.Images.Clean(ctx)
	if e.exists(t, oldImage) || !slices.Equal(seen.alive, []bool{true}) || len(e.listed(t)) != 0 {
		t.Fatalf("auditoria: %v, lista: %v", seen.alive, e.listed(t))
	}
}

// Se a lista de antes não sai, o modo não liga com ela.
func TestLigarComecaComAListaVazia(t *testing.T) {
	e := cleaner(t, cp.CleanupOff)
	ctx := t.Context()
	if err := e.Store.SyncImageLeftovers(ctx, []cp.ImageLeftover{{Ref: oldImage, Digest: cptest.DigestOf(oldImage)}}, e.now.Add(-30*day)); err != nil {
		t.Fatal(err)
	}
	e.db.Fail("SyncImageLeftovers")
	if err := e.Images.Configure(ctx, e.Admin, images.CleanupSettings{Mode: cp.CleanupReport}); !errors.Is(err, storetest.ErrInjected) || e.cleanup(t).Mode != cp.CleanupOff {
		t.Fatalf("ligou com a lista de antes: %v", err)
	}
	e.db.Fail()
	e.configure(t, cp.CleanupReport)
	if len(e.listed(t)) != 0 {
		t.Fatal("a contagem começa ao ligar")
	}
}

// Cada passada apaga até 50, e a auditoria resume.
func TestLimpezaEmLotes(t *testing.T) {
	e := cleaner(t, cp.CleanupOff)
	for i := range 59 {
		name := fmt.Sprintf("remote-agents/blueprint-lote:%02d", i)
		e.prov.Push(name, cptest.DigestOf(name))
	}
	e.configure(t, cp.CleanupReport)
	e.clean(t)
	e.configure(t, cp.CleanupDelete)
	e.after(t, 7*day)
	if got := e.audited(t, "images.cleanup"); len(e.listed(t)) != 10 || len(got) != 1 || !strings.HasPrefix(got[0], "apagadas=50") || !strings.HasSuffix(got[0], " e mais 30") {
		t.Fatalf("primeira passada: %d %q", len(e.listed(t)), got)
	}
	e.after(t, day)
	if len(e.listed(t)) != 0 {
		t.Fatalf("segunda: %d", len(e.listed(t)))
	}
}

func TestConfiguracaoDaLimpezaInvalida(t *testing.T) {
	e := setup(t)
	hour := func(h int) *int { return &h }
	e.prov.Compactable = true
	for name, s := range map[string]images.CleanupSettings{
		"modo": {Mode: "tudo"}, "sem modo": {}, "hora": {Mode: cp.CleanupReport, CompactHour: hour(24), TimeZone: "UTC"}, "hora negativa": {Mode: cp.CleanupReport, CompactHour: hour(-1), TimeZone: "UTC"},
		"sem fuso": {Mode: cp.CleanupReport, CompactHour: hour(3)}, "fuso": {Mode: cp.CleanupReport, CompactHour: hour(3), TimeZone: "Marte/Base"},
	} {
		if err := e.Images.Configure(t.Context(), e.Admin, s); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.prov.Compactable = false
	if err := e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupReport, CompactHour: hour(3), TimeZone: "UTC"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sem a opção do chart: %v", err)
	}
	// Um registry de fora tem a própria retenção.
	outside := images.New(images.Deps{Store: e.db, Library: e.Blueprints.Library, Policies: e.Svc, Provider: e.Prov, Audit: e.Svc, Log: cptest.QuietLog()})
	if c, err := outside.Cleanup(t.Context(), e.Admin); err != nil || c.Supported || c.Mode != cp.CleanupOff {
		t.Fatalf("registry externo: %+v %v", c, err)
	}
	if err := errors.Join(outside.Clean(t.Context()), outside.Discard(t.Context(), []string{oldImage})[0]); err != nil {
		t.Fatal(err)
	}
	if err := outside.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupReport}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("ligar num registry externo: %v", err)
	}
}
