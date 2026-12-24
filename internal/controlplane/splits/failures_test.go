package splits_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/splits"
	"remote-agents/internal/protocol"
)

// Cada leitura e cada gravação de cada ação falha uma vez: a pessoa recebe o erro, e a
// mesma ação funciona quando o banco volta.
func TestCadaAcaoComOBancoFalhando(t *testing.T) {
	type action struct {
		before func(h *scene, id string)
		do     func(h *scene, id string) error
	}
	done := func(h *scene, id string) { h.pushed(id, "p1"); h.pushed(id, "p2") }
	proposal := func(h *scene, id string) error {
		sb := cp.Sandbox{ID: "sbx-origem", OwnerID: h.Ana.ID, Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning}
		_ = h.Store.CreateSandbox(ctx, sb, cp.Quota{}) // na segunda tentativa, já existe
		_, err := h.s.Propose(ctx, sb.ID, request("a", "b"))
		return err
	}
	for name, a := range map[string]action{
		"criar":     {do: func(h *scene, _ string) error { _, err := h.s.Create(ctx, h.Ana, request("a", "b")); return err }},
		"propor":    {do: proposal},
		"ver":       {do: func(h *scene, id string) error { _, err := h.s.View(ctx, h.Ana, id); return err }},
		"listar":    {do: func(h *scene, _ string) error { _, err := h.s.List(ctx, h.Ana); return err }},
		"cancelar":  {do: func(h *scene, id string) error { return h.s.Cancel(ctx, h.Ana, id) }},
		"dispensar": {do: func(h *scene, id string) error { return h.s.Skip(ctx, h.Ana, id, "p1") }},
		"refazer":   {do: func(h *scene, id string) error { return h.s.Retry(ctx, h.Ana, id, "p1") }},
		"concluir":  {before: done, do: func(h *scene, id string) error { return h.s.Finish(ctx, h.Ana, id, "p1") }},
		"separar":   {do: func(h *scene, id string) error { _, err := h.s.KeepSeparate(ctx, h.Ana, id); return err }},
		"entregar": {before: done, do: func(h *scene, id string) error {
			return h.s.FinishPart(ctx, h.part(id, "p1").SandboxID, "pronto")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			prepare := func() (*scene, string) {
				h := newScene(t)
				id := h.create(request("api", "tela"))
				h.rounds(3)
				h.opened()
				if a.before != nil {
					a.before(h, id)
				}
				return h, id
			}
			h, id := prepare()
			var mu sync.Mutex // o que segue em segundo plano também usa o banco
			var used []string
			h.db.Before = func(method string) {
				mu.Lock()
				defer mu.Unlock()
				if !slices.Contains(used, method) {
					used = append(used, method)
				}
			}
			h.must(a.do(h, id))
			h.Svc.Wait()
			h.db.Before = nil
			for _, method := range used {
				// Só acompanham a ação: a falha vai ao log.
				if slices.Contains([]string{"AppendAudit", "Notification", "NotificationTarget", "EnqueueDelivery"}, method) {
					continue
				}
				h, id := prepare()
				h.db.Fail(method)
				failed := a.do(h, id)
				h.Svc.Wait()
				h.db.Fail()
				if failed == nil {
					t.Logf("%s segue sem %s", name, method)
					continue
				}
				if err := a.do(h, id); err != nil {
					t.Errorf("%s depois de %s falhar: %v", name, method, err)
				}
			}
		})
	}
}

// signals conta as rodadas pela medida delas: o teste espera por ela, e não pelo relógio.
type signals struct {
	nopMeter
	rounds chan error
}

func (m signals) Routine(_ string, err error) { m.rounds <- err }

func TestARotinaAtendeOPedidoEPara(t *testing.T) {
	h := newScene(t)
	m := signals{rounds: make(chan error)}
	s := splits.New(splits.Deps{Store: h.db, Sandboxes: h.Svc, Meter: m, Log: cptest.QuietLog(), Now: func() time.Time { return h.now }})
	run, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { s.Watch(run, time.Hour); close(ended) }()
	if err := <-m.rounds; err != nil {
		t.Fatal(err)
	}
	h.db.Fail("OpenSplits")
	s.Kick()
	s.Kick() // um pedido à espera basta
	if err := <-m.rounds; err == nil {
		t.Error("a falha entra na medida")
	}
	stop()
	for {
		select {
		case <-m.rounds:
		case <-ended:
			return
		}
	}
}

