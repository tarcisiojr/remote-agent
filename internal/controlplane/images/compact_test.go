package images_test

import (
	"errors"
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

// onRegistry é o cleaner com as imagens no registry do cluster, que a plataforma pode parar.
func onRegistry(t *testing.T) *env {
	t.Helper()
	e := cleaner(t, cp.CleanupReport)
	e.prov.Compactable = true
	return e
}

func (e *env) called(call string) int {
	return len(slices.DeleteFunc(slices.Clone(e.Prov.Calls), func(c string) bool { return c != call }))
}

func TestRecuperarODiscoAPedido(t *testing.T) {
	e := onRegistry(t)
	ctx := t.Context()
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); err != nil {
		t.Fatal(err)
	}
	if d := e.cleanup(t).Disk; d == nil || !d.Available || !d.Pending || d.PendingBytes == 0 || d.LastAt != nil {
		t.Fatalf("apagada, ela ainda ocupa o disco: %+v", d)
	}
	e.after(t, time.Hour)
	if e.called("compact") != 0 {
		t.Fatal("sem pedido nem hora marcada, o registry não para")
	}
	if err := e.Images.RequestCompact(ctx, e.Admin); err != nil {
		t.Fatal(err)
	}
	if err := e.Images.RequestCompact(ctx, e.Admin); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("pedida duas vezes: %v", err)
	}
	// Com um build em curso, ela espera.
	e.Prov.Fail["compact"] = provider.ErrRegistryBusy
	e.clean(t)
	if d := e.cleanup(t).Disk; d.RequestedAt == nil || d.Error != "" || d.StoppedAt != nil {
		t.Fatalf("ocupado: %+v", d)
	}
	delete(e.Prov.Fail, "compact")
	e.prov.Compact = func(stopping func() error) error {
		err := stopping()
		if c, _ := e.Store.ImageCleanup(ctx); c.StoppedAt == nil {
			t.Error("a parada precisa estar no banco antes de acontecer")
		}
		return err
	}
	e.clean(t)
	if d := e.cleanup(t).Disk; d.RequestedAt != nil || d.StoppedAt != nil || d.Pending || d.PendingBytes != 0 || d.LastAt == nil || !d.LastAt.Equal(e.now) {
		t.Fatalf("recuperado: %+v", d)
	}
	if got := e.audited(t, "images.compact"); len(got) != 2 || !slices.Contains(got, "concluída") {
		t.Fatalf("auditoria: %q", got)
	}
}

func TestRecuperarODiscoNaHoraMarcada(t *testing.T) {
	e := onRegistry(t) // meio-dia em UTC, 9h em São Paulo
	hour := 10
	if err := e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupReport, CompactHour: &hour, TimeZone: "America/Sao_Paulo"}); err != nil {
		t.Fatal(err)
	}
	e.after(t, time.Hour)
	if e.called("compact") != 0 {
		t.Fatal("sem nada a recuperar, o registry não para")
	}
	if err := e.Images.DeleteNow(t.Context(), e.Admin, oldImage); err != nil {
		t.Fatal(err)
	}
	e.after(t, -time.Hour)
	if e.called("compact") != 0 {
		t.Fatal("ainda não são dez horas")
	}
	e.Prov.Fail["compact"] = errors.New("sem permissão")
	e.now = e.now.Add(time.Hour)
	if err := e.Images.Clean(t.Context()); err == nil {
		t.Fatal("a falha aparece na rotina")
	}
	if d := e.cleanup(t).Disk; d.Error != "sem permissão" || !d.Pending || d.StoppedAt != nil {
		t.Fatalf("falha antes de parar: %+v", d)
	}
	delete(e.Prov.Fail, "compact")
	e.after(t, time.Minute)
	if e.called("compact") != 1 {
		t.Fatal("não insiste a cada minuto")
	}
	e.after(t, day-time.Minute)
	if d := e.cleanup(t).Disk; e.called("compact") != 2 || d.Pending || d.Error != "" || *d.Hour != 10 || d.TimeZone != "America/Sao_Paulo" {
		t.Fatalf("no dia seguinte: %+v", d)
	}
}

