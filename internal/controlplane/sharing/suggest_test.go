package sharing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

func (c *scene) suggester(email string) Share {
	c.Helper()
	got, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: email, Seconds: 3600, Level: cp.ShareSuggest})
	if err != nil || len(got) != 1 || got[0].Level != cp.ShareSuggest {
		c.Fatalf("convite a %s: %+v %v", email, got, err)
	}
	return got[0]
}

func (c *scene) suggest(share Share, text string) Suggestion {
	c.Helper()
	got, err := c.s.Suggest(ctx, c.Bia, share.ID, text)
	c.must(err)
	return got
}

func (c *scene) accept(o Suggestion) (Suggestion, error) {
	return c.s.Accept(ctx, c.Ana, sbx, o.ID, Acceptance{Digest: o.Digest})
}

// pending são os textos que esperam a Ana.
func (c *scene) pending() string {
	c.Helper()
	o, err := c.s.Overview(ctx, c.Ana, sbx, "main")
	c.must(err)
	out := []string{}
	for _, g := range o.Suggestions {
		out = append(out, g.Text)
	}
	return strings.Join(out, "|")
}

// status é como a sugestão aparece para quem a fez.
func (c *scene) status(share Share, id string) string {
	c.Helper()
	list, err := c.s.Suggested(ctx, c.Bia, share.ID)
	c.must(err)
	for _, o := range list {
		if o.ID == id {
			return string(o.State) + "/" + string(o.Delivery)
		}
	}
	return "nenhuma"
}

func refusedWith(err error, code string) bool {
	no, ok := errors.AsType[*Refusal](err)
	return ok && no.Code == code && no.Message != ""
}

// O que chega ao agente é, byte a byte, o que o dono viu.
func TestSugerirEAceitar(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	if got, err := c.s.Received(ctx, c.Bia); err != nil || !got[0].CanSuggest {
		t.Errorf("convite recebido: %+v %v", got, err)
	}
	o := c.suggest(share, " roda os testes\nde novo; ")
	const line = "Sugestão de Bia: roda os testes de novo;"
	if o.Text != line || o.Name != "Bia" || o.State != cp.SuggestionPending || !o.ExpiresAt.Equal(o.CreatedAt.Add(30*time.Minute)) {
		t.Errorf("guardada: %+v", o)
	}
	if c.pending() != line || c.typist.count() != 0 {
		t.Errorf("antes do aceite: %q, digitou %d", c.pending(), c.typist.count())
	}
	got, err := c.s.Accept(ctx, c.Ana, sbx, o.ID, Acceptance{Digest: o.Digest, LineEmpty: true})
	if err != nil || got.State != cp.SuggestionAccepted || got.Delivery != cp.DeliverySent {
		t.Fatalf("aceite: %+v %v", got, err)
	}
	if want := fmt.Sprintf("sbx-1/main %d true %s", born.Unix(), line); len(c.typist.typed) != 1 || c.typist.typed[0] != want {
		t.Errorf("no terminal: %q", c.typist.typed)
	}
	if c.pending() != "" || c.status(share, o.ID) != "accepted/sent" {
		t.Errorf("depois: %q, %s", c.pending(), c.status(share, o.ID))
	}
	if _, err := c.accept(o); !refusedWith(err, SuggestionAnswered) || c.typist.count() != 1 {
		t.Errorf("de novo: %v", err)
	}
	log := c.audited()
	for _, want := range []string{"nível=suggest", "Bia session.suggest sessão=main sugestão=" + o.ID + " de=bia@x.com tamanho=40", "Ana session.suggest_accept sessão=main sugestão=" + o.ID + " de=bia@x.com tamanho=40 entrega=sent"} {
		if !strings.Contains(log, want) {
			t.Errorf("auditoria sem %q:\n%s", want, log)
		}
	}
}

