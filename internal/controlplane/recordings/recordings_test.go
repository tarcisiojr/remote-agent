package recordings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

const sbx = "sbx-1"

var ctx = context.Background()

// screen é a tela que o teste escreve.
type screen struct {
	frames chan frame
	fall   chan error
}

func (s *screen) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case f := <-s.frames:
		return f.typ, f.data, nil
	case err := <-s.fall:
		return 0, nil, err
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (s *screen) CloseNow() error { return nil }

// scene é a sandbox da Ana, no time web, com a sessão main aberta. O relógio é o do synctest.
type scene struct {
	*testing.T
	cptest.Env
	db   *storetest.Faulty
	s    *Service
	keys *secrets.Store

	mu       sync.Mutex
	live     []cp.LiveSandbox
	down     error // o Relay
	refuse   error // a abertura da tela
	values   []string
	noValues error
	screens  []*screen
	reading  func() // o que acontece enquanto se leem os segredos
	told     []string
}

func (c *scene) List(context.Context) ([]cp.LiveSandbox, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live, c.down
}

// platform audita de verdade; os segredos são os do teste.
type platform struct {
	*cp.Service
	c *scene
}

func (p platform) KnownSecrets(context.Context, string) ([]string, error) {
	if p.c.reading != nil {
		p.c.reading()
	}
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	return p.c.values, p.c.noValues
}

func (c *scene) set(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
}

// service cria o serviço, como uma partida da plataforma.
func (c *scene) service() *Service {
	return New(Deps{
		Store: c.db, Platform: platform{c.Svc, c}, Live: c, Keys: c.keys, Log: cptest.QuietLog(), Now: time.Now,
		Open: func(context.Context, string, string) (Screen, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.refuse != nil {
				return nil, c.refuse
			}
			s := &screen{frames: make(chan frame), fall: make(chan error, 1)}
			c.screens = append(c.screens, s)
			return s, nil
		},
		Tell: func(_ context.Context, sandboxID, session string) {
			active := c.s.Active(sandboxID, session)
			c.set(func() {
				c.told = append(c.told, fmt.Sprintf("%s/%s %t telas=%d", sandboxID, session, active, len(c.screens)))
			})
		},
	})
}

func play(t *testing.T, test func(c *scene)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		c := &scene{T: t, Env: cptest.Setup(t, nil, nil), keys: secrets.NewStore(secrets.NewMemory()), values: []string{secret}}
		c.live = []cp.LiveSandbox{{ID: sbx, Reported: true, Sessions: []protocol.SessionInfo{{Name: "main", CreatedAt: time.Now()}, {Name: "outra", CreatedAt: time.Now()}}}}
		c.Team(t, "web", map[*cp.User]cp.TeamRole{&c.Ana: cp.TeamMember, &c.Bia: cp.TeamMember, &c.Admin: cp.TeamMaintainer})
		c.must(c.Store.CreateSandbox(ctx, cp.Sandbox{ID: sbx, OwnerID: c.Ana.ID, TeamID: "web", Title: "Loja", Blueprint: "linux-claude", State: cp.StateRunning}, cp.Quota{}))
		c.rules(cp.RecordingRules{Enabled: new(true)}, cp.RecordingRules{})
		c.db = storetest.NewFaulty(c.Store)
		c.s = c.service()
		defer func() { c.s.Wait() }()
		test(c)
	})
}

func (c *scene) must(err error) {
	c.Helper()
	if err != nil {
		c.Fatal(err)
	}
}

func (c *scene) rules(org, team cp.RecordingRules) {
	c.Helper()
	c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Recording: org}}))
	c.must(c.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: cp.TeamPolicy{Recording: team}}))
}

func (c *scene) start() Recording {
	c.Helper()
	r, err := c.s.Start(ctx, c.Ana, sbx, "main")
	c.must(err)
	return r
}

// last é a última tela aberta.
func (c *scene) last() *screen {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.screens[len(c.screens)-1]
}

func (c *scene) show(text string) {
	c.last().frames <- frame{websocket.MessageBinary, []byte(text)}
	synctest.Wait()
}

func (c *scene) stored(id string) cp.Recording {
	c.Helper()
	list, err := c.Store.Recordings(ctx, cp.RecordingFilter{ID: id})
	if err != nil || len(list) != 1 {
		c.Fatalf("gravação %s: %+v %v", id, list, err)
	}
	return list[0]
}

func (c *scene) content(id string) string {
	c.Helper()
	got, err := c.s.Read(ctx, c.Ana, id, false)
	c.must(err)
	var out bytes.Buffer
	c.must(got.Copy(ctx, &out))
	return out.String()
}

// output é o texto da gravação, sem os tempos.
func (c *scene) output(id string) string {
	c.Helper()
	_, list := events(c.T, c.content(id))
	out := ""
	for _, e := range list {
		if parts := strings.SplitN(e, " ", 3); parts[1] == "o" {
			out += parts[2]
		}
	}
	return out
}

func (c *scene) ended(id string, why cp.RecordingEnd) {
	c.Helper()
	synctest.Wait()
	if r := c.stored(id); r.EndedAt == nil || r.End != why {
		c.Errorf("a gravação deveria ter parado por %s: %v %q", why, r.EndedAt, r.End)
	}
	if c.s.Active(sbx, "main") {
		c.Error("a sessão continua como gravada")
	}
}

