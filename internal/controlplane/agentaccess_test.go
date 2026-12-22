package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// relayCuts são as revogações que chegaram ao Relay.
type relayCuts struct {
	mu    sync.Mutex
	calls []string
	last  time.Time
	fail  int // quantas chamadas falham antes de responder
	// during roda no meio de cada revogação.
	during func()
}

func (r *relayCuts) Revoke(_ context.Context, id string, before time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.during != nil {
		r.during()
	}
	r.calls = append(r.calls, id)
	if len(r.calls) <= r.fail {
		return errors.New("relay fora")
	}
	r.last = before
	return nil
}

func (r *relayCuts) count(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c == id {
			n++
		}
	}
	return n
}

// accessEnv é uma sandbox da Ana com relógio controlado.
type accessEnv struct {
	cptest.Env
	db   *storetest.Faulty
	cuts *relayCuts
	sb   cp.Sandbox
	now  time.Time
	cfg  cp.Config
}

func setupAccess(t *testing.T) *accessEnv {
	t.Helper()
	a := &accessEnv{Env: cptest.Setup(t, nil, nil), cuts: &relayCuts{}, now: time.Now()}
	a.cfg = cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 10, LivePoll: time.Millisecond}
	a.db = storetest.NewFaulty(a.Store)
	a.rebuild(a.Prov)
	a.sb = cptest.RunningSandbox(t, a.Env)
	return a
}

// rebuild é o control plane reiniciado com a configuração de agora.
func (a *accessEnv) rebuild(prov provider.Provider) {
	a.Build(a.cfg, a.db, prov, nil, nil)
	a.Svc.UseClock(func() time.Time { return a.now })
	a.Svc.UseAgentAccess(a.cuts)
}

// env é o ambiente do último container criado.
func (a *accessEnv) env() map[string]string { return a.Prov.Specs[len(a.Prov.Specs)-1].Env }

func (a *accessEnv) renew(t *testing.T, credential string) protocol.RenewReply {
	t.Helper()
	reply, err := a.Svc.RenewAgent(context.Background(), a.sb.ID, credential)
	if err != nil {
		t.Fatalf("renovação: %v", err)
	}
	return reply
}

func (a *accessEnv) refused(t *testing.T, what, credential string) {
	t.Helper()
	if reply, err := a.Svc.RenewAgent(context.Background(), a.sb.ID, credential); err == nil || reply.Token != "" || reply.Credential != "" {
		t.Errorf("%s: deveria recusar, veio %+v %v", what, reply, err)
	}
}

func (a *accessEnv) suspend(t *testing.T) {
	t.Helper()
	if _, err := a.Svc.Suspend(context.Background(), a.Ana, a.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended)
}

func (a *accessEnv) resume(t *testing.T, want cp.SandboxState) cp.Sandbox {
	t.Helper()
	if _, err := a.Svc.Resume(context.Background(), a.Ana, a.sb.ID); err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, a.Env, a.sb.ID, want)
}

func (a *accessEnv) recreations() int {
	n := 0
	for _, c := range a.Prov.Calls {
		if c == "recreate "+a.sb.ID {
			n++
		}
	}
	return n
}

func (a *accessEnv) audited(t *testing.T, action string) bool { return a.count(t, action) > 0 }

func (a *accessEnv) count(t *testing.T, action string) int {
	t.Helper()
	entries, err := a.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.Action == action && e.Target == a.sb.ID {
			n++
		}
	}
	return n
}

// O defeito: o token do ambiente vencia, e retomar ligava o mesmo container.
func TestRetomarComOTokenDoAmbienteVencidoTrocaOContainer(t *testing.T) {
	a := setupAccess(t)
	old := a.env()["AGENTD_TOKEN"]
	a.suspend(t)
	a.now = a.now.Add(31 * 24 * time.Hour)
	if _, err := a.cfg.AgentKeys.Verify(old, a.now); !errors.Is(err, agenttoken.ErrExpired) {
		t.Fatalf("o token de antes deveria ter vencido: %v", err)
	}
	sb := a.resume(t, cp.StateRunning)
	if _, err := a.cfg.AgentKeys.Verify(a.env()["AGENTD_TOKEN"], a.now); err != nil {
		t.Errorf("a sandbox retomada precisa de um token que valha: %v", err)
	}
	a.renew(t, a.env()["AGENTD_CREDENTIAL"])
	if !strings.Contains(sb.LastError, "tinha vencido") || !strings.Contains(sb.LastError, "fora do workspace se perdeu") {
		t.Errorf("a pessoa precisa saber o que se perdeu: %q", sb.LastError)
	}
	// O container antigo sai antes, e o workspace e as conversas ficam.
	if i, j := slices.Index(a.Prov.Calls, "delete "+a.sb.ProviderRef), slices.Index(a.Prov.Calls, "recreate "+a.sb.ID); i < 0 || j < i {
		t.Errorf("chamadas: %v", a.Prov.Calls)
	}
	if slices.ContainsFunc(a.Prov.Calls, func(c string) bool { return strings.HasPrefix(c, "delvol") }) {
		t.Errorf("nenhum volume pode sair: %v", a.Prov.Calls)
	}
}