// Sem o aceite, nada é digitado.
func TestSemAceiteNadaEhDigitado(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	refused, gone, late, copied := c.suggest(share, "um"), c.suggest(share, "dois"), c.suggest(share, "três"), Suggestion{}
	c.must(c.s.Refuse(ctx, c.Ana, sbx, refused.ID))
	c.must(c.s.Withdraw(ctx, c.Bia, share.ID, gone.ID))
	copied = c.suggest(share, "quatro")
	got, err := c.s.Accept(ctx, c.Ana, sbx, copied.ID, Acceptance{Digest: copied.Digest, Copied: true})
	if err != nil || got.Delivery != cp.DeliveryCopied {
		t.Errorf("copiada: %+v %v", got, err)
	}
	if _, err := c.s.Accept(ctx, c.Ana, sbx, copied.ID, Acceptance{Digest: copied.Digest, Copied: true}); !refusedWith(err, SuggestionAnswered) {
		t.Errorf("copiada de novo: %v", err)
	}
	for _, o := range []Suggestion{refused, gone} {
		if _, err := c.accept(o); !refusedWith(err, SuggestionAnswered) {
			t.Errorf("aceitar a respondida: %v", err)
		}
	}
	c.pass(30 * time.Minute)
	for _, fresh := range []bool{false, true} { // antes e depois da limpeza
		if fresh {
			c.must(c.s.Refresh(ctx))
		}
		if _, err := c.accept(late); !refusedWith(err, SuggestionExpired) || c.pending() != "" {
			t.Errorf("vencida: %v", err)
		}
		if err := c.s.Refuse(ctx, c.Ana, sbx, late.ID); !refusedWith(err, SuggestionExpired) {
			t.Errorf("recusar a vencida: %v", err)
		}
		if err := c.s.Withdraw(ctx, c.Bia, share.ID, late.ID); !refusedWith(err, SuggestionExpired) {
			t.Errorf("retirar a vencida: %v", err)
		}
		for id, want := range map[string]string{refused.ID: "refused/", gone.ID: "withdrawn/", late.ID: "expired/", copied.ID: "accepted/copied"} {
			if got := c.status(share, id); got != want {
				t.Errorf("%s, esperado %s", got, want)
			}
		}
	}
	if c.typist.count() != 0 {
		t.Errorf("digitou: %q", c.typist.typed)
	}
	log := c.audited()
	for _, want := range []string{"Ana session.suggest_refuse sessão=main sugestão=" + refused.ID, "Bia session.suggest_withdraw sessão=main sugestão=" + gone.ID, "entrega=copied"} {
		if !strings.Contains(log, want) {
			t.Errorf("auditoria sem %q:\n%s", want, log)
		}
	}
	// As respostas somem depois de um dia; a que venceu, meia hora mais tarde.
	share2, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: "bia@x.com", Seconds: 86400, Level: cp.ShareSuggest})
	c.must(err)
	c.pass(23*time.Hour + 45*time.Minute)
	c.must(c.s.Refresh(ctx))
	if got, err := c.s.Suggested(ctx, c.Bia, share2[0].ID); err != nil || len(got) != 1 || got[0].ID != late.ID {
		t.Errorf("depois de um dia: %+v %v", got, err)
	}
}

func TestQuemNaoSugereNemResponde(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	o := c.suggest(share, "um")
	for name, user := range map[string]cp.User{"a própria convidada": c.Bia, "administrador e maintainer": c.Admin, "de fora": c.duda} {
		_, accept := c.s.Accept(ctx, user, sbx, o.ID, Acceptance{Digest: o.Digest})
		for what, err := range map[string]error{"aceitar": accept, "recusar": c.s.Refuse(ctx, user, sbx, o.ID)} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s, %s: %v", name, what, err)
			}
		}
	}
	for name, user := range map[string]cp.User{"dona": c.Ana, "administrador e maintainer": c.Admin, "de fora": c.duda, "ninguém": {}} {
		_, create := c.s.Suggest(ctx, user, share.ID, "x")
		_, list := c.s.Suggested(ctx, user, share.ID)
		for what, err := range map[string]error{"sugerir": create, "ver": list, "retirar": c.s.Withdraw(ctx, user, share.ID, o.ID)} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s, %s com o convite de outra pessoa: %v", name, what, err)
			}
		}
	}
	// Administrador, só pelo nome; e cada pessoa só mexe nas próprias.
	admin := c.suggester(c.Admin.Email)
	if _, err := c.s.Suggest(ctx, c.Admin, admin.ID, "dois"); err != nil {
		t.Errorf("administrador convidado pelo nome: %v", err)
	}
	if got, err := c.s.Suggested(ctx, c.Admin, admin.ID); err != nil || len(got) != 1 || got[0].Name != c.Admin.Name {
		t.Errorf("as dele: %+v %v", got, err)
	}
	if err := c.s.Withdraw(ctx, c.Admin, admin.ID, o.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("retirar a de outra pessoa: %v", err)
	}
	if err := c.s.Withdraw(ctx, c.Bia, share.ID, ""); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sem dizer qual: %v", err)
	}
	// Só para ver, e texto que não serve.
	watch := c.invite("bia@x.com")
	if _, err := c.s.Suggest(ctx, c.Bia, watch.ID, "x"); !refusedWith(err, SuggestNotAllowed) {
		t.Errorf("só vendo: %v", err)
	}
	if _, err := c.s.Suggest(ctx, c.Admin, admin.ID, "a\u200bb"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("com um invisível: %v", err)
	}
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: "bia@x.com", Seconds: 3600, Level: "conduct"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("nível que não existe: %v", err)
	}
	if c.typist.count() != 0 {
		t.Errorf("digitou: %q", c.typist.typed)
	}
}

