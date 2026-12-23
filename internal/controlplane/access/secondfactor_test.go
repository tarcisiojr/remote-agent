package access_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

// factorEnv é uma conta com senha e o relógio parado: só o teste o move.
type factorEnv struct {
	*access.Service
	t        *testing.T
	a        cptest.AutoEnv
	db       *storetest.Faulty
	vault    *secrets.Store
	kv       *faultyKV
	sessions *access.Sessions
	lia      cp.User
	notices  *[]string
}

// faultyKV é um cofre que falha quando o teste pede.
type faultyKV struct {
	secrets.KV
	down atomic.Bool
}

func (k *faultyKV) Read(ctx context.Context, path string) (map[string]string, error) {
	if k.down.Load() {
		return nil, storetest.ErrInjected
	}
	return k.KV.Read(ctx, path)
}

func (k *faultyKV) Write(ctx context.Context, path string, data map[string]string) error {
	if k.down.Load() {
		return storetest.ErrInjected
	}
	return k.KV.Write(ctx, path, data)
}

func (k *faultyKV) Delete(ctx context.Context, path string) error {
	if k.down.Load() {
		return storetest.ErrInjected
	}
	return k.KV.Delete(ctx, path)
}

func withFactors(t *testing.T, test func(e factorEnv)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		a, db := cptest.SetupFaulty(t, nil)
		kv := &faultyKV{KV: secrets.NewMemory()}
		vault := secrets.NewStore(kv)
		e := factorEnv{Service: access.New(a.Svc, db, vault), t: t, a: a, db: db, vault: vault, kv: kv, sessions: access.NewSessions(db, a.Svc, cptest.QuietLog()), notices: new([]string)}
		e.Notify = func(userID, text string) { *e.notices = append(*e.notices, userID+": "+text) }
		if err := e.SetLocalEnabled(t.Context(), a.Admin, true); err != nil {
			t.Fatal(err)
		}
		e.lia = e.person("lia@x.com", cp.RoleDev)
		test(e)
	})
}

// person cria uma conta que já trocou a senha provisória.
func (e factorEnv) person(email string, role cp.Role) cp.User {
	e.t.Helper()
	_, initial, err := e.CreatePerson(e.t.Context(), e.a.Admin, email, strings.Split(email, "@")[0], role)
	if err != nil {
		e.t.Fatal(err)
	}
	in, err := e.CheckPassword(e.t.Context(), email, initial, strong)
	if err != nil {
		e.t.Fatal(err)
	}
	return in.User
}

func (e factorEnv) reload(u cp.User) cp.User {
	e.t.Helper()
	u, err := e.a.Store.GetUser(e.t.Context(), u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e factorEnv) demand(r cp.SecondFactorRule) {
	e.t.Helper()
	o, err := e.a.Store.Organization(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	o.Policy.Login.SecondFactor = r
	if err := e.a.Store.SetOrganization(e.t.Context(), o); err != nil {
		e.t.Fatal(err)
	}
}

func (e factorEnv) code(secret string) string { return cptest.TOTP(e.t, secret, time.Now()) }

// next espera o código seguinte: o de antes já foi usado.
func (e factorEnv) next(secret string) string {
	time.Sleep(30 * time.Second)
	return e.code(secret)
}

// turnOn liga o segundo fator pelas configurações.
func (e factorEnv) turnOn(u cp.User) (secret string, recovery []string) {
	e.t.Helper()
	f, err := e.SetupFactor(e.t.Context(), u, strong, "")
	if err != nil {
		e.t.Fatal(err)
	}
	codes, err := e.ConfirmFactor(e.t.Context(), u, e.code(f.Secret), false)
	if err != nil {
		e.t.Fatal(err)
	}
	return f.Secret, codes
}

// password entra com a senha certa e devolve o login à espera.
func (e factorEnv) password(email string) access.Entered {
	e.t.Helper()
	in, err := e.CheckPassword(e.t.Context(), email, strong, "")
	if err != nil {
		e.t.Fatal(err)
	}
	return in
}

func (e factorEnv) audited(action string) (out []string) {
	list, _ := e.a.Store.PageAudit(e.t.Context(), cp.PageQuery{Limit: 50, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{action}}}})
	for _, a := range list {
		out = append(out, a.Actor+" > "+a.Target+" "+a.Detail)
	}
	return out
}