func TestSuspensaPorMesesVoltaSemTrocarOContainer(t *testing.T) {
	a := setupAccess(t)
	saved := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	a.suspend(t)
	a.refused(t, "suspensa", saved)
	a.now = a.now.Add(300 * 24 * time.Hour)
	if sb := a.resume(t, cp.StateRunning); sb.LastError != "" || a.recreations() != 0 {
		t.Errorf("%q %v", sb.LastError, a.Prov.Calls)
	}
	reply := a.renew(t, saved)
	if c, err := a.cfg.AgentKeys.Verify(reply.Token, a.now); err != nil || c.Kind != agenttoken.Access || c.SandboxID != a.sb.ID || !c.ExpiresAt.Equal(a.now.Add(time.Hour).Truncate(time.Second)) {
		t.Errorf("token: %+v %v", c, err)
	}
	if reply.ExpiresIn != 3600 {
		t.Errorf("validade: %d", reply.ExpiresIn)
	}
}

// Antes da renovação, o ambiente tinha só um token v1; a migração registra até
// quando ele vale.
func TestSandboxDeAntesDaRenovacao(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	legacy := cp.AgentCredential{BootExpires: a.now.Add(time.Hour)}
	set := func(c cp.AgentCredential) {
		_ = a.Store.UpdateAgentCredential(ctx, a.sb.ID, func(cp.AgentCredential) cp.AgentCredential { return c })
	}
	set(legacy)
	if err := a.Svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.CheckBootToken(ctx, a.sb.ID, a.now); err != nil {
		t.Errorf("ligada, ela continua entrando: %v", err)
	}
	a.suspend(t)
	if err := a.Svc.CheckBootToken(ctx, a.sb.ID, a.now); !errors.Is(err, cp.ErrAccessRefused) {
		t.Errorf("suspensa: %v", err)
	}
	a.resume(t, cp.StateRunning)
	if a.recreations() != 0 {
		t.Error("com o token valendo, basta ligar")
	}
	// A chave que o assinou saiu da configuração: ele não vale mais.
	a.suspend(t)
	a.cfg.AgentKeys = agenttoken.Keys{Current: []byte(strings.Repeat("n", 32))}
	a.rebuild(a.Prov)
	a.resume(t, cp.StateRunning)
	if a.recreations() != 1 {
		t.Error("sem a chave anterior, só outro container entra")
	}
}

func TestTokenDoAmbienteDeixaDeValerNaPrimeiraRenovacao(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	if err := a.Svc.CheckBootToken(ctx, a.sb.ID, a.now); err != nil {
		t.Fatalf("antes de renovar: %v", err)
	}
	a.renew(t, a.env()["AGENTD_CREDENTIAL"])
	if err := a.Svc.CheckBootToken(ctx, a.sb.ID, a.now); !errors.Is(err, cp.ErrAccessRefused) {
		t.Errorf("depois de renovar, só outro o usaria: %v", err)
	}
	if err := a.Svc.CheckBootToken(ctx, "sbx-nao-existe", a.now); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox apagada: %v", err)
	}
}

func TestInstalacaoSemTokenNoAmbiente(t *testing.T) {
	a := setupAccess(t)
	a.cfg.BootTokenTTL = -1
	a.rebuild(a.Prov)
	a.sb = cptest.RunningSandbox(t, a.Env)
	if env := a.env(); env["AGENTD_TOKEN"] != "" || env["AGENTD_CREDENTIAL"] == "" {
		t.Errorf("ambiente: %v", env)
	}
	a.suspend(t)
	a.resume(t, cp.StateRunning)
	if a.recreations() != 0 {
		t.Error("a credencial não vence")
	}
}

// Em cada ponto em que a troca pode cair, a sandbox ainda entra com o que tem.
func TestQuedaNoMeioDaTrocaNaoTranca(t *testing.T) {
	a := setupAccess(t)
	first := a.env()["AGENTD_CREDENTIAL"]
	lost := a.renew(t, first) // a resposta se perdeu
	second := a.renew(t, first)
	if second.Credential == lost.Credential {
		t.Fatal("cada resposta traz outra credencial")
	}
	third := a.renew(t, second.Credential) // chegou e foi gravada
	a.renew(t, second.Credential)          // chegou, mas não foi gravada
	// A sandbox que não consegue gravar segue com a mesma, por quanto precisar.
	for range 5 {
		a.renew(t, second.Credential)
	}
	if a.audited(t, "sandbox.access_reused") {
		t.Fatal("nada disso é reutilização")
	}
	_ = third
}