// afterReserve faz uma mudança logo depois da reserva de uma sugestão.
type afterReserve struct {
	Store
	then func()
}

func (s *afterReserve) MoveSuggestion(ctx context.Context, id, digest string, from, to cp.SuggestionStatus, now time.Time) (cp.Suggestion, error) {
	o, err := s.Store.MoveSuggestion(ctx, id, digest, from, to, now)
	if to == delivering {
		s.then()
	}
	return o, err
}

// O que muda entre sugerir e aceitar vale na hora do aceite. A mudança vem
// antes do pedido ou, tarde, depois da reserva, quando a primeira conferência já passou.
func TestOQueImpedeOAceite(t *testing.T) {
	for name, change := range map[string]func(*scene, Share){
		"revogado":         func(c *scene, share Share) { c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{ID: share.ID})) },
		"saiu do time":     func(c *scene, _ Share) { c.must(c.Store.RemoveMember(ctx, "web", c.Bia.ID)) },
		"bloqueada":        func(c *scene, _ Share) { c.must(c.Store.SetUserAccess(ctx, c.Bia.ID, cp.RoleDev, true)) },
		"rebaixado":        func(c *scene, _ Share) { c.invite("bia@x.com") },
		"política do time": func(c *scene, _ Share) { c.policy(cp.Sharing{}, cp.Sharing{Suggest: new(false)}) },
		"política geral":   func(c *scene, _ Share) { c.policy(cp.Sharing{Suggest: new(false)}, cp.Sharing{}) },
		"nem ver":          func(c *scene, _ Share) { c.policy(cp.Sharing{Watch: new(false)}, cp.Sharing{}) },
		"suspensa": func(c *scene, _ Share) {
			c.must(c.Store.UpdateSandbox(ctx, sbx, cp.StateRunning, cp.StateSuspending, "", ""))
		},
		"sessão trocada": func(c *scene, _ Share) {
			c.live.list[0].Sessions = []protocol.SessionInfo{{Name: "main", CreatedAt: born.Add(time.Second)}}
		},
		"sessão encerrada":   func(c *scene, _ Share) { c.live.list[0].Sessions = nil },
		"sandbox fora do ar": func(c *scene, _ Share) { c.live.list = nil },
	} {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, tarde=%v", name, late), func(t *testing.T) {
				c := newScene(t)
				share := c.suggester("bia@x.com")
				o := c.suggest(share, "um")
				if late {
					c.s.store = &afterReserve{Store: c.db, then: func() { change(c, share) }}
				} else {
					change(c, share)
				}
				if got, err := c.accept(o); err == nil {
					t.Errorf("aceitou: %+v", got)
				}
				if c.typist.count() != 0 {
					t.Errorf("digitou: %q", c.typist.typed)
				}
				// Nada fica como aceito, e a limpeza não acha entrega pela metade.
				c.must(c.s.Refresh(ctx))
				list, err := c.Store.Suggestions(ctx, cp.SuggestionFilter{ID: o.ID})
				c.must(err)
				if len(list) > 0 && list[0].State == cp.SuggestionAccepted {
					t.Errorf("ficou %+v", list[0].Status())
				}
			})
		}
	}
}