func (e factorEnv) fails(what string, err, want error) {
	e.t.Helper()
	if !errors.Is(err, want) {
		e.t.Errorf("%s: %v, esperado %v", what, err, want)
	}
}

func TestLigarESoEntrarComOCodigo(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		if in := e.password("lia@x.com"); in.Step != "" || in.User.ID != e.lia.ID {
			t.Fatalf("sem segundo fator, a senha basta: %+v", in)
		}
		_, err := e.SetupFactor(ctx, e.lia, "errada", "")
		e.fails("ligar sem a senha", err, cp.ErrInvalidInput)
		_, err = e.ConfirmFactor(ctx, e.lia, "123456", false)
		e.fails("confirmar sem ter começado", err, cp.ErrConflict)

		f, err := e.SetupFactor(ctx, e.lia, strong, "")
		if err != nil || !strings.Contains(f.URI, f.Secret) {
			t.Fatalf("%+v %v", f, err)
		}
		if in := e.password("lia@x.com"); in.Step != "" {
			t.Fatal("a chave por confirmar já vale")
		}
		wrong := e.code(f.Secret)[1:] + "x"
		_, err = e.ConfirmFactor(ctx, e.lia, wrong, false)
		e.fails("confirmar com o código errado", err, access.ErrWrongCode)
		used := e.code(f.Secret)
		codes, err := e.ConfirmFactor(ctx, e.lia, " "+used[:3]+" "+used[3:]+"\n", false)
		if err != nil || len(codes) != 10 {
			t.Fatalf("%v %v", codes, err)
		}
		status, err := e.Factor(ctx, e.lia)
		if err != nil || !status.Enabled || status.Required || status.RecoveryLeft != 10 || status.Since == nil {
			t.Fatalf("%+v %v", status, err)
		}

		in := e.password("LIA@x.com")
		if in.Step == "" || in.Setup {
			t.Fatalf("%+v", in)
		}
		_, err = e.FinishLogin(ctx, "outro", used)
		e.fails("outro navegador", err, access.ErrLoginStep)
		_, err = e.FinishLogin(ctx, in.Step, used)
		e.fails("o código que confirmou não serve de novo", err, access.ErrWrongCode)
		out, err := e.FinishLogin(ctx, in.Step, e.next(f.Secret))
		if err != nil || out.User.ID != e.lia.ID || len(out.Codes) != 0 {
			t.Fatalf("%+v %v", out, err)
		}
		_, err = e.FinishLogin(ctx, in.Step, e.next(f.Secret))
		e.fails("o login à espera serve uma vez", err, access.ErrLoginStep)

		if got := e.audited("login.second_factor_on"); len(got) != 1 {
			t.Errorf("auditoria: %q", got)
		}
		if len(*e.notices) != 1 || !strings.HasPrefix((*e.notices)[0], e.lia.ID+": ") {
			t.Errorf("avisos: %q", *e.notices)
		}
		everything, _ := e.a.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
		for _, entry := range everything {
			for _, secret := range append([]string{f.Secret, used}, codes...) {
				if strings.Contains(entry.Detail+entry.Target, secret) {
					t.Errorf("a auditoria guarda um segredo: %+v", entry)
				}
			}
		}
	})
}

// O banco só tem o hash dos códigos de recuperação, e a chave só está no cofre.
func TestCodigoDeRecuperacaoServeUmaVez(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		secret, codes := e.turnOn(e.lia)
		enter := func(code string) error {
			_, err := e.FinishLogin(ctx, e.password("lia@x.com").Step, code)
			return err
		}
		if err := enter(strings.ToUpper(strings.ReplaceAll(codes[0], "-", " "))); err != nil {
			t.Fatal(err)
		}
		e.fails("de novo", enter(codes[0]), access.ErrWrongCode)
		e.fails("inventado", enter("aaaa-bbbb-cccc-dddd"), access.ErrWrongCode)
		e.fails("vazio", enter(""), access.ErrWrongCode)
		e.fails("enorme", enter(strings.Repeat("1", 5000)), access.ErrWrongCode)
		if status, _ := e.Factor(ctx, e.lia); status.RecoveryLeft != 9 {
			t.Errorf("%+v", status)
		}
		if got := e.audited("login.recovery_code"); len(got) != 1 || !strings.Contains(got[0], "restam 9") {
			t.Errorf("%q", got)
		}

		_, err := e.RenewRecoveryCodes(ctx, e.lia, strong, "")
		e.fails("trocar sem o código", err, access.ErrWrongCode)
		_, err = e.RenewRecoveryCodes(ctx, e.lia, "errada", e.next(secret))
		e.fails("trocar sem a senha", err, cp.ErrInvalidInput)
		renewed, err := e.RenewRecoveryCodes(ctx, e.lia, strong, e.next(secret))
		if err != nil || len(renewed) != 10 {
			t.Fatal(renewed, err)
		}
		e.fails("um dos antigos", enter(codes[1]), access.ErrWrongCode)
		if err := enter(renewed[3]); err != nil {
			t.Error(err)
		}
	})
}