func TestReutilizarCredencialAntigaCortaASandbox(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	stolen := a.env()["AGENTD_CREDENTIAL"]
	second := a.renew(t, stolen).Credential
	third := a.renew(t, second).Credential
	a.renew(t, third)
	a.refused(t, "a copiada", stolen)
	sb := cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended)
	if !strings.Contains(sb.LastError, "indica uma cópia") || !a.audited(t, "sandbox.access_reused") || !a.audited(t, "sandbox.suspend_access") || a.cuts.count(a.sb.ID) == 0 {
		t.Errorf("%q cortes=%v", sb.LastError, a.cuts.calls)
	}
	entries, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	for _, e := range entries {
		if strings.Contains(e.Detail, stolen) || strings.Contains(e.Detail, third) {
			t.Errorf("credencial na auditoria: %+v", e)
		}
	}
	// A legítima volta quando a pessoa retoma: outro container, outra credencial.
	if sb = a.resume(t, cp.StateRunning); a.recreations() != 1 || !strings.Contains(sb.LastError, "recriado") {
		t.Errorf("%q %v", sb.LastError, a.Prov.Calls)
	}
	// As da cadeia cortada não derrubam a nova, por mais que alguém insista.
	fresh := a.env()["AGENTD_CREDENTIAL"]
	for range 5 {
		for _, old := range []string{stolen, second, third} {
			a.refused(t, "a cadeia antiga", old)
		}
		fresh = a.renew(t, fresh).Credential
	}
	a.Svc.Wait()
	if sb, _ := a.Store.GetSandbox(ctx, a.sb.ID); sb.State != cp.StateRunning || a.count(t, "sandbox.access_reused") != 1 || a.count(t, "sandbox.access_stale") != 1 {
		t.Errorf("%s, reusos=%d velhas=%d", sb.State, a.count(t, "sandbox.access_reused"), a.count(t, "sandbox.access_stale"))
	}
	a.now = a.now.Add(2 * time.Hour)
	a.refused(t, "a cadeia antiga, depois", stolen)
	if a.count(t, "sandbox.access_stale") != 2 {
		t.Error("quem insiste volta à auditoria de tempos em tempos")
	}
}

// Quem copiou a sandbox inteira renova alternado com ela: a primeira credencial
// que um dos dois recebeu e o outro superou denuncia a cópia.
func TestCopiaEOriginalAlternandoSaoPercebidas(t *testing.T) {
	a := setupAccess(t)
	original := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	duplicate := a.renew(t, original).Credential // a cópia usou a mesma
	original = a.renew(t, original).Credential   // ainda pode ser uma resposta perdida
	a.refused(t, "a da cópia, já superada", duplicate)
	a.Svc.Wait()
	a.refused(t, "a original, até retomar", original)
	cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended)
	if a.count(t, "sandbox.access_reused") != 1 {
		t.Error("deveria ir à auditoria")
	}
}

// afterTrade roda then logo depois de cada troca gravada e, como o banco de
// verdade, não lê nada para um pedido cancelado.
type afterTrade struct {
	cp.Store
	then func()
}

func (h afterTrade) UpdateAgentCredential(ctx context.Context, id string, change func(cp.AgentCredential) cp.AgentCredential) error {
	defer h.then()
	return h.Store.UpdateAgentCredential(ctx, id, change)
}

func (h afterTrade) GetSandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	if err := ctx.Err(); err != nil {
		return cp.Sandbox{}, err
	}
	return h.Store.GetSandbox(ctx, id)
}

// O corte está gravado: desistir do pedido não pode calar o aviso.
func TestReusoComOPedidoCanceladoAindaSuspende(t *testing.T) {
	a := setupAccess(t)
	stolen := a.env()["AGENTD_CREDENTIAL"]
	a.renew(t, a.renew(t, stolen).Credential)
	ctx, cancel := context.WithCancel(context.Background())
	a.db.Store = afterTrade{a.Store, cancel}
	if _, err := a.Svc.RenewAgent(ctx, a.sb.ID, stolen); !errors.Is(err, cp.ErrAccessRefused) || ctx.Err() == nil {
		t.Fatalf("%v %v", err, ctx.Err())
	}
	cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended)
	if a.count(t, "sandbox.access_reused") != 1 || a.cuts.count(a.sb.ID) == 0 {
		t.Error("faltou auditar ou cortar")
	}
}

func (a *accessEnv) revoke(t *testing.T) {
	t.Helper()
	if err := a.Store.UpdateAgentCredential(context.Background(), a.sb.ID, func(c cp.AgentCredential) cp.AgentCredential { c.Revoked = true; return c }); err != nil {
		t.Fatal(err)
	}
}