// Rebaixar o nível ou desligar a regra retira as que esperam, e o convite segue para
// ver.
func TestSugestoesDeQuemNaoSugereMais(t *testing.T) {
	for name, change := range map[string]func(*scene){
		"só deixar ver": func(c *scene) { c.invite("bia@x.com") },
		"política": func(c *scene) {
			c.policy(cp.Sharing{Suggest: new(false)}, cp.Sharing{})
			c.must(c.s.Refresh(ctx))
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			share := c.suggester("bia@x.com")
			o := c.suggest(share, "um")
			w := c.open(c.Bia, share.ID)
			change(c)
			c.alive(w)
			if got := c.status(share, o.ID); got != "withdrawn/" || c.pending() != "" {
				t.Errorf("ficou %s", got)
			}
			if got, err := c.s.Received(ctx, c.Bia); err != nil || len(got) != 1 || got[0].CanSuggest {
				t.Errorf("convite: %+v %v", got, err)
			}
			if !strings.Contains(c.audited(), cp.Platform.Name+" session.suggest_withdraw") {
				t.Errorf("auditoria:\n%s", c.audited())
			}
		})
	}
	c := newScene(t)
	c.policy(cp.Sharing{Suggest: new(false)}, cp.Sharing{})
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: "bia@x.com", Seconds: 3600, Level: cp.ShareSuggest}); !refusedWith(err, SuggestNotAllowed) {
		t.Errorf("convidar para sugerir sem a regra: %v", err)
	}
}

// O texto que o dono não leu não passa.
func TestAceiteDeOutroTexto(t *testing.T) {
	c := newScene(t)
	o := c.suggest(c.suggester("bia@x.com"), "um")
	o.Digest = strings.Repeat("0", 64)
	if _, err := c.accept(o); !refusedWith(err, SuggestionChanged) || c.typist.count() != 0 {
		t.Errorf("com outro digest: %v", err)
	}
	if _, err := c.s.Accept(ctx, c.Ana, sbx, o.ID, Acceptance{Copied: true}); !refusedWith(err, SuggestionChanged) {
		t.Errorf("sem digest: %v", err)
	}
}

func TestDezAceitesDaMesmaSugestao(t *testing.T) {
	c := newScene(t)
	o := c.suggest(c.suggester("bia@x.com"), "um")
	c.typist.answer = func() (cp.SuggestionDelivery, error) { time.Sleep(20 * time.Millisecond); return cp.DeliverySent, nil }
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := c.accept(o); err != nil && !refusedWith(err, SuggestionAnswered) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if c.typist.count() != 1 {
		t.Errorf("digitou %d vezes", c.typist.count())
	}
}

// A recusa certa devolve a sugestão; qualquer dúvida, não.
func TestOQueASandboxResponde(t *testing.T) {
	for name, c := range map[string]struct {
		delivery cp.SuggestionDelivery
		err      error
		code     string
		status   string
	}{
		"trabalhando":        {"", &cp.NotTypedError{Code: "agent_busy"}, "agent_busy", "pending/"},
		"pede resposta":      {"", &cp.NotTypedError{Code: "agent_waiting"}, "agent_waiting", "pending/"},
		"não sei":            {"", &cp.NotTypedError{Code: "agent_unknown"}, "agent_unknown", "pending/"},
		"rascunho":           {"", &cp.NotTypedError{Code: "draft"}, "draft", "pending/"},
		"sem o Enter":        {cp.DeliveryUnsent, nil, "", "accepted/unsent"},
		"queda":              {"", errors.New("conexão caiu"), "", "accepted/unknown"},
		"desconhecida":       {cp.DeliveryUnknown, nil, "", "accepted/unknown"},
		"resposta estranha":  {"copied", nil, "", "accepted/unknown"},
		"resposta sem nada":  {"", nil, "", "accepted/unknown"},
		"entregue com falha": {cp.DeliverySent, errors.New("resposta truncada"), "", "accepted/unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newScene(t)
			share := s.suggester("bia@x.com")
			o := s.suggest(share, "um")
			s.typist.answer = func() (cp.SuggestionDelivery, error) { return c.delivery, c.err }
			got, err := s.accept(o)
			if c.code == "" && err != nil || c.code != "" && !refusedWith(err, c.code) {
				t.Errorf("%+v %v", got, err)
			}
			if got := s.status(share, o.ID); got != c.status {
				t.Errorf("ficou %s, esperado %s", got, c.status)
			}
			s.typist.answer = nil
			if _, err := s.accept(o); (err == nil) != (c.code != "") {
				t.Errorf("aceitar de novo: %v", err)
			}
		})
	}
	s := newScene(t)
	o := s.suggest(s.suggester("bia@x.com"), "um")
	s.typist.answer = func() (cp.SuggestionDelivery, error) { return "", &cp.NotTypedError{Code: "session_not_found"} }
	if _, err := s.accept(o); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sem a sessão: %v", err)
	}
}

