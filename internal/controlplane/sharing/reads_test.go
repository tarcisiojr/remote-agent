package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

func (c *partsScene) set(changes, files *bool) error {
	return c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{ShareID: c.share.ID, Changes: changes, Attachments: files})
}

func (c *partsScene) sees(when string, changes, files bool) {
	c.Helper()
	list, err := c.list(c.Ana, sbx, "main")
	c.must(err)
	if list[0].Changes != changes || list[0].Attachments != files {
		c.Errorf("%s: %+v", when, list[0])
	}
}

// Uma tela que não sabe o que mudou em outra não religa o que o dono desligou.
func TestCadaPedidoMudaSoOQueDiz(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, true)
	c.must(c.set(nil, new(false)))
	c.sees("desligou os anexos", true, false)
	c.must(c.set(new(false), nil))
	c.sees("depois, as mudanças", false, false)
	c.must(c.set(new(true), nil))
	c.sees("ligou só as mudanças", true, false)
}

// O que não se pode ligar é recusado, e o que se pediu para desligar desliga assim mesmo.
func TestRecusaNaoImpedeDeDesligar(t *testing.T) {
	for name, c := range map[string]struct {
		before func(c *partsScene)
		want   string
	}{
		"a política não oferece": {func(c *partsScene) { c.policy(cp.Sharing{}, cp.Sharing{}) }, PartNotOffered},
		"a sandbox é antiga":     {func(c *partsScene) { c.live.list[0].Attachments = false }, SandboxOutdated},
	} {
		t.Run(name, func(t *testing.T) {
			s := newPartsScene(t)
			s.give(true, false)
			reads, _, err := s.s.read(ctx, s.Bia, s.share.ID, cp.ShareChanges, signedIn)
			s.must(err)
			defer reads.Close()
			c.before(s)
			if err := s.set(new(false), new(true)); codeOf(err) != c.want {
				t.Errorf("ligar os anexos: %v", err)
			}
			s.sees("depois da recusa", false, false)
			s.ended(reads, PartOff)
			s.must(s.set(new(true), new(false)))
		})
	}
}

// O dono fica sabendo antes de ligar, e sem contato com a sandbox não se afirma nada.
func TestSandboxQueNaoMostraAnexos(t *testing.T) {
	c := newPartsScene(t)
	outdated := func() bool {
		t.Helper()
		got, err := c.s.Overview(ctx, c.Ana, sbx, "main")
		c.must(err)
		return got.AttachmentsOutdated
	}
	if outdated() {
		t.Error("a sandbox nova mostra anexos")
	}
	c.live.list[0].Attachments = false
	if !outdated() {
		t.Error("a antiga não mostra")
	}
	c.live.err = errors.New("Relay fora do ar")
	if outdated() {
		t.Error("sem contato, não se sabe")
	}
}

// vanish apaga a permissão sem avisar ninguém, como outra réplica ou alguém no banco.
func (c *partsScene) vanish(p cp.SharePart) {
	_, err := c.Store.SetSharePart(ctx, c.share.ID, p, nil, 0)
	c.must(err)
}

// afterCheck roda once entre a primeira conferência do convite e o que vem depois.
type afterCheck struct {
	Store
	once func()
}

func (b *afterCheck) SessionShares(ctx context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	list, err := b.Store.SessionShares(ctx, f)
	if run := b.once; run != nil {
		b.once = nil
		run()
	}
	return list, err
}

// Quem desliga entre a conferência e o registro não acha a leitura para cortar: ela mesma
// confere de novo antes de pedir à sandbox.
func TestPermissaoSomeEntreConferirERegistrar(t *testing.T) {
	for _, p := range cp.ShareParts {
		c := newPartsScene(t)
		c.give(true, true)
		c.s.store = &afterCheck{Store: c.s.store, once: func() { c.vanish(p) }}
		if _, _, err := c.s.read(ctx, c.Bia, c.share.ID, p, signedIn); codeOf(err) != PartNotGiven {
			t.Errorf("%s: %v", p, err)
		}
		if n := len(c.s.watching.list()); n != 0 {
			t.Errorf("%s: %d leituras ficaram", p, n)
		}
	}
}

// E a que some enquanto a sandbox responde, sem corte nenhum, também não é entregue.
func TestPermissaoSomeDuranteAResposta(t *testing.T) {
	c := newPartsScene(t)
	c.give(true, true)
	c.work.asking = func() { c.vanish(cp.ShareChanges) }
	if err := c.changes(c.Bia); codeOf(err) != PartNotGiven {
		t.Errorf("mudanças: %v", err)
	}
	c.files.opening = func() { c.vanish(cp.ShareAttachments) }
	if err := c.shown(c.Bia); codeOf(err) != PartNotGiven {
		t.Errorf("lista de anexos: %v", err)
	}
	c.give(true, true)
	if _, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota.txt", signedIn); codeOf(err) != PartNotGiven {
		t.Errorf("download: %v", err)
	}
}