// A plataforma caiu entre gravar o corte e suspender.
func TestReconciliarTerminaOCorte(t *testing.T) {
	for name, state := range map[string]cp.SandboxState{"ligada": cp.StateRunning, "ligando": cp.StateResuming} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a := setupAccess(t)
			_ = a.Store.UpdateSandbox(ctx, a.sb.ID, cp.StateRunning, state, "", "")
			a.revoke(t)
			if err := a.Svc.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			if sb := cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended); !strings.Contains(sb.LastError, "indica uma cópia") || a.count(t, "sandbox.access_reused") != 1 {
				t.Errorf("%q", sb.LastError)
			}
		})
	}
}

// slowProvider deixa acontecer algo no meio de ligar, e pode falhar depois de já
// ter criado o container.
type slowProvider struct {
	*cptest.Provider
	starting func()
	broken   error
}

func (p slowProvider) Start(ctx context.Context, ref string, size provider.Size) error {
	if p.starting != nil {
		p.starting()
	}
	return p.Provider.Start(ctx, ref, size)
}

func (p slowProvider) Create(ctx context.Context, spec provider.Spec) (string, error) {
	ref, err := p.Provider.Create(ctx, spec)
	if p.broken != nil {
		return "", p.broken
	}
	return ref, err
}

// O reuso no meio de uma operação: quem termina a operação suspende.
func TestReusoEnquantoASandboxLiga(t *testing.T) {
	a := setupAccess(t)
	a.suspend(t)
	// Só o corte gravado: quem o gravou viu a sandbox ainda ligando e não a suspendeu.
	a.rebuild(slowProvider{Provider: a.Prov, starting: func() { a.revoke(t) }})
	if _, err := a.Svc.Resume(context.Background(), a.Ana, a.sb.ID); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	sb, _ := a.Store.GetSandbox(context.Background(), a.sb.ID)
	if sb.State != cp.StateSuspended || !strings.Contains(sb.LastError, "indica uma cópia") {
		t.Errorf("%s %q", sb.State, sb.LastError)
	}
}

// Cortada antes de a criação terminar, e a criação falhou: o container que ficou
// tem a credencial cortada, e só outro serve.
func TestCortadaNaCriacaoNaoReaproveitaOContainer(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	a.rebuild(slowProvider{Provider: a.Prov, broken: errors.New("a rede não ligou")})
	sb, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	a.sb = cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
	a.revoke(t)
	a.rebuild(a.Prov)
	a.Prov.Fail["delete"] = errors.New("provider fora")
	a.resume(t, cp.StateFailed)
	delete(a.Prov.Fail, "delete")
	a.resume(t, cp.StateRunning)
	if !slices.Contains(a.Prov.Calls, "delete ref-"+a.sb.ID) {
		t.Errorf("o container cortado ficou: %v", a.Prov.Calls)
	}
	a.renew(t, a.env()["AGENTD_CREDENTIAL"])
}

// Cada linha da tabela do ADR 0020.
func TestQualCredencialVale(t *testing.T) {
	ctx := context.Background()
	other := agenttoken.Keys{Current: []byte(strings.Repeat("x", 32))}
	for name, c := range map[string]struct {
		generation    int64
		stranger      bool // assinada com outra chave
		change        func(c *cp.AgentCredential, hash string)
		accepted, cut bool
		action        string
	}{
		"acesso cortado":           {generation: 7, change: func(c *cp.AgentCredential, h string) { c.Current, c.Revoked = h, true }, cut: true},
		"atual":                    {generation: 6, change: func(c *cp.AgentCredential, h string) { c.Current = h }, accepted: true},
		"pendente":                 {generation: 7, change: func(c *cp.AgentCredential, h string) { c.Pending = h }, accepted: true},
		"pendente, de outra chave": {generation: 7, stranger: true, change: func(c *cp.AgentCredential, h string) { c.Pending = h }, accepted: true},
		"de criação que falhou":    {generation: 5, change: func(c *cp.AgentCredential, h string) { c.Held = []string{"x", h} }, accepted: true},
		"sem assinatura em uso":    {generation: 6, stranger: true},
		"acima da última":          {generation: 8, accepted: true},
		"muito acima da última":    {generation: 7 + 10_000_001},
		"abaixo do começo":         {generation: 4, action: "sandbox.access_stale"},
		"o começo, já superado":    {generation: 5, cut: true, action: "sandbox.access_reused"},
		"a última, de outro valor": {generation: 7, cut: true, action: "sandbox.access_reused"},
	} {
		t.Run(name, func(t *testing.T) {
			a := setupAccess(t)
			keys := a.cfg.AgentKeys
			if c.stranger {
				keys = other
			}
			credential, err := keys.NewCredential(a.sb.ID, c.generation)
			if err != nil {
				t.Fatal(err)
			}
			_ = a.Store.UpdateAgentCredential(ctx, a.sb.ID, func(cp.AgentCredential) cp.AgentCredential {
				saved := cp.AgentCredential{Current: "a", Pending: "p", Generation: 7, Start: 5}
				if c.change != nil {
					c.change(&saved, agenttoken.HashCredential(credential))
				}
				return saved
			})
			_, err = a.Svc.RenewAgent(ctx, a.sb.ID, credential)
			a.Svc.Wait()
			saved, _ := a.Store.AgentCredential(ctx, a.sb.ID)
			if (err == nil) != c.accepted || !c.accepted && !errors.Is(err, cp.ErrAccessRefused) || saved.Revoked != c.cut {
				t.Errorf("%v, cortada=%v", err, saved.Revoked)
			}
			for _, action := range []string{"sandbox.access_stale", "sandbox.access_reused"} {
				if a.audited(t, action) != (action == c.action) {
					t.Errorf("auditoria de %s", action)
				}
			}
		})
	}
}

