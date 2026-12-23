package images_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
)

// during roda f uma vez, no meio da primeira chamada ao provider que começa com call.
func (e *env) during(call string, f func()) {
	e.Prov.Hook = func(got string) {
		if strings.HasPrefix(got, call) {
			e.Prov.Hook = nil
			f()
		}
	}
}

// saved é um blueprint de Ana com workspace e uma versão construída.
func (e *env) saved(t *testing.T) (cp.Blueprint, cp.BlueprintVersion) {
	t.Helper()
	b, err := e.Blueprints.Save(t.Context(), e.Ana, cptest.RunningSandbox(t, e.Env).ID, blueprints.SaveRequest{Name: "API"})
	if err != nil {
		t.Fatal(err)
	}
	return b, e.build(t, b.ID)
}

// O original troca de versão enquanto o workspace é copiado: a imagem que a cópia usaria
// já foi apagada, e ela não pode ficar.
func TestCopiaNaoNasceSemImagem(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	b, old := e.saved(t)
	before, _ := e.Store.ListBlueprints(ctx)
	e.during("copy", func() { e.build(t, b.ID) })
	if _, err := e.Blueprints.Duplicate(ctx, e.Admin, b.ID); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "tente de novo") {
		t.Fatalf("quem copia precisa saber: %v", err)
	}
	if after, _ := e.Store.ListBlueprints(ctx); e.exists(t, old.Image) || len(after) != len(before) {
		t.Fatalf("a cópia sem imagem ficou: %d, eram %d", len(after), len(before))
	}
	if !slices.ContainsFunc(e.Prov.Calls, func(c string) bool { return strings.HasPrefix(c, "delvol") }) {
		t.Fatalf("o workspace copiado ficou: %v", e.Prov.Calls)
	}
	// Sem saber, ela também não fica.
	e.during("copy", func() { e.Prov.Fail["resolve"] = errors.New("registry fora") })
	_, err := e.Blueprints.Duplicate(ctx, e.Admin, b.ID)
	delete(e.Prov.Fail, "resolve")
	if after, _ := e.Store.ListBlueprints(ctx); err == nil || len(after) != len(before) {
		t.Fatalf("sem conferir: %v", err)
	}
	if _, err := e.Blueprints.Duplicate(ctx, e.Admin, b.ID); err != nil {
		t.Fatalf("de novo: %v", err)
	}
}

// Salvar uma sandbox como blueprint tem a mesma janela.
func TestSalvarNaoNasceSemImagem(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	b, _ := e.saved(t)
	sb, err := e.Svc.CreateSandbox(ctx, e.Admin, cp.CreateSandboxRequest{Blueprint: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	next := e.build(t, b.ID)
	before, _ := e.Store.ListBlueprints(ctx)
	e.during("snapshot", func() { e.build(t, b.ID) })
	_, err = e.Blueprints.Save(ctx, e.Admin, sb.ID, blueprints.SaveRequest{Name: "Outro"})
	if after, _ := e.Store.ListBlueprints(ctx); !errors.Is(err, cp.ErrConflict) || e.exists(t, next.Image) || len(after) != len(before) {
		t.Fatalf("salvo sem imagem: %v", err)
	}
}

// slowStore roda before uma vez, logo antes de gravar uma versão de blueprint.
type slowStore struct {
	cp.Store
	before func()
}

func (s *slowStore) CreateBlueprintVersion(ctx context.Context, v cp.BlueprintVersion) error {
	if f := s.before; f != nil {
		s.before = nil
		f()
	}
	return s.Store.CreateBlueprintVersion(ctx, v)
}

// Escolher a imagem de outro blueprint enquanto ele troca de versão: a anterior de quem
// escolheu continua valendo.
func TestEscolhaDeImagemQueSaiNoMeio(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	origin, old := e.saved(t)
	copied, err := e.Blueprints.Duplicate(ctx, e.Admin, "linux-claude")
	if err != nil {
		t.Fatal(err)
	}
	kept := e.build(t, copied.ID)
	choose := func(image string, base int) error {
		_, _, err := e.Blueprints.Update(ctx, e.Admin, copied.ID, blueprints.UpdateRequest{Devcontainer: `{"name":"Dev","image":"` + image + `"}`, BaseVersion: base})
		return err
	}
	e.db.Store = &slowStore{Store: e.db.Store, before: func() { e.build(t, origin.ID) }}
	if err := choose(old.Image, 1); !errors.Is(err, cp.ErrConflict) || e.exists(t, old.Image) {
		t.Fatalf("a imagem saiu no meio: %v", err)
	}
	if now, err := e.Blueprints.ByID(ctx, copied.ID); err != nil || now.Image != kept.Image || !e.exists(t, kept.Image) {
		t.Fatalf("a versão anterior continua em vigor: %+v %v", now, err)
	}
	now, _ := e.Blueprints.ByID(ctx, origin.ID)
	if err := choose(now.Image, 2); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Blueprints.ByID(ctx, copied.ID); got.Image != now.Image {
		t.Fatalf("a escolha vale depois de conferida: %s", got.Image)
	}
}

// Perguntar o digest das imagens é lento: o que passa a usar uma enquanto isso ainda a
// segura, seja durante a pergunta pelas que estão em uso ou pela que vai sair.
func TestUsoELidoLogoAntesDeApagar(t *testing.T) {
	for _, asking := range []string{"em uso", "que vai sair"} {
		t.Run(asking, func(t *testing.T) {
			e := cleaner(t, cp.CleanupOff)
			image := e.build(t, "linux-claude").Image
			if asking == "que vai sair" {
				image = oldImage
			}
			e.configure(t, cp.CleanupReport)
			e.clean(t)
			e.during("resolve "+image, func() {
				sb := cp.Sandbox{ID: "sbx-nova", OwnerID: e.Ana.ID, Blueprint: "linux-claude", State: cp.StateProvisioning, ImageDigest: cptest.DigestOf(oldImage)}
				if err := e.Store.CreateSandbox(t.Context(), sb, cp.Quota{}); err != nil {
					t.Error(err)
				}
			})
			if err := e.Images.DeleteNow(t.Context(), e.Admin, oldImage); !errors.Is(err, cp.ErrConflict) || !e.exists(t, oldImage) {
				t.Fatalf("a sandbox nova perdeu a imagem: %v", err)
			}
		})
	}
}

// Um nome que aparece no banco também pede o digest: depois disso, o banco é lido de novo.
func TestNomeNovoNoMeioDaLeitura(t *testing.T) {
	e := cleaner(t, cp.CleanupReport)
	ctx := t.Context()
	e.during("resolve "+oldImage, func() {
		b := cp.Blueprint{ID: "bp-novo", Name: "Novo", Image: twin, CreatedBy: e.Ana.ID, Source: cp.BlueprintSnapshot}
		if err := e.Store.CreateBlueprint(ctx, b); err != nil {
			t.Error(err)
		}
		e.during("resolve "+twin, func() {
			sb := cp.Sandbox{ID: "sbx-nova", OwnerID: e.Ana.ID, Blueprint: "linux-claude", State: cp.StateProvisioning, ImageDigest: cptest.DigestOf(oldImage)}
			if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
				t.Error(err)
			}
		})
	})
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); !errors.Is(err, cp.ErrConflict) || !e.exists(t, oldImage) {
		t.Fatalf("a sandbox nova perdeu a imagem: %v", err)
	}
}

