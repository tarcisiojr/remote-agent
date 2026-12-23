package access_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

const firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"

// loginSetup são os logins sobre um banco que falha quando o teste pede.
type loginSetup struct {
	*access.Sessions
	a     cptest.AutoEnv
	store *storetest.Faulty
	t     *testing.T
}

func setupSessions(t *testing.T) loginSetup {
	t.Helper()
	a := cptest.SetupAuto(t, cptest.Accounts{})
	store := storetest.NewFaulty(a.Store)
	return loginSetup{access.NewSessions(store, a.Svc, cptest.QuietLog()), a, store, t}
}

// rules troca as regras do login; zero é o que a organização não escolheu.
func (s loginSetup) rules(maximum, idle time.Duration) {
	s.t.Helper()
	o, _ := s.a.Store.Organization(context.Background())
	o.Policy.Login = cp.LoginRules{}
	if maximum > 0 {
		o.Policy.Login.MaxSeconds = new(int64(maximum / time.Second))
	}
	if idle > 0 {
		o.Policy.Login.IdleSeconds = new(int64(idle / time.Second))
	}
	if err := s.a.Store.SetOrganization(context.Background(), o); err != nil {
		s.t.Fatal(err)
	}
}

func (s loginSetup) start(u cp.User) string {
	s.t.Helper()
	token, _, err := s.Start(context.Background(), u, false, firefox, "")
	if err != nil {
		s.t.Fatal(err)
	}
	return token
}

func (s loginSetup) valid(token string) bool {
	s.t.Helper()
	_, err := s.User(context.Background(), token)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		s.t.Fatal(err)
	}
	return err == nil
}

func (s loginSetup) audits(action string) (out []string) {
	list, _ := s.a.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 50, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{action}}}})
	for _, e := range list {
		out = append(out, e.Detail)
	}
	return out
}

func TestLoginVenceSemUso(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s := setupSessions(t)
		s.rules(8*time.Hour, 30*time.Minute)
		used, idle := s.start(s.a.Ana), s.start(s.a.Ana)
		for range 3 {
			time.Sleep(20 * time.Minute)
			left, err := s.Used(ctx, used)
			if err != nil || *left.IdleIn != 1800 || left.IdleSeconds != 1800 {
				t.Fatalf("uso: %+v %v", left, err)
			}
			// Ler, consultar o tempo e listar não são uso.
			_ = s.valid(idle)
			_, _ = s.Time(ctx, idle)
			_, _ = s.Places(ctx, s.a.Ana, idle)
		}
		if !s.valid(used) || s.valid(idle) {
			t.Error("só o que alguém usou continua")
		}
		if _, err := s.Used(ctx, idle); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("o vencido não volta: %v", err)
		}
		if left, err := s.Time(ctx, used); err != nil || left.EndsIn != 7*3600 {
			t.Errorf("a validade não depende do uso: %+v %v", left, err)
		}
	})
}

// O vencido que ninguém consultou é apagado: tirar o limite depois não o revive.
func TestAumentarORegraNaoReviveOVencido(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := setupSessions(t)
		s.rules(0, 30*time.Minute)
		token := s.start(s.a.Ana)
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); s.Sweep(ctx, time.Minute) }()
		time.Sleep(20 * time.Minute)
		if !s.valid(token) {
			t.Error("a limpeza apagou um que vale")
		}
		s.store.Fail("SweepWebLogins")
		time.Sleep(5 * time.Minute)
		s.store.Fail()
		time.Sleep(10 * time.Minute)
		s.rules(0, 0)
		if s.valid(token) {
			t.Error("o login vencido voltou a valer")
		}
		stop()
		<-done
	})
}

func TestOndeEstouConectado(t *testing.T) {
	ctx := context.Background()
	s := setupSessions(t)
	ana, bia := s.a.Ana, s.a.Bia
	here, there, other := s.start(ana), s.start(ana), s.start(bia)
	list, err := s.Places(ctx, ana, here)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	ids := map[bool]string{}
	for _, p := range list {
		ids[p.Current] = p.ID
		if p.Device != "Firefox no Linux" || !p.EndsAt.Equal(p.CreatedAt.Add(12*time.Hour)) {
			t.Errorf("lugar: %+v", p)
		}
	}
	if err := s.EndPlace(ctx, bia, ids[false]); !errors.Is(err, cp.ErrNotFound) || !s.valid(there) {
		t.Errorf("ninguém encerra o de outra pessoa: %v", err)
	}
	if err := s.EndPlace(ctx, ana, ids[false]); err != nil || s.valid(there) || !s.valid(here) {
		t.Errorf("sair de um lugar: %v", err)
	}
	there = s.start(ana)
	if err := s.EndPlaces(ctx, ana, here); err != nil || s.valid(there) || !s.valid(here) {
		t.Errorf("sair dos outros: %v", err)
	}
	if err := s.EndPlaces(ctx, ana, ""); err != nil || s.valid(here) || !s.valid(other) {
		t.Errorf("sair de todos: %v", err)
	}
	if got := s.audits("auth.logout_place"); len(got) != 3 {
		t.Errorf("auditoria: %v", got)
	}
}