// O número só anda até um limite: quem tem a chave não o leva ao fim.
func TestNumeroEnormeNaoTrancaASandbox(t *testing.T) {
	a := setupAccess(t)
	real := a.env()["AGENTD_CREDENTIAL"]
	for _, n := range []int64{1 << 62, 1<<63 - 1, 1 << 53, 20_000_000} {
		forged, _ := a.cfg.AgentKeys.NewCredential(a.sb.ID, n)
		a.refused(t, "número enorme", forged)
	}
	next := a.renew(t, real).Credential
	near, _ := a.cfg.AgentKeys.NewCredential(a.sb.ID, 10_000_000)
	a.renew(t, near) // como a de um banco restaurado
	a.refused(t, "a original, agora superada", next)
	cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended)
	a.resume(t, cp.StateRunning)
	a.renew(t, a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential)
}

// Recriar não ressuscita o token do ambiente do container anterior.
func TestTokenDoAmbienteDeAntesNaoVoltaAoRecriar(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	issued := a.now
	a.renew(t, a.env()["AGENTD_CREDENTIAL"])
	a.suspend(t)
	a.now = a.now.Add(time.Minute)
	a.Prov.Remove(a.sb.ProviderRef)
	a.resume(t, cp.StateRunning)
	for what, at := range map[string]time.Time{"o de antes": issued, "um sem data": {}} {
		if err := a.Svc.CheckBootToken(ctx, a.sb.ID, at); !errors.Is(err, cp.ErrAccessRefused) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := a.Svc.CheckBootToken(ctx, a.sb.ID, time.UnixMilli(a.now.UnixMilli())); err != nil {
		t.Errorf("o de agora: %v", err)
	}
}

// A imagem não renova, e o container foi removido por fora: o token inicial dele
// deixa de valer quando outro é criado, e não só quando vence.
func TestTokenInicialDoContainerRemovidoPorFora(t *testing.T) {
	ctx := context.Background()
	for name, removed := range map[string]bool{"removido": true, "ainda existe": false} {
		t.Run(name, func(t *testing.T) {
			a := setupAccess(t)
			issued := a.now
			a.suspend(t)
			a.now = a.now.Add(time.Minute)
			if removed {
				a.Prov.Remove(a.sb.ProviderRef)
			}
			a.resume(t, cp.StateRunning)
			if err := a.Svc.CheckBootToken(ctx, a.sb.ID, issued); errors.Is(err, cp.ErrAccessRefused) != removed {
				t.Errorf("o de antes: %v", err)
			}
			if err := a.Svc.CheckBootToken(ctx, a.sb.ID, time.UnixMilli(a.now.UnixMilli())); err != nil {
				t.Errorf("o de agora: %v", err)
			}
		})
	}
}

// A sandbox não consegue gravar a credencial nova: ela e uma cópia apresentam
// sempre a mesma, e só a contagem denuncia.
func TestCredencialRepetidaSemFimAvisaODono(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	c := &chat{}
	a.Svc.UseNotifier(c, "")
	stuck := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	a.renew(t, stuck)
	note := func() string {
		a.Svc.Wait()
		sb, _ := a.Store.GetSandbox(ctx, a.sb.ID)
		if sb.State != cp.StateRunning {
			t.Fatalf("a sandbox legítima não pode ser trancada: %s", sb.State)
		}
		return sb.LastError
	}
	// Uma rede ruim perde respostas, e o agentd insiste logo: não é repetição.
	for range 50 {
		a.now = a.now.Add(20 * time.Second)
		a.renew(t, stuck)
	}
	if note() != "" || a.audited(t, "sandbox.access_repeated") {
		t.Fatal("insistir em poucos minutos não é nunca guardar a nova")
	}
	var last string
	for i := range 200 { // a sandbox e a cópia, alternadas, a cada meia hora
		a.now = a.now.Add(15 * time.Minute)
		last = a.renew(t, stuck).Credential
		if i == 5 && !a.waitAudited(t, "sandbox.access_repeated") {
			t.Fatal("em menos de duas horas, já deveria ter avisado")
		}
	}
	if dir := a.env()["AGENTD_STATE_DIR"] + "/agentd"; !strings.Contains(note(), dir) {
		t.Errorf("o recado aponta a pasta em que o agentd grava, %s: %q", dir, note())
	}
	if !strings.Contains(note(), "não está guardando a credencial") || a.audited(t, "sandbox.access_reused") {
		t.Errorf("recado: %q", note())
	}
	if len(c.sent) != 1 || !strings.Contains(c.sent[0], "não está guardando a credencial") {
		t.Errorf("o dono é avisado uma vez só: %q", c.sent)
	}
	if strings.Contains(strings.Join(c.sent, " "), stuck) {
		t.Error("credencial no aviso")
	}
	// O disco voltou: o recado sai, e a contagem recomeça.
	a.renew(t, last)
	if got := note(); got != "" {
		t.Errorf("o recado ficou: %q", got)
	}
	if saved, _ := a.Store.AgentCredential(ctx, a.sb.ID); saved.Repeats != 0 {
		t.Errorf("repetições: %d", saved.Repeats)
	}
}

func (a *accessEnv) waitAudited(t *testing.T, action string) bool {
	t.Helper()
	a.Svc.Wait()
	return a.audited(t, action)
}

// O recado é um extra: sem gravá-lo, a sandbox renova do mesmo jeito.
func TestRepeticaoSemConseguirGuardarORecado(t *testing.T) {
	a := setupAccess(t)
	a.cfg.RepeatLimit = 1
	a.rebuild(a.Prov)
	first := a.env()["AGENTD_CREDENTIAL"]
	a.renew(t, first)
	a.now = a.now.Add(time.Hour)
	a.db.Fail("UpdateSandbox")
	a.renew(t, first)
	if !a.waitAudited(t, "sandbox.access_repeated") {
		t.Error("a auditoria não depende do recado")
	}
}

// Se o container não sai, o acesso já foi cortado.
func TestFalhaAoApagarNaoDeixaOAcesso(t *testing.T) {
	a := setupAccess(t)
	a.Prov.Fail["delete"] = errors.New("provider fora")
	if err := a.Svc.Delete(context.Background(), a.Ana, a.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, a.sb.ID, cp.StateFailed)
	if a.cuts.count(a.sb.ID) == 0 {
		t.Error("o Relay deveria ter recebido o corte")
	}
	if _, err := a.Svc.AgentGit(context.Background(), a.sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o git da que falhou: %v", err)
	}
}

func TestCredencialInventadaNaoDerrubaNinguem(t *testing.T) {
	a := setupAccess(t)
	real := a.env()["AGENTD_CREDENTIAL"]
	other := agenttoken.Keys{Current: []byte(strings.Repeat("z", 32))}
	forged, _ := other.NewCredential(a.sb.ID, 1)
	future, _ := other.NewCredential(a.sb.ID, 99)
	elsewhere, _ := a.cfg.AgentKeys.NewCredential("sbx-outra", 1)
	for what, c := range map[string]string{"vazia": "", "texto": "x", "forjada": forged, "forjada do futuro": future, "de outra sandbox": elsewhere} {
		a.refused(t, what, c)
	}
	a.renew(t, real)
	if a.audited(t, "sandbox.access_reused") {
		t.Error("só uma credencial emitida aqui conta como reutilização")
	}
}

// O banco voltou de uma cópia antiga: a sandbox tem uma credencial que ele ainda
// não conhece.
func TestBancoRestauradoAceitaACredencialMaisNova(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	backup, _ := a.Store.AgentCredential(ctx, a.sb.ID)
	first := a.env()["AGENTD_CREDENTIAL"]
	c := first
	for range 4 {
		c = a.renew(t, c).Credential
	}
	_ = a.Store.UpdateAgentCredential(ctx, a.sb.ID, func(cp.AgentCredential) cp.AgentCredential { return backup })
	c = a.renew(t, c).Credential
	a.renew(t, c)
	// E a cópia continua sendo reconhecida.
	a.refused(t, "a antiga", first)
	a.Svc.Wait()
	if !a.audited(t, "sandbox.access_reused") {
		t.Error("deveria reconhecer a reutilização")
	}
}

func TestTrocaDaChaveComASandboxLigadaESuspensa(t *testing.T) {
	a := setupAccess(t)
	c := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	next := []byte(strings.Repeat("n", 32))
	a.cfg.AgentKeys = agenttoken.Keys{Current: next, Previous: cptest.Key}
	a.rebuild(a.Prov)
	reply := a.renew(t, c)
	if _, err := (agenttoken.Keys{Current: next}).Verify(reply.Token, a.now); err != nil {
		t.Errorf("o token novo sai com a chave nova: %v", err)
	}
	// Suspensa durante a troca inteira: a credencial assinada com a chave que já
	// saiu ainda vale, porque é o hash que decide.
	a.suspend(t)
	a.cfg.AgentKeys = agenttoken.Keys{Current: []byte(strings.Repeat("m", 32))}
	a.rebuild(a.Prov)
	a.resume(t, cp.StateRunning)
	a.renew(t, reply.Credential)
	if a.recreations() != 0 {
		t.Error("trocar a chave não refaz a sandbox")
	}
}

func TestQuemFoiBloqueadoPerdeOAcessoEVoltaAoSerDesbloqueado(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	c := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	off := a.sb
	a.sb = cptest.RunningSandbox(t, a.Env)
	a.sb, off = off, a.sb
	if _, err := a.Svc.Suspend(ctx, a.Ana, off.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, off.ID, cp.StateSuspended)
	before := a.cuts.count(off.ID)
	_ = a.Store.SetUserAccess(ctx, a.Ana.ID, cp.RoleDev, true)
	a.Svc.CutOffPerson(ctx, a.Ana.ID)
	a.Svc.Wait()
	if a.cuts.count(a.sb.ID) != 1 || a.cuts.count(off.ID) != before {
		t.Errorf("cortes: %v", a.cuts.calls)
	}
	a.refused(t, "dono bloqueado", c)
	if err := a.Svc.CheckBootToken(ctx, a.sb.ID, a.now); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token do ambiente do bloqueado: %v", err)
	}
	_ = a.Store.SetUserAccess(ctx, a.Ana.ID, cp.RoleDev, false)
	a.renew(t, c)

	a.db.Fail("ListSandboxes")
	a.Svc.CutOffPerson(ctx, a.Ana.ID) // só registra
	a.Svc.Wait()
}

