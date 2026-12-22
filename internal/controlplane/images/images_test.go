package images_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

// env é um control plane que constrói imagens, com um cofre que pode cair.
type env struct {
	cptest.Env
	prov  *cptest.Builder
	db    *storetest.Faulty
	vault *vault
	now   time.Time
}

type vault struct {
	secrets.KV
	down, taken bool
}

func (v *vault) Read(ctx context.Context, path string) (map[string]string, error) {
	if v.down {
		return nil, errors.New("cofre fora do ar")
	}
	return v.KV.Read(ctx, path)
}

func (v *vault) Write(ctx context.Context, path string, data map[string]string) error {
	if v.down {
		return errors.New("cofre fora do ar")
	}
	return v.KV.Write(ctx, path, data)
}

// Create simula, com taken, outra partida que criou a chave logo antes.
func (v *vault) Create(ctx context.Context, path string, data map[string]string) (bool, error) {
	if v.taken {
		v.taken = false
		other := images.New(images.Deps{Store: memstore.New(), Keys: secrets.NewStore(v.KV), Log: cptest.QuietLog()})
		if err := other.Maintain(ctx); err != nil {
			return false, err
		}
	}
	return v.KV.Create(ctx, path, data)
}

func setup(t *testing.T) *env {
	t.Helper()
	e := &env{Env: cptest.Setup(t, nil, nil), vault: &vault{KV: secrets.NewMemory()}, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	e.db = storetest.NewFaulty(e.Store)
	e.restart(true)
	return e
}

// restart refaz os serviços sobre os mesmos dados, como uma partida nova.
func (e *env) restart(signs bool) {
	pushed := e.prov
	e.Keys = secrets.NewStore(e.vault)
	e.WithBuilder(e.db, func(provider.BuildRequest, io.Writer) error { return nil })
	e.prov = e.Builder
	if pushed != nil {
		e.prov.Take(pushed)
	}
	if !signs {
		e.Images = images.New(images.Deps{Store: e.db, Library: e.Blueprints.Library, Policies: e.Svc, Provider: e.prov, Audit: e.Svc, Log: cptest.QuietLog(), SandboxImage: "img:dev"})
		e.Svc.UseImages(e.Images)
	}
	e.Images.UseClock(func() time.Time { return e.now })
}

const file = `{"name":"Dev","build":{"dockerfile":"Dockerfile"}}`

// build salva uma versão com Dockerfile e espera ela ficar pronta.
func (e *env) build(t *testing.T, id string) cp.BlueprintVersion {
	t.Helper()
	ctx := t.Context()
	d, err := e.Blueprints.Detail(ctx, e.Admin, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Blueprints.Update(ctx, e.Admin, id, blueprints.UpdateRequest{Devcontainer: file, Dockerfile: "FROM img:dev\nRUN true", BaseVersion: d.LatestVersion}); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	return e.version(t, id)
}

func (e *env) version(t *testing.T, id string) cp.BlueprintVersion {
	t.Helper()
	list, err := e.Store.ListBlueprintVersions(t.Context(), id)
	if err != nil || len(list) == 0 {
		t.Fatalf("versões: %v %v", list, err)
	}
	return list[0]
}

// create tenta abrir uma sandbox e devolve a recusa.
func (e *env) create(t *testing.T, id string) error {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(t.Context(), e.Admin, cp.CreateSandboxRequest{Blueprint: id})
	if err != nil {
		return err
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	if err := e.Svc.Delete(t.Context(), e.Admin, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	return nil
}

func (e *env) refused(t *testing.T, id, code string) {
	t.Helper()
	var refusal *cp.ImageError
	if err := e.create(t, id); !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("esperava %s, veio %v", code, err)
	}
}

func (e *env) usedImage() string { return e.Prov.Specs[len(e.Prov.Specs)-1].Image }

// tamper muda a versão direto no banco, como quem não tem o cofre.
func (e *env) tamper(t *testing.T, id string, version int, change func(*cp.ImageProof)) {
	t.Helper()
	list, _ := e.Store.ListBlueprintVersions(t.Context(), id)
	for _, v := range list {
		if v.Version == version {
			change(&v.Proof)
			if err := e.Store.SetBlueprintProof(t.Context(), id, version, v.Proof); err != nil {
				t.Fatal(err)
			}
		}
	}
}

const bp = "linux-claude"

func TestASandboxUsaOConteudoQueFoiConstruido(t *testing.T) {
	e := setup(t)
	v := e.build(t, bp)
	if v.Status != cp.VersionReady || v.Proof.Digest != cptest.DigestOf(v.Image) || v.Proof.Signature == nil {
		t.Fatalf("versão: %+v", v)
	}
	// Outro conteúdo sob o mesmo nome não é usado.
	e.prov.Push(v.Image, cptest.DigestOf("outra"))
	e.prov.Push(v.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	if err := e.create(t, bp); err != nil || e.usedImage() != v.Image+"@"+v.Proof.Digest {
		t.Fatalf("imagem usada: %s %v", e.usedImage(), err)
	}
	e.prov.Push(v.Image+"@"+v.Proof.Digest, "")
	e.refused(t, bp, cp.ImageMissing)
	// Sem resposta do registry, quem diz é o provider.
	e.Prov.Fail["resolve"] = errors.New("registry fora do ar")
	if err := e.create(t, bp); err != nil {
		t.Fatal(err)
	}
}

func TestAssinaturaRecusaOQueMudouNoBanco(t *testing.T) {
	for name, change := range map[string]func(*cp.ImageProof){
		"digest trocado":   func(p *cp.ImageProof) { p.Digest = cptest.DigestOf("outra") },
		"sem assinatura":   func(p *cp.ImageProof) { p.Signature = nil },
		"marcada depois":   func(p *cp.ImageProof) { p.Signature, p.Adoptable = nil, true },
		"digest apagado":   func(p *cp.ImageProof) { p.Digest = "" },
		"texto adulterado": func(p *cp.ImageProof) { s := *p.Signature; s.Digest = p.Digest + "0"; p.Signature = &s },
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			if err := e.Images.Maintain(t.Context()); err != nil { // a adoção termina
				t.Fatal(err)
			}
			v := e.build(t, bp)
			e.tamper(t, bp, v.Version, change)
			e.refused(t, bp, cp.ImageSignature)
			page, _ := e.Store.PageAudit(t.Context(), cp.PageQuery{Limit: 50})
			if !strings.Contains(audited(page), "image.signature_failed") {
				t.Error("a recusa precisa ficar na auditoria")
			}
		})
	}
}

func audited(list []cp.AuditEntry) string {
	var b strings.Builder
	for _, a := range list {
		b.WriteString(a.Action + " " + a.Detail + "\n")
	}
	return b.String()
}

// A assinatura de uma versão ou de um blueprint não serve para outro.
func TestAssinaturaNaoServeParaOutraVersao(t *testing.T) {
	e := setup(t)
	first := e.build(t, bp)
	second := e.build(t, bp)
	e.tamper(t, bp, second.Version, func(p *cp.ImageProof) { *p = first.Proof })
	e.refused(t, bp, cp.ImageSignature)
}

// A cópia tem assinatura própria, e não depende da versão de onde veio.
func TestCopiaDeBlueprintELevaAImagemConferida(t *testing.T) {
	e := setup(t)
	v := e.build(t, bp)
	copied, err := e.Blueprints.Duplicate(t.Context(), e.Admin, bp)
	if err != nil || copied.Proof.Digest != v.Proof.Digest || copied.Proof.Signature.ID != copied.ID {
		t.Fatalf("cópia: %+v %v", copied.Proof, err)
	}
	e.prov.Push(copied.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	if err := e.create(t, copied.ID); err != nil {
		t.Fatal(err)
	}
	// Editada sem Dockerfile, ela continua com a imagem do outro.
	d, err := e.Blueprints.Detail(t.Context(), e.Admin, copied.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Blueprints.Update(t.Context(), e.Admin, copied.ID, blueprints.UpdateRequest{Devcontainer: d.Devcontainer}); err != nil {
		t.Fatal(err)
	}
	if edited := e.version(t, copied.ID); edited.Proof.Digest != v.Proof.Digest || edited.Proof.Signature.Version != 1 {
		t.Fatalf("edição da cópia: %+v", edited.Proof)
	}
	if err := e.create(t, copied.ID); err != nil {
		t.Fatal(err)
	}
	// Uma imagem daqui que nenhum blueprint usa não tem de onde tirar a prova.
	other := strings.ReplaceAll(d.Devcontainer, v.Image, "remote-agents/blueprint-outro:1")
	if _, _, err := e.Blueprints.Update(t.Context(), e.Admin, copied.ID, blueprints.UpdateRequest{Devcontainer: other, BaseVersion: 1}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("imagem sem dono: %v", err)
	}
	// A origem adulterada não vira uma cópia boa.
	e.tamper(t, bp, v.Version, func(p *cp.ImageProof) { p.Digest = cptest.DigestOf("outra") })
	var refusal *cp.ImageError
	if _, err := e.Blueprints.Duplicate(t.Context(), e.Admin, bp); !errors.As(err, &refusal) {
		t.Fatalf("cópia de imagem adulterada: %v", err)
	}
}

func TestImagemProntaTemAEscolhaAssinada(t *testing.T) {
	e := setup(t)
	if _, _, err := e.Blueprints.Update(t.Context(), e.Admin, bp, blueprints.UpdateRequest{Devcontainer: `{"name":"Dev","image":"example.com/dev:1"}`}); err != nil {
		t.Fatal(err)
	}
	if err := e.create(t, bp); err != nil || e.usedImage() != "example.com/dev:1" {
		t.Fatalf("%s %v", e.usedImage(), err)
	}
	e.tamper(t, bp, 1, func(p *cp.ImageProof) { s := *p.Signature; s.Repo = "example.com/mal:1"; p.Signature = &s })
	e.refused(t, bp, cp.ImageSignature)
}

func TestAdocaoAconteceUmaVezSo(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	v := e.build(t, bp)
	gone := e.build(t, "linux-claude") // a anterior fica para trás, e a imagem dela some
	old := func(p *cp.ImageProof) { *p = cp.ImageProof{Adoptable: true} }
	e.tamper(t, bp, v.Version, old)
	e.tamper(t, bp, gone.Version, old)
	e.prov.Push(v.Image, "")
	e.prov.Push(gone.Image+"@"+gone.Proof.Digest, gone.Proof.Digest)

	// Com o registry fora do ar, a adoção não termina.
	e.Prov.Fail["resolve"] = errors.New("registry fora do ar")
	if err := e.Images.Maintain(ctx); err == nil {
		t.Fatal("precisa tentar de novo")
	}
	if err := e.create(t, bp); err == nil {
		t.Fatal("sem saber o digest, não cria")
	}
	delete(e.Prov.Fail, "resolve")
	if err := e.create(t, bp); err != nil { // adotada no primeiro uso
		t.Fatal(err)
	}
	if got := e.version(t, bp).Proof; got.Digest != gone.Proof.Digest || !got.Signature.Adopted || got.Adoptable {
		t.Fatalf("adotada: %+v", got)
	}
	if err := e.Images.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	// Quem mexe no banco depois não passa pela adoção, nem com outra partida.
	e.tamper(t, bp, gone.Version, old)
	e.refused(t, bp, cp.ImageSignature)
	e.restart(true)
	if err := e.Images.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	e.refused(t, bp, cp.ImageSignature)
}

func TestTrocaDaChave(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	v := e.build(t, bp)
	e.prov.Push(v.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	if _, err := e.Images.Rotate(ctx, e.Ana, false); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só quem administra: %v", err)
	}
	// O banco cai no meio: a chave anterior ainda confere, por um dia.
	e.db.Fail("SetBlueprintProof")
	got, err := e.Images.Rotate(ctx, e.Admin, false)
	if err != nil || got.Refused != 0 {
		t.Fatalf("troca: %+v %v", got, err)
	}
	if err := e.create(t, bp); err != nil {
		t.Fatalf("a anterior ainda vale: %v", err)
	}
	if e.version(t, bp).Proof.Signature.Key == got.Key {
		t.Fatal("o banco estava fora")
	}
	e.db.Fail()
	if err := e.Images.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if e.version(t, bp).Proof.Signature.Key != got.Key {
		t.Fatal("precisa ser assinada com a chave nova")
	}
	e.now = e.now.Add(25 * time.Hour)
	if err := e.Images.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if key, _ := e.Keys.SigningKey(ctx); key.Previous != "" || !key.Adopted {
		t.Fatal("vencida, a anterior sai do cofre")
	}
	if err := e.create(t, bp); err != nil {
		t.Fatal(err)
	}
	// Vazou: nada do que ela assinou vale, na hora.
	if got, err = e.Images.Rotate(ctx, e.Admin, true); err != nil || got.Refused != 1 {
		t.Fatalf("vazamento: %+v %v", got, err)
	}
	e.refused(t, bp, cp.ImageSignature)
	fresh := e.build(t, bp)
	e.prov.Push(fresh.Image+"@"+fresh.Proof.Digest, fresh.Proof.Digest)
	if err := e.create(t, bp); err != nil {
		t.Fatalf("construída de novo: %v", err)
	}
	e.db.Fail("ListBlueprints")
	if _, err := e.Images.Rotate(ctx, e.Admin, false); err == nil {
		t.Fatal("sem o banco, não dá para contar")
	}
	e.vault.down = true
	if _, err := e.Images.Rotate(ctx, e.Admin, false); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("cofre fora do ar: %v", err)
	}
}

func TestChaveAnteriorVenceSemSerTrocada(t *testing.T) {
	e := setup(t)
	v := e.build(t, bp)
	e.prov.Push(v.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	e.db.Fail("SetBlueprintProof")
	if _, err := e.Images.Rotate(t.Context(), e.Admin, false); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(25 * time.Hour)
	e.refused(t, bp, cp.ImageSignature)
}

func TestCofreForaDoArNaoCriaNemAceita(t *testing.T) {
	e := setup(t)
	v := e.build(t, bp)
	e.prov.Push(v.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	e.vault.down = true
	if err := e.create(t, bp); err != nil {
		t.Fatalf("a chave já está em memória: %v", err)
	}
	e.restart(true)
	if err := e.create(t, bp); !errors.Is(err, cp.ErrSecretsUnavailable) || !strings.Contains(err.Error(), "tente de novo") {
		t.Fatalf("partida sem o cofre: %v", err)
	}
	if err := e.Images.Maintain(t.Context()); err == nil {
		t.Fatal("a manutenção precisa dizer que falhou")
	}
	if v := e.build(t, bp); v.Status != cp.VersionFailed || !strings.Contains(v.Log, "assinatura") {
		t.Fatalf("sem assinar, a versão não vale: %+v", v)
	}
	if err := e.vault.KV.Write(t.Context(), "platform/image-signing", map[string]string{"current": "ilegível"}); err != nil {
		t.Fatal(err)
	}
	e.vault.down = false
	if err := e.create(t, bp); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("chave ilegível: %v", err)
	}
}

func TestDuasPartidasUsamAMesmaChave(t *testing.T) {
	e := setup(t)
	e.vault.taken = true
	v := e.build(t, bp)
	e.prov.Push(v.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	e.restart(true)
	if err := e.create(t, bp); err != nil {
		t.Fatalf("a segunda partida precisa conhecer a chave: %v", err)
	}
}

func TestSemCofreValeSoODigest(t *testing.T) {
	e := setup(t)
	e.restart(false)
	v := e.build(t, bp)
	if v.Proof.Signature != nil || v.Proof.Digest == "" || !v.Proof.Adoptable {
		t.Fatalf("prova: %+v", v.Proof)
	}
	e.prov.Push(v.Image+"@"+v.Proof.Digest, v.Proof.Digest)
	if err := e.create(t, bp); err != nil || e.usedImage() != v.Image+"@"+v.Proof.Digest {
		t.Fatalf("%s %v", e.usedImage(), err)
	}
	if err := e.Images.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Images.Rotate(t.Context(), e.Admin, false); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("não há chave a trocar: %v", err)
	}
	// Com o cofre, ela é assinada com o digest que já tinha.
	e.restart(true)
	if err := e.Images.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.version(t, bp).Proof; got.Signature == nil || got.Digest != v.Proof.Digest {
		t.Fatalf("depois do cofre: %+v", got)
	}
}

// Trocar o blueprint de uma sandbox confere a imagem antes de parar a atual, e
// retomar uma que já existe nunca é impedido.
func TestTrocaRecusadaNaoParaASandbox(t *testing.T) {
	e := setup(t)
	sb := cptest.RunningSandbox(t, e.Env)
	forged := cp.Blueprint{ID: "outro", Name: "Outro", Image: "remote-agents/blueprint-outro:1-a", SessionInit: "claude", Source: cp.BlueprintSnapshot, Proof: cp.ImageProof{Digest: cptest.DigestOf("outra")}}
	if err := e.Store.CreateBlueprint(t.Context(), forged); err != nil {
		t.Fatal(err)
	}
	var refusal *cp.ImageError
	if _, err := e.Svc.MoveSandbox(t.Context(), e.Ana, sb.ID, "outro", false, nil); !errors.As(err, &refusal) {
		t.Fatalf("troca: %v", err)
	}
	if got, err := e.Store.GetSandbox(t.Context(), sb.ID); err != nil || got.State != cp.StateRunning {
		t.Fatalf("a atual segue rodando: %+v %v", got, err)
	}
	if _, err := e.Svc.Suspend(t.Context(), e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
	if _, err := e.Svc.Resume(t.Context(), e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
}

func TestAgenteInstaladoTemAImagemConferida(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	agent := cp.Agent{ID: "acme", Name: "Acme", Args: []string{"acme"}, Prompt: cp.PromptArgument, Install: "RUN true"}
	// O pedido não diz a assinatura nem o digest.
	agent.Proof = cp.ImageProof{Digest: "sha256:x", Adoptable: true}
	saved, err := e.Svc.SaveAgent(ctx, e.Admin, agent, true)
	if err != nil || saved.Proof.Digest != "" || saved.Proof.Adoptable {
		t.Fatalf("cadastro: %+v %v", saved.Proof, err)
	}
	e.Svc.Wait()
	list, _ := e.Store.CustomAgents(ctx)
	a := list[0]
	if a.Build != cp.AgentReady || a.Proof.Signature == nil || a.Proof.Digest != cptest.DigestOf(a.Image) {
		t.Fatalf("instalado: %+v", a)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"acme"}, Default: "acme"}); err != nil {
		t.Fatal(err)
	}
	e.prov.Push(a.Image+"@"+a.Proof.Digest, a.Proof.Digest)
	if err := e.create(t, bp); err != nil {
		t.Fatal(err)
	}
	if got := e.Prov.Specs[len(e.Prov.Specs)-1].Agents; len(got) != 1 || got[0].Image != a.Image+"@"+a.Proof.Digest {
		t.Fatalf("montado: %+v", got)
	}
	if _, err := e.Images.Rotate(ctx, e.Admin, false); err != nil {
		t.Fatal(err)
	}
	if err := e.create(t, bp); err != nil {
		t.Fatalf("assinado com a chave nova: %v", err)
	}
	other := cp.ImageProof{Digest: cptest.DigestOf("outra"), Signature: a.Proof.Signature}
	if err := e.Store.SetAgentProof(ctx, "acme", a.Image, other); err != nil {
		t.Fatal(err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Admin, cp.CreateSandboxRequest{Blueprint: bp})
	if err != nil {
		t.Fatal(err)
	}
	if failed := cptest.WaitState(t, e.Env, sb.ID, cp.StateFailed); !strings.Contains(failed.LastError, "do agente acme") {
		t.Fatalf("motivo: %q", failed.LastError)
	}
}

func TestManutencaoComOBancoForaDoAr(t *testing.T) {
	e := setup(t)
	for _, method := range []string{"ListBlueprints", "ImageVersions", "CustomAgents"} {
		e.db.Fail(method)
		if err := e.Images.Maintain(t.Context()); err == nil {
			t.Errorf("%s fora do ar", method)
		}
	}
}