func (c *scene) audited() string {
	c.Helper()
	list, err := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 100, Asc: true})
	c.must(err)
	var out []string
	for _, a := range list {
		if strings.HasPrefix(a.Action, "recording.") {
			out = append(out, a.Actor+" "+a.Action+" "+a.Target+" "+a.Detail)
		}
	}
	return strings.Join(out, "\n")
}

func TestGravarVerBaixarEApagar(t *testing.T) {
	play(t, func(c *scene) {
		r := c.start()
		c.last().frames <- frame{websocket.MessageText, []byte(`{"type":"size","cols":100,"rows":30}`)}
		c.last().frames <- frame{websocket.MessageText, []byte(`{"type":"outro"}`)}
		c.show("olá\x1b]0;título\x07 ")
		time.Sleep(3 * time.Second)
		c.show("mundo S3nha-")
		c.show("do-Banco! fim")
		state, err := c.s.State(ctx, c.Ana, sbx, "main")
		if err != nil || state.Current == nil || state.Current.ID != r.ID || !state.Available || !state.Policy.Enabled.Value || state.Last != nil {
			t.Errorf("gravando: %+v %v", state, err)
		}
		time.Sleep(flushEvery)
		synctest.Wait()
		if c.stored(r.ID).Chunks == 0 {
			t.Error("uma queda perderia mais do que o prometido")
		}
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		c.ended(r.ID, cp.RecordingStopped)

		cast := c.content(r.ID)
		if !strings.HasPrefix(cast, `{"version":2,"width":100,"height":30,`) || !strings.Contains(cast, `[3.000,"o","mundo `) {
			t.Errorf("arquivo:\n%s", cast)
		}
		if got := c.output(r.ID); got != "olá mundo "+strings.Repeat("*", len(secret))+" fim" {
			t.Errorf("gravou %q", got)
		}
		stored := c.stored(r.ID)
		if stored.Bytes != int64(len(cast)) || stored.DurationMS != 3000 {
			t.Errorf("tamanho e duração: %d (%d) %d", stored.Bytes, len(cast), stored.DurationMS)
		}
		// O banco não tem o conteúdo aberto nem a chave.
		for seq := range stored.Chunks {
			if data, err := c.Store.RecordingChunk(ctx, r.ID, seq); err != nil || bytes.Contains(data, []byte("mundo")) || bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
				t.Errorf("pedaço %d sem cifra (%v)", seq, err)
			}
		}
		state, err = c.s.State(ctx, c.Ana, sbx, "main")
		if err != nil || state.Current != nil || state.Last == nil || state.Last.End != cp.RecordingStopped {
			t.Errorf("parada: %+v %v", state, err)
		}
		if _, err := c.s.Read(ctx, c.Ana, r.ID, true); err != nil {
			t.Error(err)
		}
		c.must(c.s.Delete(ctx, c.Ana, r.ID))
		if _, err := c.s.Read(ctx, c.Ana, r.ID, false); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("depois de apagada: %v", err)
		}
		log := c.audited()
		for _, want := range []string{"Ana recording.start sbx-1 sessão=main gravação=" + r.ID, "Ana recording.stop sbx-1 sessão=main gravação=" + r.ID + " motivo=stopped duração=3s",
			"Ana recording.view sbx-1", "Ana recording.download sbx-1", "Ana recording.delete sbx-1"} {
			if !strings.Contains(log, want) {
				t.Errorf("auditoria sem %q:\n%s", want, log)
			}
		}
		if strings.Contains(log, "mundo") || strings.Contains(log, "Loja") {
			t.Errorf("a auditoria tem conteúdo:\n%s", log)
		}
	})
}

// Quem está na sessão é avisado antes de a tela abrir para gravar, e quem chega durante o
// aviso já encontra a sessão como gravada.
func TestAvisaAntesDeGravar(t *testing.T) {
	play(t, func(c *scene) {
		c.start()
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		want := []string{"sbx-1/main true telas=0", "sbx-1/main false telas=1"}
		if !slices.Equal(c.told, want) {
			t.Errorf("avisos: %q", c.told)
		}
	})
}

// Nem quem administra, nem o time, nem quem acompanha: a gravação é só da dona.
func TestSoADonaAlcancaAGravacao(t *testing.T) {
	play(t, func(c *scene) {
		r := c.start()
		c.show("conversa")
		for name, user := range map[string]cp.User{"colega": c.Bia, "quem administra": c.Admin, "ninguém": {}} {
			_, start := c.s.Start(ctx, user, sbx, "outra")
			_, state := c.s.State(ctx, user, sbx, "main")
			_, read := c.s.Read(ctx, user, r.ID, false)
			_, download := c.s.Read(ctx, user, r.ID, true)
			for what, err := range map[string]error{"gravar": start, "estado": state, "ver": read, "baixar": download, "parar": c.s.Stop(ctx, user, sbx, "main"), "apagar": c.s.Delete(ctx, user, r.ID)} {
				if !errors.Is(err, cp.ErrNotFound) {
					t.Errorf("%s: %s: %v", name, what, err)
				}
			}
			if list, _ := c.s.Mine(ctx, user); len(list) != 0 {
				t.Errorf("%s vê na lista: %+v", name, list)
			}
		}
		if !c.s.Active(sbx, "main") {
			t.Error("alguém parou a gravação da Ana")
		}
		// Quem administra sabe que ela existe, e nada do que há nela.
		list, err := c.s.Stored(ctx, c.Admin)
		if err != nil || len(list) != 1 || list[0].OwnerEmail != "ana@x.com" || !list[0].Recording {
			t.Errorf("para quem administra: %+v %v", list, err)
		}
		if text := fmt.Sprintf("%+v", list); strings.Contains(text, "Loja") || strings.Contains(text, "main") || strings.Contains(text, sbx) {
			t.Errorf("quem administra vê de onde é: %s", text)
		}
		if _, err := c.s.Stored(ctx, c.Ana); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("a lista de todos para quem não administra: %v", err)
		}
		if _, err := c.s.Read(ctx, c.Ana, "", false); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("sem id: %v", err)
		}
		// Quem deixou de operar agentes não vê mais o conteúdo, mas ainda apaga.
		former := c.Ana
		former.Role = cp.RoleAuditor
		if _, err := c.s.Read(ctx, former, r.ID, false); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("a dona que virou auditora abriu: %v", err)
		}
		if list, err := c.s.Mine(ctx, former); err != nil || len(list) != 1 {
			t.Errorf("a dona que virou auditora: %+v %v", list, err)
		}
		c.must(c.s.Delete(ctx, former, r.ID)) // ainda gravando: para antes
		if c.s.Active(sbx, "main") {
			t.Error("apagou e continuou gravando")
		}
	})
}