// O corte vem depois da parada: ao receber o sinal, o agentd ainda envia o WIP.
func TestApagarESuspenderCortamDepoisDeParar(t *testing.T) {
	a := setupAccess(t)
	c := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	stops := func() int {
		n := 0
		for _, call := range a.Prov.Calls {
			if strings.HasPrefix(call, "stop ") {
				n++
			}
		}
		return n
	}
	a.cuts.during = func() {
		if stops() == 0 {
			t.Error("cortou antes de parar")
		}
	}
	a.suspend(t)
	if a.cuts.count(a.sb.ID) != 1 || !a.cuts.last.Equal(a.now) {
		t.Errorf("cortes: %v", a.cuts.calls)
	}
	a.resume(t, cp.StateRunning)
	a.cuts.fail = 3 // o Relay demora a voltar
	if err := a.Svc.Delete(context.Background(), a.Ana, a.sb.ID); err != nil {
		t.Fatal(err)
	}
	a.refused(t, "apagando", c)
	a.Svc.Wait()
	if a.cuts.count(a.sb.ID) != 4 {
		t.Errorf("deveria insistir: %v", a.cuts.calls)
	}
	a.refused(t, "apagada", c)
}

// Sem o Relay, a operação continua: o token vence sozinho.
func TestRelayForaNaoImpedeSuspender(t *testing.T) {
	a := setupAccess(t)
	a.cuts.fail = 100
	a.suspend(t)
	if a.cuts.count(a.sb.ID) != 3 {
		t.Errorf("tentativas: %v", a.cuts.calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.Svc.CutOffPerson(ctx, a.Ana.ID)
	a.Svc.Wait()
}

func TestAValidadeEADaPoliticaDoTime(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	a.Team(t, "team-a", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
	limits := a.Svc.DefaultLimits()
	limits.AgentTokenTTL = 1800
	if err := a.Svc.SetLimits(ctx, a.Admin, &limits); err != nil {
		t.Fatal(err)
	}
	team, _ := a.Store.GetTeam(ctx, "team-a")
	short, long := int64(300), int64(7200)
	sb, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "team-a"})
	if err != nil {
		t.Fatal(err)
	}
	a.sb = cptest.WaitState(t, a.Env, sb.ID, cp.StateRunning)
	c := a.env()["AGENTD_CREDENTIAL"]
	for _, tt := range []struct {
		team *int64
		want int64
	}{{nil, 1800}, {&short, 300}, {&long, 1800}} {
		team.Policy.Limits.AgentTokenTTL, team.Revision = tt.team, ""
		if err := a.Store.UpdateTeam(ctx, team); err != nil {
			t.Fatal(err)
		}
		reply := a.renew(t, c)
		if c = reply.Credential; reply.ExpiresIn != tt.want {
			t.Errorf("time %v: %d, esperado %d", tt.team, reply.ExpiresIn, tt.want)
		}
	}
	for _, bad := range []int64{0, 59, 86401} {
		limits.AgentTokenTTL = bad
		if err := a.Svc.SetLimits(ctx, a.Admin, &limits); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%d s: %v", bad, err)
		}
	}
}