func TestCodigoNaoSeRepeteEmPedidosSimultaneos(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		secret, codes := e.turnOn(e.lia)
		for name, code := range map[string]string{"do aplicativo": e.next(secret), "de recuperação": codes[0]} {
			var in atomic.Int32
			var wg sync.WaitGroup
			for range 4 {
				step := e.password("lia@x.com").Step
				wg.Go(func() {
					if _, err := e.FinishLogin(t.Context(), step, code); err == nil {
						in.Add(1)
					}
				})
			}
			wg.Wait()
			if in.Load() != 1 {
				t.Errorf("código %s: %d entraram", name, in.Load())
			}
		}
		// Dois códigos bons no mesmo login à espera também dão um login só.
		step := e.password("lia@x.com").Step
		var in atomic.Int32
		var wg sync.WaitGroup
		for _, code := range codes[1:4] {
			wg.Go(func() {
				if _, err := e.FinishLogin(t.Context(), step, code); err == nil {
					in.Add(1)
				}
			})
		}
		wg.Wait()
		if in.Load() != 1 {
			t.Errorf("um login à espera virou %d", in.Load())
		}
	})
}

// O relógio que volta atrás não faz um código usado valer de novo.
func TestCodigoAnteriorAoUsadoNaoVale(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		secret, _ := e.turnOn(e.lia)
		time.Sleep(2 * time.Minute)
		before, after := e.code(secret), cptest.TOTP(t, secret, time.Now().Add(30*time.Second))
		if _, err := e.FinishLogin(t.Context(), e.password("lia@x.com").Step, after); err != nil {
			t.Fatal(err)
		}
		_, err := e.FinishLogin(t.Context(), e.password("lia@x.com").Step, before)
		e.fails("o do passo anterior", err, access.ErrWrongCode)
	})
}

func TestTentativasDoSegundoFator(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		secret, codes := e.turnOn(e.lia)
		time.Sleep(time.Minute)
		wrong := func(step string) error {
			bad := []byte(e.code(secret))
			bad[0] = '0' + (bad[0]-'0'+5)%10
			_, err := e.FinishLogin(ctx, step, string(bad))
			return err
		}
		step := e.password("lia@x.com").Step
		for range 5 {
			e.fails("código errado", wrong(step), access.ErrWrongCode)
		}
		_, err := e.FinishLogin(ctx, step, e.code(secret))
		e.fails("o login à espera acaba depois de cinco", err, access.ErrLoginStep)
		// Um login novo não zera a conta.
		step = e.password("lia@x.com").Step
		for range 5 {
			e.fails("código errado", wrong(step), access.ErrWrongCode)
		}
		before := len(*e.notices)
		for range 2 {
			_, err = e.FinishLogin(ctx, e.password("lia@x.com").Step, e.code(secret))
			e.fails("a conta espera", err, access.ErrTooManyAttempts)
		}
		if got := e.audited("login.second_factor_blocked"); len(got) != 1 || len(*e.notices) != before+1 {
			t.Errorf("avisa uma vez: %q %q", got, *e.notices)
		}
		// Quem sabe a senha não tranca o dono: o código de recuperação entra.
		if _, err := e.FinishLogin(ctx, e.password("lia@x.com").Step, codes[0]); err != nil {
			t.Errorf("recuperação: %v", err)
		}
		time.Sleep(time.Hour)
		if _, err := e.FinishLogin(ctx, e.password("lia@x.com").Step, e.code(secret)); err != nil {
			t.Errorf("depois de uma hora: %v", err)
		}
	})
}