// Uma falha da coleta de lixo não impede o registry de subir: só dá para vê-la conferindo.
func TestDiscoQueNaoVoltou(t *testing.T) {
	e := onRegistry(t)
	ctx := t.Context()
	if err := errors.Join(e.Images.DeleteNow(ctx, e.Admin, oldImage), e.Images.RequestCompact(ctx, e.Admin)); err != nil {
		t.Fatal(err)
	}
	e.prov.Kept = map[string]bool{cptest.DigestOf(oldImage): true}
	e.clean(t)
	if d := e.cleanup(t).Disk; !d.Pending || d.LastAt != nil || !strings.Contains(d.Error, "initContainer compact") || d.RequestedAt != nil || d.StoppedAt != nil {
		t.Fatalf("o conteúdo continua lá: %+v", d)
	}
	e.prov.Kept = nil
	e.Prov.Fail["layer"] = errors.New("rede")
	if err := e.Images.RequestCompact(ctx, e.Admin); err != nil {
		t.Fatal(err)
	}
	e.clean(t)
	if d := e.cleanup(t).Disk; !d.Pending || d.Error != "" || d.LastAt != nil || d.Doubt == "" {
		t.Fatalf("sem conferir, ela não é dada como feita: %+v", d)
	}
	if got := e.audited(t, "images.compact"); slices.Contains(got, "concluída") || !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "não conferida: ") }) {
		t.Fatalf("auditoria: %q", got)
	}
}

// Apagar uma versão antiga não deixa o que conferir: a recuperação não vira "concluída".
func TestRecuperacaoSemOQueConferir(t *testing.T) {
	e := onRegistry(t)
	ctx := t.Context()
	e.Images.Discard(ctx, []string{oldImage})
	if err := e.Images.RequestCompact(ctx, e.Admin); err != nil {
		t.Fatal(err)
	}
	e.clean(t)
	if d := e.cleanup(t).Disk; d.Pending || d.Doubt == "" || d.Error != "" || d.LastAt == nil || d.Paused {
		t.Fatalf("feita, e não conferida: %+v", d)
	}
	if got := e.audited(t, "images.compact"); slices.Contains(got, "concluída") {
		t.Fatalf("auditoria: %q", got)
	}
}

// A parte conferida é só da imagem apagada: a que ela divide com outra sem uso continua no
// registry, e não quer dizer que a coleta falhou.
func TestParteConferidaESoDaImagemApagada(t *testing.T) {
	e := cleaner(t, cp.CleanupOff)
	ctx := t.Context()
	e.prov.Compactable = true
	other := "remote-agents/blueprint-antigo:2-cccc"
	e.prov.Push(other, cptest.DigestOf(other))
	e.prov.Parts = map[string]map[string]int64{oldImage: {"sha256:dividida": 9e6, "sha256:propria": 1e6}, other: {"sha256:dividida": 9e6}}
	e.prov.Kept = map[string]bool{"sha256:dividida": true}
	e.configure(t, cp.CleanupReport)
	e.clean(t)
	remove := func(image string) cp.ImageCleanup {
		t.Helper()
		if err := errors.Join(e.Images.DeleteNow(ctx, e.Admin, image), e.Images.RequestCompact(ctx, e.Admin)); err != nil {
			t.Fatal(err)
		}
		c, _ := e.Store.ImageCleanup(ctx)
		e.clean(t)
		return c
	}
	if c := remove(oldImage); c.Probe != oldImage+"@sha256:propria" {
		t.Fatalf("sonda: %q", c.Probe)
	}
	if d := e.cleanup(t).Disk; d.Pending || d.Error != "" || d.Doubt != "" {
		t.Fatalf("a coleta deu certo: %+v", d)
	}
	// A outra não tinha nenhuma parte só dela quando a lista foi feita.
	if c := remove(other); c.Probe != "" {
		t.Fatalf("sonda sem parte própria: %q", c.Probe)
	}
}