// Um control plane que cai no meio da entrega não a repete.
func TestEntregaInterrompidaNaoSeRepete(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	o := c.suggest(share, "um")
	_, err := c.Store.MoveSuggestion(ctx, o.ID, "", waiting, delivering, c.clock)
	c.must(err)
	if _, err := c.accept(o); !refusedWith(err, SuggestionAnswered) {
		t.Errorf("a caminho: %v", err)
	}
	c.pass(stuckAfter + time.Second)
	c.must(c.s.Refresh(ctx))
	if got := c.status(share, o.ID); got != "accepted/unknown" || c.typist.count() != 0 {
		t.Errorf("ficou %s", got)
	}
}

// O dono que fecha a página no meio não deixa a entrega sem resposta, nem o banco que
// falha depois dela faz a tela dizer que não foi.
func TestAceiteQueTerminaSozinho(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	o := c.suggest(share, "um")
	asking, leave := context.WithCancel(ctx)
	c.typist.answer = func() (cp.SuggestionDelivery, error) { leave(); return cp.DeliverySent, nil }
	if _, err := c.s.Accept(asking, c.Ana, sbx, o.ID, Acceptance{Digest: o.Digest}); err != nil || c.status(share, o.ID) != "accepted/sent" {
		t.Errorf("sem ninguém esperando: %v, %s", err, c.status(share, o.ID))
	}
	second := c.suggest(share, "dois")
	c.typist.answer = func() (cp.SuggestionDelivery, error) { c.db.Fail("MoveSuggestion"); return cp.DeliverySent, nil }
	if got, err := c.accept(second); err != nil || got.Delivery != cp.DeliverySent {
		t.Errorf("com o banco fora do ar: %+v %v", got, err)
	}
	c.db.Fail()
	if c.typist.count() != 2 || !strings.Contains(c.audited(), second.ID+" de=bia@x.com tamanho=21 entrega=sent") {
		t.Errorf("auditoria:\n%s", c.audited())
	}
}

func TestLimitesDeSugestoes(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	for i := range 3 {
		c.suggest(share, fmt.Sprint("ideia ", i))
	}
	if _, err := c.s.Suggest(ctx, c.Bia, share.ID, "mais uma"); !refusedWith(err, TooManySuggestions) {
		t.Errorf("a quarta: %v", err)
	}
	list, err := c.s.Suggested(ctx, c.Bia, share.ID)
	c.must(err)
	c.must(c.s.Withdraw(ctx, c.Bia, share.ID, list[0].ID))
	if _, err := c.s.Suggest(ctx, c.Bia, share.ID, "ideia  1"); !refusedWith(err, SuggestionRepeated) {
		t.Errorf("repetida: %v", err)
	}
	for i := range 17 {
		c.must(c.s.Withdraw(ctx, c.Bia, share.ID, c.suggest(share, fmt.Sprint("outra ", i)).ID))
	}
	if _, err := c.s.Suggest(ctx, c.Bia, share.ID, "a vigésima primeira"); !refusedWith(err, TooManySuggestions) {
		t.Errorf("em uma hora: %v", err)
	}
	// O prazo não passa do fim do convite.
	c.pass(50 * time.Minute)
	short := c.suggester("bia@x.com")
	c.pass(50 * time.Minute)
	if o := c.suggest(short, "no fim"); !o.ExpiresAt.Equal(short.ExpiresAt) {
		t.Errorf("vence em %v, e o convite em %v", o.ExpiresAt, short.ExpiresAt)
	}
}

// Sem contato com a sandbox, ninguém sugere, mas dá para retirar e copiar.
func TestSugestoesSemContatoComASandbox(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	first, second := c.suggest(share, "um"), c.suggest(share, "dois")
	c.live.err = errors.New("relay fora do ar")
	if _, err := c.s.Suggest(ctx, c.Bia, share.ID, "três"); !refusedWith(err, SessionUnconfirmed) {
		t.Errorf("sugerir: %v", err)
	}
	if _, err := c.accept(first); !refusedWith(err, SessionUnconfirmed) {
		t.Errorf("aceitar: %v", err)
	}
	c.must(c.s.Withdraw(ctx, c.Bia, share.ID, first.ID))
	if _, err := c.s.Accept(ctx, c.Ana, sbx, second.ID, Acceptance{Digest: second.Digest, Copied: true}); err != nil {
		t.Errorf("copiar: %v", err)
	}
}