func TestLoginAEsperaVence(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		secret, _ := e.turnOn(e.lia)
		finish := func(change func()) error {
			step := e.password("lia@x.com").Step
			change()
			_, err := e.FinishLogin(ctx, step, e.next(secret))
			return err
		}
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		e.fails("cinco minutos", finish(func() { time.Sleep(5 * time.Minute) }), access.ErrLoginStep)
		e.fails("a conta bloqueada", finish(func() { must(e.SetAccess(ctx, e.a.Admin, e.lia.ID, cp.RoleDev, true)) }), access.ErrLoginStep)
		must(e.SetAccess(ctx, e.a.Admin, e.lia.ID, cp.RoleDev, false))
		e.fails("a senha trocada", finish(func() { must(e.ChangePassword(ctx, e.lia, strong, "outra senha comprida", false)) }), access.ErrLoginStep)
		must(e.ChangePassword(ctx, e.lia, "outra senha comprida", strong, false))
		e.fails("o fator zerado", finish(func() { must(e.ResetFactor(ctx, e.a.Admin, e.lia.ID)) }), access.ErrLoginStep)
	})
}

// A senha provisória não contorna o segundo fator, e só é trocada depois dele.
func TestSenhaNovaNaoContornaOSegundoFator(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		secret, _ := e.turnOn(e.lia)
		initial, err := e.ResetPassword(ctx, e.a.Admin, e.lia.ID)
		if err != nil {
			t.Fatal(err)
		}
		in, err := e.CheckPassword(ctx, "lia@x.com", initial, "a senha nova da lia")
		if err != nil || in.Step == "" {
			t.Fatalf("%+v %v", in, err)
		}
		if _, err := e.CheckPassword(ctx, "lia@x.com", initial, ""); !errors.Is(err, access.ErrMustChangePassword) {
			t.Fatalf("a senha mudou antes do código: %v", err)
		}
		if _, err := e.FinishLogin(ctx, in.Step, e.next(secret)); err != nil {
			t.Fatal(err)
		}
		if in, err := e.CheckPassword(ctx, "lia@x.com", "a senha nova da lia", ""); err != nil || in.Step == "" {
			t.Fatalf("%+v %v", in, err)
		}
	})
}

func TestRegraQuePassaAObrigar(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		start := func(u cp.User, proven bool) string {
			token, _, err := e.sessions.Start(ctx, u, proven, firefox, "")
			if err != nil {
				t.Fatal(err)
			}
			return token
		}
		valid := func(token string) bool {
			_, err := e.sessions.User(ctx, token)
			return err == nil
		}
		boss := e.person("boss@x.com", cp.RoleAdmin)
		lia, chief, sso := start(e.lia, false), start(boss, false), start(e.a.Ana, false)
		e.demand(cp.SecondFactorAdmins)
		if !valid(lia) || valid(chief) || !valid(sso) {
			t.Fatal("só quem administra com senha precisa entrar de novo")
		}
		e.demand(cp.SecondFactorEveryone)
		if valid(lia) || !valid(sso) {
			t.Fatal("quem entra com senha precisa entrar de novo; quem entra por SSO, não")
		}
		if places, err := e.sessions.Places(ctx, e.lia, start(e.lia, true)); err != nil || len(places) != 1 {
			t.Errorf("o login que não vale aparece na lista: %v %v", places, err)
		}

		// A senha leva a ligar, e nada mais: ninguém fica de fora.
		in := e.password("lia@x.com")
		if in.Step == "" || !in.Setup {
			t.Fatalf("%+v", in)
		}
		_, err := e.FinishLogin(ctx, in.Step, "123456")
		e.fails("terminar sem ter começado a ligar", err, cp.ErrConflict)
		f, err := e.SetupAtLogin(ctx, in.Step)
		if err != nil {
			t.Fatal(err)
		}
		other := e.password("lia@x.com")
		out, err := e.FinishLogin(ctx, in.Step, e.code(f.Secret))
		if err != nil || len(out.Codes) != 10 || !out.User.SecondFactor {
			t.Fatalf("%+v %v", out, err)
		}
		_, err = e.SetupAtLogin(ctx, other.Step)
		e.fails("quem só provou a senha não troca o fator já ligado", err, access.ErrLoginStep)
		if !valid(start(e.lia, true)) {
			t.Error("com o segundo fator, o login vale")
		}
		status, err := e.Factor(ctx, e.lia)
		if err != nil || !status.Required {
			t.Errorf("%+v %v", status, err)
		}
		e.fails("desligar o que é exigido", e.DisableFactor(ctx, e.lia, strong, e.next(f.Secret)), cp.ErrConflict)
	})
}