func TestQuandoNaoGrava(t *testing.T) {
	on := cp.RecordingRules{Enabled: new(true)}
	for name, c := range map[string]struct {
		change func(c *scene)
		want   error
	}{
		"de fábrica":            {func(c *scene) { c.rules(cp.RecordingRules{}, on) }, cp.ErrForbidden},
		"o time desliga":        {func(c *scene) { c.rules(on, cp.RecordingRules{Enabled: new(false)}) }, cp.ErrForbidden},
		"de vários times":       {func(c *scene) { c.move(func(sb *cp.Sandbox) { sb.OriginTeam = cp.ManyTeams }) }, cp.ErrForbidden},
		"sem cofre":             {func(c *scene) { c.s.Keys = nil }, cp.ErrConflict},
		"o cofre fora do ar":    {func(c *scene) { c.s.Keys = brokenKeys{} }, cp.ErrSecretsUnavailable},
		"sessão que não há":     {func(c *scene) { c.live[0].Sessions = nil }, cp.ErrConflict},
		"o Relay fora do ar":    {func(c *scene) { c.down = errInjected }, errInjected},
		"sem saber os segredos": {func(c *scene) { c.noValues = errInjected }, errInjected},
		"sandbox antiga":        {func(c *scene) { c.refuse = outdated{} }, cp.ErrConflict},
		"a tela não abre":       {func(c *scene) { c.refuse = errInjected }, cp.ErrConflict},
		"já está gravando":      {func(c *scene) { c.start() }, cp.ErrConflict},
		"gravada noutra partida": {func(c *scene) {
			c.must(c.Store.CreateRecording(ctx, cp.Recording{ID: "r0", OwnerID: c.Ana.ID, SandboxID: sbx, Session: "main", StartedAt: time.Now(), KeepUntil: time.Now().Add(time.Hour)}))
		}, cp.ErrConflict},
		"a pessoa sem espaço":     {func(c *scene) { c.fill(c.Ana.ID, 200*megabyte) }, cp.ErrConflict},
		"a plataforma sem espaço": {func(c *scene) { c.s.MaxBytes = 50; c.fill(c.Bia.ID, 50) }, cp.ErrConflict},
		"parando":                 {func(c *scene) { c.s.Wait() }, cp.ErrConflict},
		"o banco não soma":        {func(c *scene) { c.db.Fail("RecordingBytes") }, storetest.ErrInjected},
		"o banco não cria":        {func(c *scene) { c.db.Fail("CreateRecording") }, storetest.ErrInjected},
		"sem a regra":             {func(c *scene) { c.db.Fail("Organization") }, storetest.ErrInjected},
		"sem a regra do time":     {func(c *scene) { c.db.Fail("GetTeam") }, storetest.ErrInjected},
	} {
		t.Run(name, func(t *testing.T) {
			play(t, func(s *scene) {
				c.change(s)
				before, active := s.count(), s.s.Active(sbx, "main")
				if _, err := s.s.Start(ctx, s.Ana, sbx, "main"); !errors.Is(err, c.want) {
					t.Errorf("%v, esperado %v", err, c.want)
				}
				if s.count() != before || s.s.Active(sbx, "main") != active {
					t.Error("a gravação recusada deixou rastro")
				}
				if n := len(s.told); n > 0 && !strings.Contains(s.told[n-1], " false ") && !active {
					t.Errorf("quem está na sessão ficou com o aviso: %q", s.told)
				}
			})
		})
	}
}

type brokenKeys struct{}

func (brokenKeys) RecordingKey(context.Context) ([]byte, error) { return nil, errInjected }
func (brokenKeys) CreateRecordingKey(context.Context, []byte) (bool, error) {
	return false, errInjected
}

type outdated struct{}

func (outdated) Error() string   { return "antiga" }
func (outdated) HTTPStatus() int { return http.StatusConflict }

func (c *scene) count() int {
	list, err := c.Store.Recordings(ctx, cp.RecordingFilter{})
	c.must(err)
	return len(list)
}

