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
	if d := e.cleanup(t).Disk; d.Pending || d.Error != "" {
		t.Fatalf("sem conseguir conferir, vale o que o registry respondeu: %+v", d)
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