// Uma imagem nova passou a usar a parte antes da coleta.
func TestParteQueVoltouASerUsada(t *testing.T) {
	e := onRegistry(t)
	ctx := t.Context()
	if err := errors.Join(e.Images.DeleteNow(ctx, e.Admin, oldImage), e.Images.RequestCompact(ctx, e.Admin)); err != nil {
		t.Fatal(err)
	}
	e.prov.Push(twin, cptest.DigestOf(oldImage))
	e.prov.Kept = map[string]bool{cptest.DigestOf(oldImage): true}
	e.clean(t)
	if d := e.cleanup(t).Disk; d.Error != "" || d.Doubt == "" || d.Pending {
		t.Fatalf("não é falha da coleta: %+v", d)
	}
}

// daily marca a hora de agora para a recuperação, com uma imagem apagada.
func daily(t *testing.T) *env {
	t.Helper()
	e := onRegistry(t)
	hour := e.now.Hour()
	if err := errors.Join(e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupReport, CompactHour: &hour, TimeZone: "UTC"}),
		e.Images.DeleteNow(t.Context(), e.Admin, oldImage)); err != nil {
		t.Fatal(err)
	}
	return e
}

// O registry não para todo dia à toa: duas vezes sem o disco voltar, e só a pedido.
func TestDesisteDeRecuperarSozinha(t *testing.T) {
	e := daily(t)
	e.prov.Kept = map[string]bool{cptest.DigestOf(oldImage): true}
	for range 5 {
		e.after(t, day)
	}
	if d := e.cleanup(t).Disk; e.called("compact") != 2 || !d.Paused || d.Error == "" || !d.Pending {
		t.Fatalf("paradas: %d, %+v", e.called("compact"), d)
	}
	e.prov.Kept = nil
	if err := e.Images.RequestCompact(t.Context(), e.Admin); err != nil {
		t.Fatal(err)
	}
	e.clean(t)
	if d := e.cleanup(t).Disk; e.called("compact") != 3 || d.Paused || d.Error != "" || d.Pending {
		t.Fatalf("a pedido, ela volta a valer: %+v", d)
	}
}