// fill põe na conta da pessoa uma gravação deste tamanho, já parada.
func (c *scene) fill(owner string, bytes int64) {
	c.Helper()
	c.must(c.Store.CreateRecording(ctx, cp.Recording{ID: "cheia", OwnerID: owner, SandboxID: "sbx-0", Session: "x", StartedAt: time.Now(), KeepUntil: time.Now().Add(100 * 24 * time.Hour)}))
	c.must(c.Store.AppendRecording(ctx, "cheia", 0, []byte("x"), bytes, 1))
	_, err := c.Store.EndRecording(ctx, "cheia", time.Now(), cp.RecordingStopped)
	c.must(err)
}

// move troca o time da sandbox, recriando-a.
func (c *scene) move(change func(*cp.Sandbox)) {
	c.Helper()
	sb, err := c.Store.GetSandbox(ctx, sbx)
	c.must(err)
	c.must(c.Store.DeleteSandbox(ctx, sbx))
	change(&sb)
	c.must(c.Store.CreateSandbox(ctx, sb, cp.Quota{}))
}

// Cada mudança para a gravação na conferência seguinte.
func TestConferenciaParaAGravacao(t *testing.T) {
	on := cp.RecordingRules{Enabled: new(true)}
	for name, c := range map[string]struct {
		change func(c *scene)
		want   cp.RecordingEnd
	}{
		"a organização desliga": {func(c *scene) { c.rules(cp.RecordingRules{}, cp.RecordingRules{}) }, cp.RecordingNotAllowed},
		"o time desliga":        {func(c *scene) { c.rules(on, cp.RecordingRules{Enabled: new(false)}) }, cp.RecordingNotAllowed},
		"a dona é bloqueada": {func(c *scene) {
			c.must(c.Store.SetUserAccess(ctx, c.Ana.ID, cp.RoleDev, true))
		}, cp.RecordingNotAllowed},
		"a dona vira auditora": {func(c *scene) {
			c.must(c.Store.SetUserAccess(ctx, c.Ana.ID, cp.RoleAuditor, false))
		}, cp.RecordingNotAllowed},
		"a sandbox muda de time": {func(c *scene) { c.move(func(sb *cp.Sandbox) { sb.TeamID = "" }) }, cp.RecordingNotAllowed},
		"a sandbox some":         {func(c *scene) { c.must(c.Store.DeleteSandbox(ctx, sbx)) }, cp.RecordingSessionEnded},
		"a sandbox suspende":     {func(c *scene) { c.move(func(sb *cp.Sandbox) { sb.State = cp.StateSuspended }) }, cp.RecordingSessionEnded},
		"a sessão acaba":         {func(c *scene) { c.set(func() { c.live[0].Sessions = nil }) }, cp.RecordingSessionEnded},
		"outra com o mesmo nome": {func(c *scene) { c.set(func() { c.live[0].Sessions[0].CreatedAt = time.Now().Add(time.Hour) }) }, cp.RecordingSessionEnded},
	} {
		t.Run(name, func(t *testing.T) {
			play(t, func(s *scene) {
				r := s.start()
				s.show("antes")
				s.must(s.s.Refresh(ctx))
				if !s.s.Active(sbx, "main") {
					t.Fatal("parou sem motivo")
				}
				c.change(s)
				s.must(s.s.Refresh(ctx))
				s.ended(r.ID, c.want)
				if want := " motivo=" + string(c.want); !strings.Contains(s.audited(), "Plataforma recording.stop sbx-1 sessão=main gravação="+r.ID+want) {
					t.Errorf("auditoria sem %q:\n%s", want, s.audited())
				}
			})
		})
	}
}

// Sem conseguir conferir a regra ou os segredos, a gravação para sozinha.
func TestSemConfirmacaoPara(t *testing.T) {
	for name, fail := range map[string]func(c *scene){
		"o banco":     func(c *scene) { c.db.Fail("Recordings") },
		"a sandbox":   func(c *scene) { c.db.Fail("GetSandbox") },
		"a pessoa":    func(c *scene) { c.db.Fail("GetUser") },
		"a regra":     func(c *scene) { c.db.Fail("Organization") },
		"os segredos": func(c *scene) { c.set(func() { c.noValues = errInjected }) },
		"só o Relay":  func(c *scene) { c.set(func() { c.down = errInjected }) },
		"sem contato": func(c *scene) { c.set(func() { c.live = nil }) },
	} {
		t.Run(name, func(t *testing.T) {
			play(t, func(c *scene) {
				r := c.start()
				running, stop := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() { c.s.Run(running); close(done) }()
				time.Sleep(grace / 2)
				fail(c)
				time.Sleep(grace / 2)
				synctest.Wait()
				if !c.s.Active(sbx, "main") {
					t.Fatal("parou na primeira falha")
				}
				time.Sleep(grace + checkEvery)
				synctest.Wait()
				// Sem o Relay, a regra e os segredos ainda se conferem.
				if name == "só o Relay" || name == "sem contato" {
					if !c.s.Active(sbx, "main") {
						t.Error("parou por falta do Relay")
					}
				} else {
					c.ended(r.ID, cp.RecordingLost)
				}
				stop()
				<-done
			})
		})
	}
}