// A sandbox confere a imagem depois de estar no banco: a que está saindo é recusada com o
// motivo, em vez de o ambiente falhar ao nascer.
func TestSandboxNaoAbreComImagemSaindo(t *testing.T) {
	e := setup(t)
	old := e.build(t, "linux-claude")
	b, err := e.Blueprints.ByID(t.Context(), "linux-claude")
	if err != nil {
		t.Fatal(err)
	}
	asked := false
	e.during("rmi "+old.Image, func() {
		asked = true
		var refusal *cp.ImageError
		if _, err := e.Images.Resolve(t.Context(), b.ImageUse(), cp.Rules{}); !errors.As(err, &refusal) || refusal.Code != cp.ImageMissing {
			t.Errorf("saindo: %v", err)
		}
	})
	e.build(t, "linux-claude")
	if !asked {
		t.Fatal("a versão anterior deveria sair")
	}
}

// Entre a última leitura do banco e a exclusão, quem chega vê que a imagem está saindo.
func TestImagemSaindoNaoServeANinguem(t *testing.T) {
	e := cleaner(t, cp.CleanupReport)
	ctx := t.Context()
	use := cp.ImageUse{Image: oldImage, Proof: cp.ImageProof{Digest: cptest.DigestOf(oldImage)}}
	byName := cp.ImageUse{Image: oldImage}
	missing := func(err error) bool {
		var refusal *cp.ImageError
		return errors.As(err, &refusal) && refusal.Code == cp.ImageMissing
	}
	if err := errors.Join(e.Images.Confirm(ctx, use), e.Images.Confirm(ctx, byName), e.Images.Confirm(ctx, cp.ImageUse{Image: "debian:12"})); err != nil {
		t.Fatal(err)
	}
	e.during("rmi", func() {
		if err := e.Images.Confirm(ctx, use); !missing(err) {
			t.Errorf("saindo, pelo conteúdo: %v", err)
		}
		if err := e.Images.Confirm(ctx, byName); !missing(err) {
			t.Errorf("saindo, pelo nome: %v", err)
		}
	})
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); err != nil {
		t.Fatal(err)
	}
	e.prov.Push(oldImage, cptest.DigestOf(oldImage))
	if err := e.Images.Confirm(ctx, use); err != nil {
		t.Fatalf("a marca sai com a exclusão: %v", err)
	}
	e.prov.Push(oldImage, "")
	if err := e.Images.Confirm(ctx, use); !missing(err) {
		t.Fatalf("já saiu: %v", err)
	}
}