// A origem só cede a vaga se ninguém está nela.
func TestAOrigemEmUsoNaoCede(t *testing.T) {
	quiet := func(h *scene) protocol.SessionInfo {
		return protocol.SessionInfo{Name: "s1", LastActivity: h.now.Add(-time.Hour)}
	}
	for name, use := range map[string]func(h *scene, id string){
		"terminal aberto": func(h *scene, id string) { h.relay.terminals = map[string]map[string]int{id: {"s1": 1}} },
		"alguém ligado": func(h *scene, id string) {
			s := quiet(h)
			s.Attached = 1
			h.relay.sessions[id] = []protocol.SessionInfo{s}
		},
		"mexida há pouco": func(h *scene, id string) {
			h.relay.sessions[id] = []protocol.SessionInfo{{Name: "s1", LastActivity: h.now.Add(-time.Minute)}}
		},
		"fixada": func(h *scene, id string) { h.must(h.Store.PinSandbox(ctx, id, true, 5)) },
	} {
		h := newScene(t)
		h.limits(func(l *cp.Limits) { l.RunningPerUser = 1 })
		origin := cptest.RunningSandboxOn(t, h.Env, h.Ana, repo)
		h.relay.sessions[origin.ID] = []protocol.SessionInfo{quiet(h)}
		use(h, origin.ID)
		req := request("api", "tela")
		req.SandboxID = origin.ID
		id := h.create(req)
		h.rounds(2)
		if sb, _ := h.Store.GetSandbox(ctx, origin.ID); sb.State != cp.StateRunning {
			t.Errorf("%s: a origem foi desligada", name)
		}
		if d := h.part(id, "p1").Detail; !strings.Contains(d, "o limite é de 1 sandbox") {
			t.Errorf("%s: a parte diz por que espera: %q", name, d)
		}
	}
}

func TestOrigemQueNaoSeDivide(t *testing.T) {
	h := newScene(t)
	for id, c := range map[string]struct {
		change func(*cp.Sandbox)
		want   error
	}{
		"sbx-sem-repo": {func(sb *cp.Sandbox) { sb.RepoURL = "" }, cp.ErrConflict},
		"sbx-reserva":  {func(sb *cp.Sandbox) { sb.Pool = "review:x" }, cp.ErrNotFound},
	} {
		sb := cp.Sandbox{ID: id, OwnerID: h.Ana.ID, Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning}
		c.change(&sb)
		h.must(h.Store.CreateSandbox(ctx, sb, cp.Quota{}))
		req := request("a", "b")
		req.SandboxID = id
		if _, err := h.s.Create(ctx, h.Ana, req); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// Entre a rotina ver a parte e agir, a pessoa pode ter mudado tudo: vale o que ela fez.
func TestAPessoaMudaNoMeioDaRodada(t *testing.T) {
	meanwhile := func(h *scene, method string, act func() error) {
		var done atomic.Bool // o que act faz também usa o banco
		h.db.Before = func(called string) {
			if called == method && !done.Swap(true) {
				h.must(act())
			}
		}
	}

	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.round() // a sandbox de p1 está pronta, e o agente ainda não abriu
	meanwhile(h, "GetSplit", func() error { return h.s.Cancel(ctx, h.Ana, id) })
	h.rounds(2)
	if len(h.sessions.Created) != 0 {
		t.Error("o agente abriu depois do cancelamento")
	}

	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.rounds(3)
	h.must(h.Svc.Delete(ctx, h.Ana, h.part(id, "p1").SandboxID))
	h.Svc.Wait()
	meanwhile(h, "GetSandbox", func() error { return h.s.Skip(ctx, h.Ana, id, "p1") })
	h.round()
	if p := h.part(id, "p1"); p.State != cp.PartSkipped {
		t.Errorf("a parte dispensada virou %s", p.State)
	}
}

// Quem perde o acesso com a sandbox já pronta não tem um agente aberto em seu nome.
func TestContaBloqueadaNaoAbreAgente(t *testing.T) {
	h := newScene(t)
	h.create(request("api", "tela"))
	h.round()
	h.must(h.Store.SetUserAccess(ctx, h.Ana.ID, h.Ana.Role, true))
	h.rounds(3)
	if len(h.sessions.Created) != 0 {
		t.Errorf("abriu %d", len(h.sessions.Created))
	}
}

func TestAPropostaRespeitaAsRegras(t *testing.T) {
	h := newScene(t)
	origin := cptest.RunningSandboxOn(t, h.Env, h.Ana, repo)
	if _, err := h.s.Propose(ctx, origin.ID, request("a", "b", "c", "d", "e")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("partes demais: %v", err)
	}
	h.policy(func(p *cp.TeamPolicy) { p.Split.Enabled = new(false) })
	if _, err := h.s.Propose(ctx, origin.ID, request("a", "b")); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("com a regra desligada: %v", err)
	}
}