func TestLimitesDeTamanho(t *testing.T) {
	const mb = megabyte
	for name, c := range map[string]struct {
		before func(c *scene)
		want   cp.RecordingEnd
	}{
		"da sessão": {func(c *scene) {
			c.rules(cp.RecordingRules{Enabled: new(true), SessionMB: new(int64(1))}, cp.RecordingRules{})
		}, cp.RecordingSessionFull},
		"da pessoa":     {func(c *scene) { c.fill(c.Ana.ID, 200*mb-100) }, cp.RecordingPersonFull},
		"da plataforma": {func(c *scene) { c.s.MaxBytes = 1000 }, cp.RecordingPlatformFull},
	} {
		t.Run(name, func(t *testing.T) {
			play(t, func(s *scene) {
				c.before(s)
				r := s.start()
				for range 40 {
					if !s.s.Active(sbx, "main") {
						break
					}
					s.last().frames <- frame{websocket.MessageBinary, bytes.Repeat([]byte("0123456789"), 5000)}
					time.Sleep(time.Second)
					synctest.Wait()
				}
				s.ended(r.ID, c.want)
				if got := s.stored(r.ID); got.Bytes > mb || got.Bytes == 0 {
					t.Errorf("guardou %d bytes", got.Bytes)
				}
				events(t, s.content(r.ID)) // o que ficou abre inteiro
				if s.told[len(s.told)-1][:15] != "sbx-1/main fals" {
					t.Errorf("o fim não avisou: %q", s.told)
				}
			})
		})
	}
}

// Uma sandbox que manda sem parar só atrasa o gravador dela.
func TestRitmoDeLeitura(t *testing.T) {
	play(t, func(c *scene) {
		c.start()
		began := time.Now()
		for range 4 { // um fica na mão do leitor, e outro, na do gravador
			c.last().frames <- frame{websocket.MessageBinary, bytes.Repeat([]byte("\x1b]0;"), maxRate/4)}
		}
		if took := time.Since(began); took < 2*time.Second {
			t.Errorf("leu 4 MB em %s", took)
		}
	})
}

func TestQuedaDaConexao(t *testing.T) {
	for _, code := range []websocket.StatusCode{websocket.StatusNormalClosure, protocol.StatusSessionNotFound} {
		play(t, func(c *scene) {
			r := c.start()
			c.show("x")
			c.last().fall <- websocket.CloseError{Code: code}
			c.ended(r.ID, cp.RecordingSessionEnded)
		})
	}
	play(t, func(c *scene) {
		r := c.start()
		c.show("antes S3nha-do")
		c.last().fall <- errors.New("caiu")
		time.Sleep(retryEvery)
		synctest.Wait()
		if len(c.screens) != 2 {
			t.Fatalf("não reabriu a tela: %d", len(c.screens))
		}
		c.show(" depois")
		c.last().fall <- websocket.CloseError{Code: protocol.StatusSessionNotFound}
		c.ended(r.ID, cp.RecordingSessionEnded)
		if got := c.output(r.ID); got != "antes ******** depois" {
			t.Errorf("gravou %q", got)
		}
	})
	play(t, func(c *scene) { // a tela não volta
		r := c.start()
		c.show("x")
		c.set(func() { c.refuse = errInjected })
		c.last().fall <- errors.New("caiu")
		time.Sleep(lostAfter / 2)
		c.must(c.s.Refresh(ctx))
		if !c.s.Active(sbx, "main") {
			t.Fatal("desistiu cedo")
		}
		for range 12 {
			time.Sleep(lostAfter / 20)
			c.must(c.s.Refresh(ctx))
		}
		c.ended(r.ID, cp.RecordingLost)
	})
}

// A plataforma que reinicia guarda o que tinha e continua a mesma gravação.
func TestContinuaDepoisDeReiniciar(t *testing.T) {
	play(t, func(c *scene) {
		r := c.start()
		c.show("um ")
		time.Sleep(2 * time.Second)
		c.s.Wait()
		if got := c.stored(r.ID); got.EndedAt != nil || got.Chunks != 1 {
			t.Fatalf("a parada da plataforma: %+v", got)
		}
		c.s = c.service()
		c.told = nil
		time.Sleep(8 * time.Second)
		c.must(c.s.Refresh(ctx))
		synctest.Wait()
		if !c.s.Active(sbx, "main") || len(c.told) != 1 || !strings.Contains(c.told[0], "true telas=1") {
			t.Fatalf("não continuou: %q", c.told)
		}
		c.show("dois S3nha-do-Banco!")
		c.must(c.s.EndSession(ctx, sbx, "")) // a sandbox parou
		c.ended(r.ID, cp.RecordingSessionEnded)
		if got := c.output(r.ID); got != "um dois "+strings.Repeat("*", len(secret)) {
			t.Errorf("gravou %q", got)
		}
		if cast := c.content(r.ID); strings.Count(cast, `"version"`) != 1 || !strings.Contains(cast, "[10.000,") {
			t.Errorf("arquivo:\n%s", cast)
		}
	})
	for name, change := range map[string]func(c *scene){
		"sem cofre": func(c *scene) { c.s.Keys = nil },
		"outro cofre": func(c *scene) {
			keys := secrets.NewStore(secrets.NewMemory())
			_, err := keys.CreateRecordingKey(ctx, randomKey())
			c.must(err)
			c.s.Keys = keys
		},
	} {
		t.Run(name, func(t *testing.T) {
			play(t, func(c *scene) {
				r := c.start()
				c.show("x")
				c.s.Wait()
				c.s = c.service()
				change(c)
				_ = c.s.Refresh(ctx)
				c.ended(r.ID, cp.RecordingLost)
				if _, err := c.s.Read(ctx, c.Ana, r.ID, false); err == nil {
					t.Error("abriu sem a chave")
				}
			})
		})
	}
	play(t, func(c *scene) { // a chave sumiu do cofre: espera por ela, e nunca cria outra
		r := c.start()
		c.s.Wait()
		c.s = c.service()
		empty := secrets.NewStore(secrets.NewMemory())
		c.s.Keys = empty
		if err := c.s.Refresh(ctx); err == nil || c.stored(r.ID).EndedAt != nil {
			t.Errorf("sem a chave: %v", err)
		}
		if key, _ := empty.RecordingKey(ctx); len(key) > 0 {
			t.Error("criou outra chave, que não abre as de antes")
		}
		c.s.Keys = c.keys
		c.set(func() { c.noValues = errInjected })
		if err := c.s.Refresh(ctx); err == nil || c.s.Active(sbx, "main") {
			t.Errorf("continuou sem saber os segredos: %v", err)
		}
	})
}