// Muita gente com o painel aberto não faz a máquina do dono rodar uma consulta por pessoa.
func TestPedidosIguaisUsamUmaConsulta(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q queries
		var asked, now, most atomic.Int32
		release := make(chan struct{})
		fetch := func(ctx context.Context) (json.RawMessage, error) {
			asked.Add(1)
			most.Store(max(most.Load(), now.Add(1)))
			defer now.Add(-1)
			select {
			case <-release:
				return json.RawMessage(`{}`), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		var all sync.WaitGroup
		ask := func(ctx context.Context, path string, want error) {
			all.Go(func() {
				if raw, err := q.ask(ctx, queryKey{sbx, "ana", path}, fetch); !errors.Is(err, want) || err == nil && string(raw) != "{}" {
					t.Errorf("%s: %s %v", path, raw, err)
				}
			})
		}
		gone, leave := context.WithCancelCause(t.Context())
		ask(gone, "", PartOff) // a primeira a pedir perde a permissão, e as outras recebem
		synctest.Wait()
		for range 60 {
			ask(t.Context(), "", nil)
		}
		for i := range 5 {
			ask(t.Context(), fmt.Sprint(i), nil)
		}
		synctest.Wait()
		leave(PartOff)
		synctest.Wait()
		if asked.Load() != sandboxReads || most.Load() != sandboxReads {
			t.Errorf("em andamento: %d pedidas, %d juntas", asked.Load(), most.Load())
		}
		close(release)
		all.Wait()
		synctest.Wait()
		if asked.Load() != 6 || most.Load() != sandboxReads {
			t.Errorf("no fim: %d pedidas, %d juntas", asked.Load(), most.Load())
		}
		// Sem ninguém esperando, a consulta para, e a próxima começa outra.
		release = make(chan struct{})
		alone, leave := context.WithCancelCause(t.Context())
		ask(alone, "", PartOff)
		synctest.Wait()
		leave(PartOff)
		synctest.Wait()
		if now.Load() != 0 || len(q.open) != 0 || len(q.slots) != 0 {
			t.Errorf("sobrou: %d %v %v", now.Load(), q.open, q.slots)
		}
	})
}

// A lista vem de dentro da sandbox, e quem manda nela responde o que quiser.
func TestListaDeAnexosEConferida(t *testing.T) {
	c := newPartsScene(t)
	c.give(false, true)
	good := protocol.Attachment{ID: "1-nota.txt", Name: "nota.txt", Size: 3}
	c.files.list = []protocol.Attachment{
		good, {ID: good.ID, Name: "outro.txt"}, {ID: "../x", Name: "x"}, {ID: "", Name: "x"}, {ID: "2", Name: "x", Size: -1},
		{ID: "3", Name: "x", Size: protocol.MaxUploadSize + 1}, {ID: "4-a", Name: "a/b"}, {ID: "5", Name: "nota\u202efdp.exe"},
	}
	got, err := c.s.Attachments(ctx, c.Bia, c.share.ID, signedIn)
	c.must(err)
	if len(got) != 3 || got[0] != good || got[1].Name != "4-a" || got[2].Name != "nota\ufffdfdp.exe" {
		t.Errorf("lista: %+v", got)
	}
	c.files.list = nil
	for i := range protocol.MaxAttachments + 5 {
		c.files.list = append(c.files.list, protocol.Attachment{ID: fmt.Sprint(i), Name: "x"})
	}
	if got, err := c.s.Attachments(ctx, c.Bia, c.share.ID, signedIn); err != nil || len(got) != protocol.MaxAttachments {
		t.Errorf("%d anexos: %v", len(got), err)
	}
	c.files.list = nil
	file, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota\u202efdp.exe", signedIn)
	c.must(err)
	defer file.Close()
	if file.Name != "nota\ufffdfdp.exe" {
		t.Errorf("nome baixado: %q", file.Name)
	}
}

// drip entrega um byte por vez, com uma espera antes de cada um.
type drip struct{ wait time.Duration }

func (d drip) Read(p []byte) (int, error) {
	time.Sleep(d.wait)
	return copy(p[:1], "x"), nil
}

// O download acaba se a sandbox para de enviar, ou finge que envia; o tempo do navegador
// não conta.
func TestDownloadParadoAcaba(t *testing.T) {
	c := newPartsScene(t)
	c.give(false, true)
	c.s.stallAfter = 50 * time.Millisecond
	c.files.body = drip{time.Millisecond}
	file, err := c.s.Download(ctx, c.Bia, c.share.ID, "nota.txt", signedIn)
	c.must(err)
	defer file.Close()
	limit := time.Now().Add(10 * time.Second)
	for file.Err() == nil && time.Now().Before(limit) {
		_, _ = file.Body.Read(make([]byte, 8))
	}
	if !errors.Is(context.Cause(file), Stalled) {
		t.Errorf("a conta-gotas: %v", context.Cause(file))
	}
	synctest.Test(t, func(t *testing.T) {
		stopped := false
		body := newSteady(io.NopCloser(strings.NewReader(strings.Repeat("x", 3*stallBytes))), stallAfter, func() { stopped = true })
		for range 3 {
			_, _ = io.ReadFull(body, make([]byte, stallBytes))
			time.Sleep(2 * stallAfter) // o navegador é lento
		}
		if synctest.Wait(); stopped {
			t.Error("cortou por causa de quem baixa")
		}
		slow := newSteady(io.NopCloser(drip{2 * stallAfter}), stallAfter, func() { stopped = true })
		_, _ = slow.Read(make([]byte, 1))
		if synctest.Wait(); !stopped {
			t.Error("uma leitura que não volta precisa acabar")
		}
	})
}

// Quando não foi o dono, a auditoria diz por que a permissão acabou.
func TestMotivoDeAPermissaoAcabarSozinha(t *testing.T) {
	for want, do := range map[string]func(c *partsScene){
		"a regra foi desligada":   func(c *partsScene) { c.policy(cp.Sharing{}, cp.Sharing{}) },
		"a sandbox mudou de time": func(c *partsScene) { c.moved.team = new("") },
	} {
		c := newPartsScene(t)
		c.give(false, true)
		do(c)
		c.s.Recheck(ctx)
		if !strings.Contains(c.audited(), "Plataforma session.access_off sessão=main com=bia@x.com acesso=anexos motivo="+want) {
			t.Errorf("%s:\n%s", want, c.audited())
		}
	}
}