// Desligada, a limpeza não para o registry sozinha; a pedido, continua.
func TestDesligadaNaoParaORegistry(t *testing.T) {
	e := daily(t)
	hour := e.now.Hour()
	if err := e.Images.Configure(t.Context(), e.Admin, images.CleanupSettings{Mode: cp.CleanupOff, CompactHour: &hour, TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	e.after(t, day)
	if e.called("compact") != 0 {
		t.Fatal("parou o registry com a limpeza desligada")
	}
	if err := e.Images.RequestCompact(t.Context(), e.Admin); err != nil {
		t.Fatal(err)
	}
	e.clean(t)
	if e.called("compact") != 1 {
		t.Fatal("a pedido, ela roda")
	}
}

// A coleta passou do prazo e terminou bem: quando o registry volta, ela conta.
func TestColetaDemoradaContaComoFeita(t *testing.T) {
	e := daily(t)
	e.prov.Compact = func(stopping func() error) error { return errors.Join(stopping(), errors.New("prazo")) }
	e.Prov.Fail["start-registry"] = errors.New("ainda coletando")
	if err := e.Images.Clean(t.Context()); err == nil {
		t.Fatal("a demora aparece")
	}
	delete(e.Prov.Fail, "start-registry")
	e.clean(t)
	if d := e.cleanup(t).Disk; d.Pending || d.Error != "" || d.LastAt == nil || d.StoppedAt != nil {
		t.Fatalf("ela terminou: %+v", d)
	}
	if got := e.audited(t, "images.compact"); !slices.Contains(got, "concluída") {
		t.Fatalf("auditoria: %q", got)
	}
	e.after(t, day)
	if e.called("compact") != 1 {
		t.Fatal("parou de novo sem ter o que recuperar")
	}
}

// Se o control plane cai, ou o registry não volta, religá-lo vem antes de tudo.
func TestRegistryParadoEReligado(t *testing.T) {
	e := onRegistry(t)
	ctx := t.Context()
	if err := e.Images.RequestCompact(ctx, e.Admin); err != nil {
		t.Fatal(err)
	}
	e.prov.Compact = func(stopping func() error) error { return errors.Join(stopping(), errors.New("não voltou")) }
	e.Prov.Fail["start-registry"] = errors.New("sem resposta")
	if err := e.Images.Clean(ctx); err == nil || !strings.Contains(err.Error(), "não voltou") {
		t.Fatalf("a falha aparece: %v", err)
	}
	if d := e.cleanup(t).Disk; d.StoppedAt == nil || d.Error != "não voltou" {
		t.Fatalf("continua parado: %+v", d)
	}
	lists := e.called("images")
	e.restart(true) // outra partida
	e.prov.Compactable = true
	e.now = e.now.Add(2 * day)
	if err := e.Images.Clean(ctx); err == nil || e.called("images") != lists {
		t.Fatalf("com o registry parado, nada mais roda: %v", err)
	}
	if err := e.Images.RequestCompact(ctx, e.Admin); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("pedir com ele parado: %v", err)
	}
	delete(e.Prov.Fail, "start-registry")
	e.clean(t)
	if d := e.cleanup(t).Disk; d.StoppedAt != nil || e.called("images") != lists+1 {
		t.Fatalf("religado: %+v", d)
	}
}

func TestRecuperarODiscoComOBancoForaDoAr(t *testing.T) {
	e := onRegistry(t)
	ctx := t.Context()
	e.db.Fail("UpdateImageCleanup")
	if err := e.Images.RequestCompact(ctx, e.Admin); !errors.Is(err, storetest.ErrInjected) {
		t.Fatalf("pedir: %v", err)
	}
	if err := e.Images.DeleteNow(ctx, e.Admin, oldImage); err != nil {
		t.Fatalf("sem anotar o disco, a imagem sai do mesmo jeito: %v", err)
	}
	e.db.Fail()
	if err := e.Images.RequestCompact(ctx, e.Admin); err != nil {
		t.Fatal(err)
	}
	e.prov.Compact = func(stopping func() error) error {
		e.db.Fail("UpdateImageCleanup")
		return stopping()
	}
	if err := e.Images.Clean(ctx); !errors.Is(err, storetest.ErrInjected) {
		t.Fatalf("sem gravar a parada, ela não acontece: %v", err)
	}
	e.db.Fail()
	if c, _ := e.Store.ImageCleanup(ctx); c.StoppedAt != nil {
		t.Fatalf("não parou: %+v", c)
	}
	e.prov.Compact = func(stopping func() error) error {
		err := stopping()
		e.db.Fail("UpdateImageCleanup")
		return err
	}
	if err := e.Images.Clean(ctx); !errors.Is(err, storetest.ErrInjected) {
		t.Fatalf("o fim que não foi gravado: %v", err)
	}
	e.db.Fail()
	e.prov.Compact = nil
	e.clean(t)
	if d := e.cleanup(t).Disk; d.StoppedAt != nil {
		t.Fatalf("a próxima rodada confere e fecha: %+v", d)
	}
}

func TestRecuperarODiscoSemAOpcaoDoChart(t *testing.T) {
	e := cleaner(t, cp.CleanupReport)
	if err := e.Images.RequestCompact(t.Context(), e.Admin); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "registry.compact.enabled") {
		t.Fatalf("diz o que ligar: %v", err)
	}
	if e.cleanup(t).Disk != nil {
		t.Fatal("no Docker não há o que recuperar")
	}
}