func TestPrazo(t *testing.T) {
	day := 24 * time.Hour
	play(t, func(c *scene) {
		r := c.start()
		c.show("x")
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		if want := c.stored(r.ID).StartedAt.Add(30 * day); !r.ExpiresAt.Equal(want) {
			t.Errorf("prazo: %s, esperado %s", r.ExpiresAt, want)
		}
		// Esticar a regra não estica o que já foi gravado.
		c.rules(cp.RecordingRules{Enabled: new(true), KeepDays: new(int64(300))}, cp.RecordingRules{})
		if list, err := c.s.Mine(ctx, c.Ana); err != nil || len(list) != 1 || !list[0].ExpiresAt.Equal(r.ExpiresAt) {
			t.Errorf("regra maior: %+v %v", list, err)
		}
		// Encurtar vale na hora, antes da limpeza, e também desligada.
		c.rules(cp.RecordingRules{}, cp.RecordingRules{KeepDays: new(int64(2))})
		time.Sleep(2*day - time.Minute)
		if _, err := c.s.Read(ctx, c.Ana, r.ID, false); err != nil {
			t.Errorf("antes do prazo: %v", err)
		}
		time.Sleep(time.Minute)
		if _, err := c.s.Read(ctx, c.Ana, r.ID, false); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("vencida: %v", err)
		}
		if list, err := c.s.Mine(ctx, c.Ana); err != nil || len(list) != 0 {
			t.Errorf("a vencida na lista: %+v %v", list, err)
		}
		if state, err := c.s.State(ctx, c.Ana, sbx, "main"); err != nil || state.Last != nil {
			t.Errorf("a vencida no estado: %+v %v", state, err)
		}
		c.must(c.s.Refresh(ctx))
		if c.count() != 0 || !strings.Contains(c.audited(), "Plataforma recording.expire sbx-1") {
			t.Errorf("a limpeza não a apagou:\n%s", c.audited())
		}
	})
	play(t, func(c *scene) { // a que ainda grava para no prazo
		c.rules(cp.RecordingRules{Enabled: new(true), KeepDays: new(int64(1))}, cp.RecordingRules{})
		c.start()
		c.show("x")
		c.s.captures(func(cp.Recording) bool { return true })[0].checked = time.Now().Add(2 * day)
		time.Sleep(day)
		c.must(c.s.Refresh(ctx))
		if c.s.Active(sbx, "main") || c.count() != 0 {
			t.Error("a gravação passou do prazo")
		}
	})
}

// O valor entregue no meio da gravação é apagado desde a primeira vez que aparece.
func TestAprendeAntesDeASandboxReceber(t *testing.T) {
	play(t, func(c *scene) {
		r := c.start()
		c.s.Learn("sbx-2", []string{"de-outra-sandbox"})
		c.s.Learn(sbx, []string{"chegou-agora"})
		c.show("a chegou-agora de-outra-sandbox")
		c.must(c.s.Refresh(ctx)) // não esquece o que já sabia
		c.show(" chegou-agora")
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		if got := c.output(r.ID); got != "a ************ de-outra-sandbox ************" {
			t.Errorf("gravou %q", got)
		}
	})
}