// endedMeanwhile é um banco em que alguém encerra o login na hora de renová-lo.
type endedMeanwhile struct{ cp.Store }

func (s endedMeanwhile) RenewWebLogin(ctx context.Context, _ string, l cp.WebLogin) error {
	_, err := s.DeleteWebLogins(ctx, l.UserID, []string{l.ID})
	return errors.Join(err, cp.ErrNotFound)
}

// Entrar de novo no mesmo navegador não deixa o login anterior valendo até o prazo dele,
// nem derruba o que está aberto nas outras abas.
func TestEntrarDeNovoRenovaOLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s := setupSessions(t)
		again := func(u cp.User, previous string) string {
			t.Helper()
			token, _, err := s.Start(ctx, u, false, firefox, previous)
			if err != nil {
				t.Fatal(err)
			}
			return token
		}
		old := s.start(s.a.Ana)
		_, before, _ := s.Find(ctx, old)
		time.Sleep(11 * time.Hour)
		renewed := again(s.a.Ana, old)
		_, after, err := s.Find(ctx, renewed)
		if err != nil || after.ID != before.ID || !after.ExpiresAt.Equal(time.Now().Add(12*time.Hour)) {
			t.Errorf("%+v %v", after, err)
		}
		if s.valid(old) {
			t.Error("o cookie antigo continua valendo")
		}
		// O vencido não volta: é outro login.
		time.Sleep(13 * time.Hour)
		third := again(s.a.Ana, renewed)
		if _, l, _ := s.Find(ctx, third); l.ID == before.ID {
			t.Error("reviveu um login vencido")
		}
		// Encerrado enquanto a pessoa entrava.
		s.Sessions = access.NewSessions(endedMeanwhile{s.a.Store}, s.a.Svc, cptest.QuietLog())
		if third = again(s.a.Ana, third); !s.valid(third) {
			t.Error("não entrou")
		}
		// Outra pessoa no mesmo navegador: o de quem saiu da frente acaba.
		if bia := again(s.a.Bia, third); s.valid(third) || !s.valid(bia) {
			t.Error("o login de quem estava antes continua valendo")
		}
	})
}

func TestAdministracaoEncerraOsLogins(t *testing.T) {
	ctx := context.Background()
	s := setupSessions(t)
	one, two, admin := s.start(s.a.Ana), s.start(s.a.Ana), s.start(s.a.Admin)
	for _, u := range []cp.User{s.a.Ana, s.a.Bia, {ID: "x", Role: cp.RoleAuditor}} {
		if _, err := s.EndPerson(ctx, u, s.a.Ana.ID); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s: %v", u.Role, err)
		}
	}
	if _, err := s.EndPerson(ctx, s.a.Admin, "ninguém"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("quem não existe: %v", err)
	}
	if n, err := s.EndPerson(ctx, s.a.Admin, s.a.Ana.ID); n != 2 || err != nil || s.valid(one) || s.valid(two) || !s.valid(admin) {
		t.Errorf("%d %v", n, err)
	}
	if got := s.audits("person.logins_end"); len(got) != 1 || got[0] != "2 logins encerrados" {
		t.Errorf("auditoria: %v", got)
	}
}

// O preview não tem o cookie da plataforma: confere pelo id do login.
func TestConferirPeloID(t *testing.T) {
	ctx := context.Background()
	s := setupSessions(t)
	token := s.start(s.a.Ana)
	_, l, err := s.Find(ctx, token)
	if err != nil || s.Check(ctx, s.a.Ana.ID, l.ID) != nil {
		t.Fatalf("vale: %v", err)
	}
	if err := s.Check(ctx, s.a.Bia.ID, l.ID); !errors.Is(err, cp.ErrLoginEnded) {
		t.Errorf("de outra pessoa: %v", err)
	}
	s.store.Fail("GetWebLogin")
	if err := s.Check(ctx, s.a.Ana.ID, l.ID); !errors.Is(err, storetest.ErrInjected) || errors.Is(err, cp.ErrLoginEnded) {
		t.Errorf("sem resposta não é recusa: %v", err)
	}
	s.store.Fail()
	if err := s.a.Store.SetUserAccess(ctx, s.a.Ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, s.a.Ana.ID, l.ID); !errors.Is(err, cp.ErrLoginEnded) {
		t.Errorf("bloqueada: %v", err)
	}
}