func TestTrocarEDesligar(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		e.fails("desligar o que não existe", e.DisableFactor(ctx, e.lia, strong, ""), cp.ErrConflict)
		_, err := e.RenewRecoveryCodes(ctx, e.lia, strong, "")
		e.fails("códigos sem fator", err, cp.ErrConflict)
		_, err = e.SetupFactor(ctx, e.a.Ana, strong, "")
		e.fails("o de quem entra por SSO é do provedor", err, cp.ErrConflict)

		// Uma chave começada antes, só com a senha, não troca o fator ligado depois.
		stale, err := e.SetupFactor(ctx, e.lia, strong, "")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(16 * time.Minute)
		_, err = e.ConfirmFactor(ctx, e.lia, e.code(stale.Secret), false)
		e.fails("a chave por confirmar vence", err, cp.ErrConflict)

		old, _ := e.turnOn(e.lia)
		_, err = e.SetupFactor(ctx, e.lia, strong, "")
		e.fails("trocar só com a senha", err, access.ErrWrongCode)
		f, err := e.SetupFactor(ctx, e.lia, strong, e.next(old))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.FinishLogin(ctx, e.password("lia@x.com").Step, e.next(old)); err != nil {
			t.Errorf("o de antes vale até o novo ser confirmado: %v", err)
		}
		if err := e.a.Store.CreateAPIToken(ctx, cp.APIToken{ID: "tok", OwnerID: e.lia.ID, Name: "CI"}, "h", 10); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ConfirmFactor(ctx, e.lia, e.next(f.Secret), true); err != nil {
			t.Fatal(err)
		}
		if got := e.audited("login.second_factor_change"); len(got) != 1 {
			t.Errorf("%q", got)
		}
		if list, _ := e.a.Store.ListAPITokens(ctx, e.lia.ID); len(list) != 0 {
			t.Errorf("os tokens ficaram: %v", list)
		}
		_, err = e.FinishLogin(ctx, e.password("lia@x.com").Step, e.next(old))
		e.fails("o aplicativo de antes", err, access.ErrWrongCode)

		e.fails("desligar sem o código", e.DisableFactor(ctx, e.lia, strong, ""), access.ErrWrongCode)
		if err := e.DisableFactor(ctx, e.lia, strong, e.next(f.Secret)); err != nil {
			t.Fatal(err)
		}
		if in := e.password("lia@x.com"); in.Step != "" || len(e.audited("login.second_factor_off")) != 1 {
			t.Errorf("desligado: %+v", in)
		}
	})
}

func TestZerarOSegundoFator(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		boss := e.person("boss@x.com", cp.RoleAdmin)
		e.turnOn(e.lia)
		e.turnOn(boss)
		boss = e.reload(boss)
		token, _, err := e.sessions.Start(ctx, e.reload(e.lia), true, firefox, "")
		if err != nil {
			t.Fatal(err)
		}
		e.fails("um dev", e.ResetFactor(ctx, e.a.Ana, e.lia.ID), cp.ErrForbidden)
		e.fails("o próprio", e.ResetFactor(ctx, boss, boss.ID), cp.ErrConflict)
		e.fails("de quem não existe", e.ResetFactor(ctx, boss, "nao"), cp.ErrNotFound)
		e.fails("de quem não tem", e.ResetFactor(ctx, boss, e.a.Ana.ID), cp.ErrConflict)
		if err := e.ResetFactor(ctx, boss, e.lia.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.sessions.User(ctx, token); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("o login continua: %v", err)
		}
		if in := e.password("lia@x.com"); in.Step != "" {
			t.Error("o fator zerado ainda é pedido")
		}

		e.fails("pelo servidor, sem conta", e.ResetFactorOnServer(ctx, "x@x.com"), cp.ErrNotFound)
		if err := e.ResetFactorOnServer(ctx, " Boss@x.com"); err != nil {
			t.Fatal(err)
		}
		got := e.audited("person.second_factor_reset")
		slices.Sort(got)
		if len(got) != 2 || !strings.HasPrefix(got[0], "Plataforma > boss@x.com") || !strings.Contains(got[0], "pelo servidor") || !strings.HasPrefix(got[1], "boss > lia@x.com") {
			t.Errorf("%q", got)
		}
	})
}