// A sandbox nova e a que veio de uma troca têm credencial própria, mesmo com a
// home copiada.
func TestTrocarDeSandboxNaoLevaAIdentidade(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	old, first := a.sb, a.env()["AGENTD_CREDENTIAL"]
	saved := a.renew(t, first).Credential
	if err := a.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "grande", Name: "Grande", SessionInit: "claude", Source: cp.BlueprintSnapshot, MemoryMB: 16384, CPUs: 8}); err != nil {
		t.Fatal(err)
	}
	moved, err := a.Svc.MoveSandbox(ctx, a.Ana, old.ID, "grande", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.sb = cptest.WaitState(t, a.Env, moved.ID, cp.StateRunning)
	env := a.env()
	if id, _, _ := agenttoken.ParseCredential(env["AGENTD_CREDENTIAL"]); id != moved.ID || env["AGENTD_CREDENTIAL"] == first {
		t.Fatalf("credencial da nova: de %q", id)
	}
	a.refused(t, "a da anterior, na nova", saved)
	a.renew(t, env["AGENTD_CREDENTIAL"])
	if a.cuts.count(old.ID) == 0 {
		t.Error("o acesso da anterior deveria ter sido cortado")
	}
}

// O provider pode achar o container que já existe e só ligá-lo, com a credencial
// de antes no ambiente dele.
func TestContainerReaproveitadoEntraComACredencialDeAntes(t *testing.T) {
	a := setupAccess(t)
	c := a.renew(t, a.env()["AGENTD_CREDENTIAL"]).Credential
	c = a.renew(t, c).Credential
	a.suspend(t)
	a.Prov.Remove(a.sb.ProviderRef)
	a.resume(t, cp.StateRunning) // emite outra, que nunca chega a este container
	c2 := a.renew(t, c)
	a.renew(t, c2.Credential)
	a.Svc.Wait()
	if a.audited(t, "sandbox.access_reused") {
		t.Error("a credencial de antes ainda não tinha sido substituída")
	}
}