// Uma conexão aberta acaba com o login: na hora, se alguém o encerra, e na conferência
// seguinte, se ele vence. Sem resposta do banco, ela espera um pouco.
func TestConexaoAcabaComOLogin(t *testing.T) {
	for name, c := range map[string]struct {
		do     func(s loginSetup, token string)
		within time.Duration
		ends   bool
	}{
		"nada acontece":                {func(loginSetup, string) {}, time.Hour, false},
		"a pessoa saiu":                {func(s loginSetup, token string) { _ = s.End(t.Context(), token) }, 0, true},
		"a administração a tira":       {func(s loginSetup, _ string) { _, _ = s.EndPerson(t.Context(), s.a.Admin, s.a.Ana.ID) }, 0, true},
		"a pessoa entrou de novo aqui": {func(s loginSetup, token string) { _, _, _ = s.Start(t.Context(), s.a.Ana, false, firefox, token) }, time.Hour, false},
		"outra pessoa entrou aqui":     {func(s loginSetup, token string) { _, _, _ = s.Start(t.Context(), s.a.Bia, false, firefox, token) }, 0, true},
		"outra pessoa saiu":            {func(s loginSetup, _ string) { _ = s.End(t.Context(), s.start(s.a.Bia)) }, time.Hour, false},
		"a senha mudou por fora": {func(s loginSetup, _ string) {
			_ = s.a.Store.SetUserAccess(t.Context(), s.a.Ana.ID, cp.RoleDev, true)
			s.Recheck(t.Context())
		}, 0, true},
		"a regra diminuiu": {func(s loginSetup, _ string) { time.Sleep(2 * time.Hour); s.rules(time.Hour, 0) }, 15 * time.Second, true},
		"o banco caiu e voltou": {func(s loginSetup, _ string) {
			s.store.Fail("GetWebLogin")
			time.Sleep(40 * time.Second)
			s.store.Fail()
		}, time.Hour, false},
		"o banco não volta": {func(s loginSetup, _ string) { s.store.Fail("GetWebLogin") }, 90 * time.Second, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := setupSessions(t)
				ended := 0
				s.Ended = func(context.Context) { ended++ }
				token := s.start(s.a.Ana)
				_, l, _ := s.Find(t.Context(), token)
				held, release := s.Hold(t.Context(), s.a.Ana.ID, l.ID)
				defer release()
				synctest.Wait()
				if held.Err() != nil {
					t.Fatal("caiu com o login valendo")
				}
				c.do(s, token)
				if c.within > 0 {
					time.Sleep(c.within)
				}
				synctest.Wait()
				if got := held.Err() != nil; got != c.ends {
					t.Errorf("caiu=%v", got)
				}
				if c.ends && c.within == 0 && ended != 1 {
					t.Errorf("quem mantém conexões por fora soube %d vezes", ended)
				}
			})
		})
	}
}

func TestLoginsComOBancoFora(t *testing.T) {
	ctx := context.Background()
	for _, op := range []string{"Organization", "FindWebLogin", "ListWebLogins", "DeleteWebLogins", "TouchWebLogin", "RenewWebLogin", "GetWebLogin", "GetUser"} {
		t.Run(op, func(t *testing.T) {
			s := setupSessions(t)
			token := s.start(s.a.Ana)
			bia := s.start(s.a.Bia)
			list, _ := s.Places(ctx, s.a.Ana, token)
			s.store.Fail(op)
			calls := map[string]error{}
			_, _, calls["Renew"] = s.Start(ctx, s.a.Bia, false, firefox, bia)
			_, _, calls["Start"] = s.Start(ctx, s.a.Ana, false, strings.Repeat("x", 5000), "")
			_, calls["User"] = s.User(ctx, token)
			calls["Check"] = s.Check(ctx, s.a.Ana.ID, list[0].ID)
			_, calls["Time"] = s.Time(ctx, token)
			_, calls["Used"] = s.Used(ctx, token)
			_, calls["Places"] = s.Places(ctx, s.a.Ana, token)
			_, calls["EndPerson"] = s.EndPerson(ctx, s.a.Admin, s.a.Ana.ID)
			calls["EndPlaces"] = s.EndPlaces(ctx, s.a.Ana, token)
			calls["EndPlace"] = s.EndPlace(ctx, s.a.Ana, list[0].ID)
			calls["End"] = s.End(ctx, token)
			failed := 0
			for name, err := range calls {
				if errors.Is(err, storetest.ErrInjected) {
					failed++
				} else if err != nil && !errors.Is(err, cp.ErrNotFound) {
					t.Errorf("%s: %v", name, err)
				}
			}
			if failed == 0 {
				t.Error("a falha não chegou a ninguém")
			}
		})
	}
}