// O que falhar no meio não deixa ninguém entrar sem o código, nem um fator pela metade.
func TestSegundoFatorComAlgoForaDoAr(t *testing.T) {
	withFactors(t, func(e factorEnv) {
		ctx := t.Context()
		for _, method := range []string{"Organization", "PutPendingFactor", "SecondFactor", "LocalUser"} {
			e.db.Fail(method)
			_, err := e.SetupFactor(ctx, e.lia, strong, "")
			e.fails("começar sem "+method, err, storetest.ErrInjected)
		}
		e.db.Fail("Organization")
		_, err := e.CheckPassword(ctx, "lia@x.com", strong, "")
		e.fails("sem saber a regra, ninguém entra", err, storetest.ErrInjected)
		_, err = e.Factor(ctx, e.lia)
		e.fails("situação", err, storetest.ErrInjected)
		e.fails("desligar", e.DisableFactor(ctx, e.lia, strong, ""), storetest.ErrInjected)
		e.db.Fail()
		e.kv.down.Store(true)
		_, err = e.SetupFactor(ctx, e.lia, strong, "")
		e.fails("começar sem o cofre", err, storetest.ErrInjected)
		e.kv.down.Store(false)

		f, err := e.SetupFactor(ctx, e.lia, strong, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"PendingFactor", "TryFactor", "ActivateFactor"} {
			e.db.Fail(method)
			_, err := e.ConfirmFactor(ctx, e.lia, e.code(f.Secret), false)
			e.fails("confirmar sem "+method, err, storetest.ErrInjected)
		}
		e.db.Fail()
		codes, err := e.ConfirmFactor(ctx, e.lia, e.code(f.Secret), false)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)

		step := e.password("lia@x.com").Step
		for _, method := range []string{"GetUser", "SecondFactor", "TryFactor"} {
			e.db.Fail(method)
			_, err := e.FinishLogin(ctx, step, e.code(f.Secret))
			e.fails("entrar sem "+method, err, storetest.ErrInjected)
		}
		step = e.password("lia@x.com").Step
		for method, code := range map[string]string{"TryLoginStep": e.code(f.Secret), "UseFactorStep": e.code(f.Secret), "UseRecoveryCode": codes[0]} {
			e.db.Fail(method)
			_, err := e.FinishLogin(ctx, step, code)
			e.fails("entrar sem "+method, err, storetest.ErrInjected)
		}
		e.db.Fail("CreateLoginStep")
		_, err = e.CheckPassword(ctx, "lia@x.com", strong, "")
		e.fails("esperar o código", err, storetest.ErrInjected)
		e.db.Fail()
		e.kv.down.Store(true)
		_, err = e.FinishLogin(ctx, step, e.code(f.Secret))
		e.fails("entrar sem o cofre", err, storetest.ErrInjected)
		e.kv.down.Store(false)

		for _, method := range []string{"SetRecoveryCodes", "DeleteFactors"} {
			e.db.Fail(method)
			var err error
			if method == "DeleteFactors" {
				err = e.DisableFactor(ctx, e.lia, strong, e.next(f.Secret))
				e.fails("zerar", e.ResetFactor(ctx, e.a.Admin, e.lia.ID), storetest.ErrInjected)
			} else {
				_, err = e.RenewRecoveryCodes(ctx, e.lia, strong, e.next(f.Secret))
			}
			e.fails(method, err, storetest.ErrInjected)
		}
		e.db.Fail()

		// Sem a chave no cofre, o aplicativo não entra; a recuperação entra.
		id, err := e.a.Store.SecondFactor(ctx, e.lia.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.vault.SetFactorSecret(ctx, cp.SecondFactor{ID: id.ID, UserID: "outra"}, f.Secret); err != nil {
			t.Fatal(err)
		}
		_, err = e.FinishLogin(ctx, e.password("lia@x.com").Step, e.next(f.Secret))
		e.fails("a chave gravada para outra pessoa", err, access.ErrWrongCode)
		if _, err := e.FinishLogin(ctx, e.password("lia@x.com").Step, codes[1]); err != nil {
			t.Error(err)
		}
		// O cofre que não apaga não segura quem desliga.
		e.kv.down.Store(true)
		if err := e.DisableFactor(ctx, e.lia, strong, codes[2]); err != nil {
			t.Error(err)
		}
	})
}