func TestSugestoesComOBancoForaDoAr(t *testing.T) {
	c := newScene(t)
	share := c.suggester("bia@x.com")
	o := c.suggest(share, "um")
	for call, methods := range map[string]struct {
		fail []string
		do   func() error
	}{
		"sugerir": {[]string{"SessionShares", "PutSuggestion"}, func() error { _, err := c.s.Suggest(ctx, c.Bia, share.ID, "x"); return err }},
		"ver":     {[]string{"SessionShares", "Suggestions"}, func() error { _, err := c.s.Suggested(ctx, c.Bia, share.ID); return err }},
		"retirar": {[]string{"SessionShares", "Suggestions", "MoveSuggestion"}, func() error { return c.s.Withdraw(ctx, c.Bia, share.ID, o.ID) }},
		"recusar": {[]string{"GetSandbox", "SessionShares", "Suggestions", "MoveSuggestion"}, func() error { return c.s.Refuse(ctx, c.Ana, sbx, o.ID) }},
		"aceitar": {[]string{"GetSandbox", "SessionShares", "Suggestions", "MoveSuggestion"}, func() error { _, err := c.accept(o); return err }},
		"copiar": {[]string{"MoveSuggestion"}, func() error {
			_, err := c.s.Accept(ctx, c.Ana, sbx, o.ID, Acceptance{Digest: o.Digest, Copied: true})
			return err
		}},
		"painel":      {[]string{"Suggestions"}, func() error { _, err := c.s.Overview(ctx, c.Ana, sbx, "main"); return err }},
		"conferência": {[]string{"Suggestions", "SweepSuggestions"}, func() error { return c.s.Refresh(ctx) }},
	} {
		for _, method := range methods.fail {
			c.db.Fail(method)
			err := methods.do()
			if no, refused := errors.AsType[*Refusal](err); err == nil || refused || errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s sem %s: %v %v", call, method, err, no)
			}
		}
	}
	c.db.Fail()
	if c.status(share, o.ID) != "pending/" || c.typist.count() != 0 {
		t.Errorf("ficou %s", c.status(share, o.ID))
	}
	// Rebaixar vale mesmo que retirar falhe; a conferência termina o trabalho.
	for _, method := range []string{"Suggestions", "MoveSuggestion"} {
		c.db.Fail(method)
		c.invite("bia@x.com")
		if err := c.s.Refresh(ctx); err == nil {
			t.Errorf("sem %s, a conferência diz que deu certo", method)
		}
	}
	c.db.Fail()
	c.must(c.s.Refresh(ctx))
	if got := c.status(share, o.ID); got != "withdrawn/" {
		t.Errorf("depois: %s", got)
	}
}

// chat guarda os avisos.
type chat struct {
	mu   sync.Mutex
	sent []string
}

func (c *chat) Notify(_ context.Context, ownerID, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, ownerID+" "+text)
	return nil
}

// O texto não aparece em nenhum lugar além da própria sugestão, e o dono recebe um
// aviso a cada cinco minutos por sessão, no máximo.
func TestSugestaoNaoVaiParaRegistrosNemAvisos(t *testing.T) {
	c := newScene(t)
	var out bytes.Buffer
	c.s.log = slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	to := &chat{}
	c.Svc.UseNotifier(to, "https://app.example.com/")
	const mark = "marcador-unico-7f3a"
	share := c.suggester("bia@x.com")
	first, second := c.suggest(share, mark), c.suggest(share, mark+" dois")
	c.typist.answer = func() (cp.SuggestionDelivery, error) { return "", errors.New("falhou com " + mark) }
	_, err := c.accept(first)
	c.must(err)
	c.must(c.s.Refuse(ctx, c.Ana, sbx, second.ID))
	c.pass(noticeEvery)
	c.suggest(share, mark+" três")
	c.Svc.Wait()
	mine := []string{}
	for _, text := range to.sent {
		if strings.HasPrefix(text, c.Ana.ID) {
			mine = append(mine, text)
		}
	}
	if len(mine) != 2 || !strings.Contains(mine[0], "Bia") || !strings.Contains(mine[0], "https://app.example.com/") {
		t.Errorf("avisos ao dono: %q", mine)
	}
	log := out.String()
	if !strings.Contains(log, "não se sabe se a sugestão chegou") {
		t.Errorf("registro: %s", log)
	}
	for where, text := range map[string]string{"registro": log, "auditoria": c.audited(), "avisos": strings.Join(to.sent, "\n")} {
		if strings.Contains(text, mark) || strings.Contains(text, first.Digest) {
			t.Errorf("o texto apareceu em %s: %s", where, text)
		}
	}
}