func TestFalhasDoBanco(t *testing.T) {
	play(t, func(c *scene) { // um pedaço que não se guarda para a gravação
		r := c.start()
		c.show("um")
		time.Sleep(flushEvery)
		synctest.Wait()
		c.db.Fail("AppendRecording")
		c.show("dois")
		time.Sleep(flushEvery)
		c.ended(r.ID, cp.RecordingLost)
		if got := c.output(r.ID); got != "um" {
			t.Errorf("gravou %q", got)
		}
	})
	play(t, func(c *scene) { // apagada por fora
		r := c.start()
		_, err := c.Store.DeleteRecording(ctx, r.ID)
		c.must(err)
		c.show("tela")
		time.Sleep(flushEvery)
		synctest.Wait()
		if c.s.Active(sbx, "main") {
			t.Error("continua gravando o que não existe")
		}
	})
	play(t, func(c *scene) { // o fim que não se registra fica para a conferência
		r := c.start()
		c.show("x")
		c.db.Fail("EndRecording")
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		if c.stored(r.ID).EndedAt != nil || c.s.Active(sbx, "main") {
			t.Error("esperava a gravação aberta no banco e parada aqui")
		}
		c.db.Fail()
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		c.ended(r.ID, cp.RecordingStopped)
		if err := c.s.Stop(ctx, c.Ana, sbx, "main"); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("parar de novo: %v", err)
		}
		// Um pedaço que falta não vira uma gravação menor.
		got, err := c.s.Read(ctx, c.Ana, r.ID, false)
		c.must(err)
		got.Chunks++
		if err := got.Copy(ctx, &bytes.Buffer{}); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("faltando um pedaço: %v", err)
		}
		if err := got.Copy(ctx, brokenWriter{}); !errors.Is(err, errInjected) {
			t.Errorf("escrita: %v", err)
		}
	})
	play(t, func(c *scene) { // consultas
		r := c.start()
		if _, err := c.s.Read(ctx, c.Ana, r.ID, false); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("ainda sem nada: %v", err)
		}
		c.show("x")
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		calls := map[string]func() error{
			"Mine":   func() error { _, err := c.s.Mine(ctx, c.Ana); return err },
			"Stored": func() error { _, err := c.s.Stored(ctx, c.Admin); return err },
			"State":  func() error { _, err := c.s.State(ctx, c.Ana, sbx, "main"); return err },
			"Read":   func() error { _, err := c.s.Read(ctx, c.Ana, r.ID, false); return err },
			"Delete": func() error { return c.s.Delete(ctx, c.Ana, r.ID) },
			"Stop":   func() error { return c.s.Stop(ctx, c.Ana, sbx, "main") },
			"End":    func() error { return c.s.EndSession(ctx, sbx, "main") },
			"expira": func() error { return c.s.Refresh(ctx) },
		}
		for method, names := range map[string][]string{
			"Recordings": {"Mine", "Stored", "State", "Read", "Delete", "Stop", "End", "expira"}, "Organization": {"Mine", "Stored", "Read", "State", "expira"},
			"ListUsers": {"Stored"}, "RecordingChunk": {"Read"}, "GetSandbox": {"State", "Stop"}, "DeleteRecording": {"Delete"},
		} {
			c.db.Fail(method)
			for _, name := range names {
				if err := calls[name](); !errors.Is(err, storetest.ErrInjected) {
					t.Errorf("%s sem %s: %v", name, method, err)
				}
			}
		}
		c.db.Fail()
		c.s.Keys = brokenKeys{}
		if err := calls["Read"](); !errors.Is(err, cp.ErrSecretsUnavailable) {
			t.Errorf("sem o cofre: %v", err)
		}
		c.s.Keys = nil
		if err := calls["Read"](); !errors.Is(err, cp.ErrSecretsUnavailable) {
			t.Errorf("sem cofre: %v", err)
		}
		if err := c.s.EndSession(ctx, "", ""); err != nil {
			t.Error(err)
		}
	})
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errInjected }

// Muitos valores grandes: a gravação é recusada, ou para, e nunca segue sem os procurar.
func TestValoresDemaisNaoGrava(t *testing.T) {
	huge := []string{}
	for i := range 1100 {
		var b strings.Builder
		for j := 0; b.Len() < secrets.MaxValueSize-20; j++ {
			fmt.Fprintf(&b, "%07d%09d\n", i, j)
		}
		huge = append(huge, b.String())
	}
	play(t, func(c *scene) {
		c.values = huge
		if _, err := c.s.Start(ctx, c.Ana, sbx, "main"); !errors.Is(err, cp.ErrConflict) || !errors.Is(err, errTooManySecrets) {
			t.Errorf("começou: %v", err)
		}
		if c.count() != 0 || c.s.Active(sbx, "main") || len(c.s.values.people) != 0 {
			t.Error("a gravação recusada deixou rastro")
		}
	})
	for name, grow := range map[string]func(c *scene){
		"entregues à sandbox": func(c *scene) { c.s.Learn(sbx, huge) },
		"na conferência":      func(c *scene) { c.set(func() { c.values = huge }); c.must(c.s.Refresh(ctx)) },
		"ao retomar": func(c *scene) {
			c.s.Wait()
			c.s = c.service()
			c.set(func() { c.values = huge })
			c.must(c.s.Refresh(ctx))
		},
	} {
		play(t, func(c *scene) {
			r := c.start()
			c.show("antes")
			time.Sleep(flushEvery)
			synctest.Wait()
			grow(c)
			select { // o que a tela mostrasse agora já teria os valores
			case c.last().frames <- frame{websocket.MessageBinary, []byte("0000001000000000")}:
			case <-time.After(time.Second):
			}
			c.ended(r.ID, cp.RecordingTooManySecrets)
			if got := c.output(r.ID); got != "antes" {
				t.Errorf("%s: gravou %q", name, got)
			}
		})
	}
}

// A lista da conferência é de antes: a gravação que parou nesse meio-tempo não volta.
func TestConferenciaNaoRessuscitaAParada(t *testing.T) {
	play(t, func(c *scene) {
		r := c.start()
		c.show("x")
		stale := c.stored(r.ID)
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		c.must(c.s.keep(ctx, stale, cp.RecordingPolicy{}))
		synctest.Wait()
		if last := c.told[len(c.told)-1]; c.s.Active(sbx, "main") || !strings.Contains(last, " false ") {
			t.Errorf("voltou a gravar: %q", c.told)
		}
		c.start() // e a sessão está livre para outra
	})
}

// Ao retomar, o valor entregue enquanto se leem os segredos não se perde, e quem para a
// gravação nessa hora é atendido.
func TestRetomarNaoPerdeOQueChegaNoMeio(t *testing.T) {
	for name, during := range map[string]func(c *scene){
		"um valor novo": func(c *scene) { c.s.Learn(sbx, []string{"chegou-agora"}) },
		"a parada": func(c *scene) {
			go func() { _ = c.s.Stop(ctx, c.Ana, sbx, "main") }()
			time.Sleep(time.Second)
		},
	} {
		play(t, func(c *scene) {
			r := c.start()
			c.show("um ")
			c.s.Wait()
			c.s = c.service()
			c.reading = func() { c.reading = nil; during(c) }
			c.must(c.s.Refresh(ctx))
			synctest.Wait()
			if name == "a parada" {
				time.Sleep(time.Minute)
				c.ended(r.ID, cp.RecordingStopped)
				return
			}
			c.show("chegou-agora")
			c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
			if got := c.output(r.ID); got != "um ************" {
				t.Errorf("gravou %q", got)
			}
		})
	}
}