func TestFalhasAoTrocarOContainerSemAcesso(t *testing.T) {
	ctx := context.Background()
	for _, failing := range []string{"stop", "delete", "recreate"} {
		t.Run(failing, func(t *testing.T) {
			a := setupAccess(t)
			a.suspend(t)
			a.now = a.now.Add(31 * 24 * time.Hour)
			a.Prov.Fail[failing] = errors.New("provider fora")
			if sb := a.resume(t, cp.StateFailed); !strings.Contains(sb.LastError, "perdeu o acesso") || strings.Contains(sb.LastError, "por fora") || cp.LossOf(sb) != cp.LossContainer {
				t.Errorf("não foi removida por fora: %q", sb.LastError)
			}
			delete(a.Prov.Fail, failing)
			a.resume(t, cp.StateRunning)
			a.renew(t, a.env()["AGENTD_CREDENTIAL"])
			if a.recreations() == 0 {
				t.Errorf("a segunda tentativa também troca o container: %v", a.Prov.Calls)
			}
		})
	}
	for _, method := range []string{"AgentCredential", "UpdateAgentCredential"} {
		t.Run(method, func(t *testing.T) {
			a := setupAccess(t)
			a.suspend(t)
			a.now = a.now.Add(31 * 24 * time.Hour)
			a.db.Fail(method)
			a.resume(t, cp.StateFailed)
			a.db.Fail()
			a.resume(t, cp.StateRunning)
			a.renew(t, a.env()["AGENTD_CREDENTIAL"])
		})
	}
	t.Run("criação e renovação", func(t *testing.T) {
		a := setupAccess(t)
		a.db.Fail("UpdateAgentCredential")
		a.refused(t, "sem banco", a.env()["AGENTD_CREDENTIAL"])
		sb, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
		a.db.Fail("Limits")
		a.refused(t, "sem a política", a.env()["AGENTD_CREDENTIAL"])
		a.db.Fail("AdoptBootTokens")
		if err := a.Svc.Reconcile(ctx); err == nil {
			t.Error("a partida deveria contar a falha")
		}
		a.db.Fail()
		a.renew(t, a.env()["AGENTD_CREDENTIAL"])
	})
	t.Run("chave fraca", func(t *testing.T) {
		a := setupAccess(t)
		a.cfg.AgentKeys = agenttoken.Keys{Current: []byte("curta")}
		a.rebuild(a.Prov)
		a.refused(t, "chave fraca", a.env()["AGENTD_CREDENTIAL"])
		sb, _ := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
		a.cfg.BootTokenTTL = -1
		a.rebuild(a.Prov)
		sb, _ = a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
	})
}

// A plataforma caiu no meio de uma suspensão: ao voltar, corta o acesso.
func TestReconciliarCortaOAcessoDaQueFicouSuspensa(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	_ = a.Store.UpdateSandbox(ctx, a.sb.ID, cp.StateRunning, cp.StateSuspending, "", "")
	_ = a.Prov.Stop(ctx, a.sb.ProviderRef)
	if err := a.Svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, a.sb.ID, cp.StateSuspended)
	if a.cuts.count(a.sb.ID) != 1 {
		t.Errorf("cortes: %v", a.cuts.calls)
	}
}