// A que não consegue continuar depois de uma partida para também no banco: senão, ela diria
// que grava até o prazo.
func TestAbertaSemContinuarPara(t *testing.T) {
	for name, fail := range map[string]func(c *scene){
		"o cofre":     func(c *scene) { c.s.Keys = brokenKeys{} },
		"os segredos": func(c *scene) { c.set(func() { c.noValues = errInjected }) },
	} {
		play(t, func(c *scene) {
			r := c.start()
			c.show("x")
			c.s.Wait()
			c.s = c.service()
			fail(c)
			running, stop := context.WithCancel(ctx)
			defer stop()
			go c.s.Run(running)
			time.Sleep(grace - time.Second)
			synctest.Wait()
			if c.stored(r.ID).EndedAt != nil {
				t.Errorf("%s: desistiu cedo", name)
			}
			time.Sleep(2*checkEvery + time.Second)
			c.ended(r.ID, cp.RecordingLost)
			if len(c.s.waiting) != 0 && c.s.Refresh(ctx) == nil && len(c.s.waiting) != 0 {
				t.Errorf("%s: ficou anotada: %v", name, c.s.waiting)
			}
		})
	}
}

// Um pedaço que se perdeu com o banco fora do ar é o fim: a gravação não continua sem ele, nem
// quando o banco volta, e o motivo é o de quando ela parou.
func TestPedacoPerdidoNaoDeixaBuraco(t *testing.T) {
	play(t, func(c *scene) {
		r := c.start()
		c.show("um ")
		time.Sleep(flushEvery)
		synctest.Wait()
		c.db.Fail("AppendRecording", "EndRecording")
		c.show("dois ")
		time.Sleep(flushEvery)
		synctest.Wait()
		if c.s.Active(sbx, "main") || c.stored(r.ID).EndedAt != nil {
			t.Fatal("esperava parada aqui e aberta no banco")
		}
		if err := c.s.Refresh(ctx); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("com o banco fora: %v", err)
		}
		c.db.Fail()
		c.must(c.s.Refresh(ctx))
		synctest.Wait()
		if len(c.screens) != 1 {
			t.Error("continuou depois do buraco")
		}
		c.ended(r.ID, cp.RecordingLost)
		if got := c.output(r.ID); got != "um " {
			t.Errorf("gravou %q", got)
		}
		c.must(c.s.Refresh(ctx))
		if len(c.s.over) != 0 {
			t.Errorf("ficou anotada: %v", c.s.over)
		}
	})
	play(t, func(c *scene) { // o que ainda esperava não entra depois do pedaço que faltou
		r := c.start()
		c.show("um ")
		time.Sleep(flushEvery)
		synctest.Wait()
		cap := c.s.capture(r.ID)
		c.db.Fail("AppendRecording")
		c.show("dois ")
		if why := c.s.append(ctx, cap); why != cp.RecordingLost {
			t.Fatalf("a perda: %q", why)
		}
		c.db.Fail()
		c.show("tres")
		c.must(c.s.Stop(ctx, c.Ana, sbx, "main"))
		if got := c.output(r.ID); got != "um " {
			t.Errorf("gravou %q", got)
		}
	})
}

// Um banco parado não segura quem entrega uma variável à sandbox.
func TestBancoLentoNaoSeguraAsVariaveis(t *testing.T) {
	play(t, func(c *scene) {
		c.start()
		stuck, free := make(chan struct{}), make(chan struct{})
		c.s.Store = &slowStore{Store: c.db, stuck: stuck, free: free}
		c.show("um pedaço")
		time.Sleep(flushEvery)
		<-stuck
		began := time.Now()
		c.s.Learn(sbx, []string{"chegou-agora"})
		if took := time.Since(began); took != 0 {
			t.Errorf("esperou %s pelo banco", took)
		}
		close(free)
	})
}

// slowStore demora no primeiro pedaço que guarda: fecha stuck e espera free, por até 5 segundos.
type slowStore struct {
	Store
	once        sync.Once
	stuck, free chan struct{}
}

func (s *slowStore) AppendRecording(ctx context.Context, id string, seq int, data []byte, bytes, durationMS int64) error {
	s.once.Do(func() {
		close(s.stuck)
		select {
		case <-s.free:
		case <-time.After(5 * time.Second):
		}
	})
	return s.Store.AppendRecording(ctx, id, seq, data, bytes, durationMS)
}

// Quem parte retoma logo o que estava aberto, sem esperar a primeira conferência do relógio.
func TestPartidaRetomaLogo(t *testing.T) {
	play(t, func(c *scene) {
		c.start()
		c.s.Wait()
		c.s = c.service()
		running, stop := context.WithCancel(ctx)
		defer stop()
		began := time.Now()
		go c.s.Run(running)
		synctest.Wait()
		if !c.s.Active(sbx, "main") || time.Since(began) != 0 {
			t.Errorf("não retomou ao partir, em %s", time.Since(began))
		}
	})
}
