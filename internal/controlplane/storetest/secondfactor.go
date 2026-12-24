package storetest

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testSecondFactor(t *testing.T, s cp.Store) {
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s: não confere", what)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(email string, role cp.Role) cp.User {
		u, err := s.CreateLocalUser(ctx, cp.User{Subject: cp.LocalPrefix + email, Email: email, Name: email, Role: role}, "h")
		must(err)
		return u
	}
	ana, bia := person("ana@x.com", cp.RoleDev), person("bia@x.com", cp.RoleAdmin)
	now := time.Now().UTC().Truncate(time.Second)
	missing := func(err error) bool { return errors.Is(err, cp.ErrNotFound) }
	logins := func(u cp.User) int {
		list, err := s.ListWebLogins(ctx, u.ID)
		must(err)
		return len(list)
	}
	login := func(token string, u cp.User, proven bool) {
		must(s.CreateWebLogin(ctx, token, cp.WebLogin{ID: "lgn-" + token, UserID: u.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour), SecondFactor: proven}))
	}

	// Por confirmar: um só, e ele ainda não vale.
	_, err := s.SecondFactor(ctx, ana.ID)
	check("sem fator", missing(err))
	_, err = s.PendingFactor(ctx, ana.ID)
	check("nada por confirmar", missing(err))
	pending := func(id string, u cp.User, replaces string) (string, error) {
		return s.PutPendingFactor(ctx, cp.SecondFactor{ID: id, UserID: u.ID, Kind: cp.FactorTOTP, CreatedAt: now, Replaces: replaces})
	}
	old, err := pending("f1", ana, "")
	check("primeiro", err == nil && old == "")
	old, err = pending("f2", ana, "")
	check("o seguinte toma o lugar", err == nil && old == "f1")
	_, err = pending("fx", cp.User{ID: "00000000-0000-0000-0000-00000000ffff"}, "")
	check("de quem não existe", missing(err))
	got, err := s.PendingFactor(ctx, ana.ID)
	check("por confirmar", err == nil && got.ID == "f2" && got.UserID == ana.ID && got.Kind == cp.FactorTOTP && got.CreatedAt.Equal(now) && got.ConfirmedAt == nil)
	u, _ := s.GetUser(ctx, ana.ID)
	check("ainda não vale", !u.SecondFactor)

	// Ligar encerra os logins, prontos ou não, e só os da pessoa.
	_, err = s.SetPassword(ctx, ana.ID, "h2", false, false) // uma conta com a senha provisória não tem tokens
	must(err)
	login("a", ana, false)
	login("b", bia, false)
	must(s.CreateLoginStep(ctx, "sa", cp.LoginStep{UserID: ana.ID, ExpiresAt: now.Add(time.Hour)}))
	must(s.CreateLoginStep(ctx, "sb", cp.LoginStep{UserID: bia.ID, Setup: true, PasswordHash: "nova", ExpiresAt: now.Add(time.Hour)}))
	must(s.CreateAPIToken(ctx, cp.APIToken{ID: "tok-a", OwnerID: ana.ID, Name: "a", Scopes: []cp.Scope{cp.SandboxesRead}, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, "ha", 5))
	activate := func(id string, u cp.User, drop bool, codes ...string) (cp.DroppedAccess, error) {
		return s.ActivateFactor(ctx, cp.FactorActivation{UserID: u.ID, ID: id, Step: 100, RecoveryHashes: codes, At: now, DropAccess: drop})
	}
	_, err = activate("f1", ana, false)
	check("um que já saiu", errors.Is(err, cp.ErrConflict))
	_, err = activate("f2", bia, false)
	check("o de outra pessoa", errors.Is(err, cp.ErrConflict))
	_, _ = s.TryFactor(ctx, "f2", now)
	n, err := activate("f2", ana, false, "h1", "h2", "h3")
	check("ligar", err == nil && n == (cp.DroppedAccess{}) && logins(ana) == 0 && logins(bia) == 1)
	_, err = s.GetLoginStep(ctx, "sa", now)
	check("o login à espera acaba", missing(err))
	got, err = s.SecondFactor(ctx, ana.ID)
	check("ligado", err == nil && got.ID == "f2" && got.ConfirmedAt != nil && got.ConfirmedAt.Equal(now) && got.RecoveryLeft == 3)
	u, _ = s.GetUser(ctx, ana.ID)
	check("a pessoa tem", u.SecondFactor)
	people, _ := s.ListUsers(ctx)
	check("e a lista diz", len(people) == 2 && people[0].SecondFactor && !people[1].SecondFactor)

	// O login leva o que o decide.
	login("a2", ana, true)
	found, err := s.FindWebLogin(ctx, "a2")
	check("login com o segundo fator", err == nil && found.SecondFactor && found.User.SecondFactor)
	renewed := found.WebLogin
	renewed.SecondFactor = false
	must(s.RenewWebLogin(ctx, "a3", renewed))
	found, err = s.FindWebLogin(ctx, "a3")
	check("renovar leva a marca", err == nil && !found.SecondFactor)

	// O código só anda para a frente.
	check("o que confirmou", errors.Is(s.UseFactorStep(ctx, "f2", 100), cp.ErrConflict))
	check("o seguinte", s.UseFactorStep(ctx, "f2", 102) == nil)
	check("um anterior", errors.Is(s.UseFactorStep(ctx, "f2", 101), cp.ErrConflict))
	together := func(op func() error) int32 {
		var won atomic.Int32
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if op() == nil {
					won.Add(1)
				}
			})
		}
		wg.Wait()
		return won.Load()
	}
	check("o mesmo código ao mesmo tempo", together(func() error { return s.UseFactorStep(ctx, "f2", 103) }) == 1)

	// As tentativas somam nas duas janelas, e acertar zera as duas.
	try := func(at time.Time) cp.FactorTries {
		tries, err := s.TryFactor(ctx, "f2", at)
		must(err)
		return tries
	}
	counts := func(got cp.FactorTries, hour, day int) bool {
		return !got.Refused && got.Hour.Count == hour && got.Day.Count == day
	}
	check("tentativas", counts(try(now), 1, 1) && counts(try(now.Add(time.Minute)), 2, 2) && counts(try(now.Add(59*time.Minute)), 3, 3))
	check("a janela da hora acaba, a do dia não", counts(try(now.Add(time.Hour)), 1, 4))
	must(s.UseFactorStep(ctx, "f2", 200))
	later := now.Add(time.Hour)
	check("acertar zera as duas", counts(try(later), 1, 1))
	check("cada uma conta", together(func() error { _, err := s.TryFactor(ctx, "f2", later); return err }) == 6 && counts(try(later), 8, 8))
	_, _ = try(later), try(later)
	full := try(later)
	check("a hora enche", full.Refused && full.Hour.Count == cp.FactorErrorsPerHour && full.Day.Count == 10)
	for h := 2; h <= 3; h++ {
		for range cp.FactorErrorsPerHour {
			check("a hora seguinte", !try(now.Add(time.Duration(h)*time.Hour)).Refused)
		}
	}
	full = try(now.Add(4 * time.Hour))
	check("o dia enche", full.Refused && full.Day.Count == cp.FactorErrorsPerDay)
	check("a recusada não estende a espera", counts(try(later.Add(24*time.Hour)), 1, 1))
	_, err = s.TryFactor(ctx, "nao", now)
	check("tentativa no que não existe", missing(err))

	// Um código de recuperação serve uma vez, e só para a pessoa.
	_, err = s.UseRecoveryCode(ctx, bia.ID, "h1")
	check("o código de outra pessoa", missing(err))
	left, err := s.UseRecoveryCode(ctx, ana.ID, "h1")
	check("recuperação", err == nil && left == 2)
	check("e zera as tentativas", counts(try(later.Add(24*time.Hour)), 1, 1))
	_, err = s.UseRecoveryCode(ctx, ana.ID, "h1")
	check("um usado não as zera", missing(err) && counts(try(later.Add(24*time.Hour)), 2, 2))
	check("o mesmo ao mesmo tempo", together(func() error { _, err := s.UseRecoveryCode(ctx, ana.ID, "h2"); return err }) == 1)
	must(s.SetRecoveryCodes(ctx, "f2", []string{"n1"}))
	_, err = s.UseRecoveryCode(ctx, ana.ID, "h3")
	check("os de antes saem", missing(err))
	check("códigos de quem não tem fator", missing(s.SetRecoveryCodes(ctx, "nao", []string{"x"})))

	// Trocar: só o que nasceu do fator em uso.
	_, _ = pending("f3", ana, "")
	_, err = activate("f3", ana, false)
	check("quem só provou a senha não troca", errors.Is(err, cp.ErrConflict))
	got, err = s.SecondFactor(ctx, ana.ID)
	check("e o de antes continua", err == nil && got.ID == "f2" && got.RecoveryLeft == 1)
	_, _ = pending("f4", ana, "f2")
	must(s.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: "T1", UpdatedAt: now}))
	must(s.PutChatCode(ctx, ana.ID, "slack", "c1", now.Add(time.Hour)))
	_, err = s.TakeChatCode(ctx, "c1", cp.ChatLink{Service: "slack", Account: "U1", Channel: "D1", CreatedAt: now})
	must(err)
	n, err = activate("f4", ana, true, "m1")
	check("trocar", err == nil && n == (cp.DroppedAccess{Tokens: 1, Chats: 1}))
	got, err = s.SecondFactor(ctx, ana.ID)
	check("trocado", err == nil && got.ID == "f4" && got.Replaces == "f2")
	_, err = s.TryFactor(ctx, "f2", now)
	check("o de antes saiu", missing(err))

	// Apagar, com e sem os logins.
	_, _ = pending("f5", ana, "f4")
	login("a4", ana, true)
	gone, err := s.DeleteFactors(ctx, ana.ID, false)
	slices.Sort(gone)
	check("apagar", err == nil && slices.Equal(gone, []string{"f4", "f5"}) && logins(ana) == 1)
	found, err = s.FindWebLogin(ctx, "a4")
	check("o login que ficou não conta mais como provado", err == nil && !found.SecondFactor)
	_, err = s.UseRecoveryCode(ctx, ana.ID, "m1")
	check("os códigos saem junto", missing(err))
	gone, err = s.DeleteFactors(ctx, ana.ID, true)
	check("apagar com os logins", err == nil && len(gone) == 0 && logins(ana) == 0)
	_, err = s.DeleteFactors(ctx, "00000000-0000-0000-0000-00000000ffff", true)
	check("os de quem não existe", missing(err))

	// O login à espera: conta as tentativas, vence e serve uma vez.
	step, err := s.TryLoginStep(ctx, "sb", now, 2)
	check("à espera", err == nil && step.UserID == bia.ID && step.Setup && step.PasswordHash == "nova" && step.ExpiresAt.Equal(now.Add(time.Hour)))
	_, err = s.TryLoginStep(ctx, "sb", now, 2)
	check("segunda tentativa", err == nil)
	_, err = s.TryLoginStep(ctx, "sb", now, 2)
	check("tentativas demais", missing(err))
	_, err = s.GetLoginStep(ctx, "sb", now)
	check("ler não conta", err == nil)
	_, err = s.GetLoginStep(ctx, "sb", now.Add(time.Hour))
	check("vencido", missing(err))
	check("um só o termina", together(func() error { return s.EndLoginStep(ctx, "sb") }) == 1)
	must(s.CreateLoginStep(ctx, "s1", cp.LoginStep{UserID: bia.ID, ExpiresAt: now}))
	must(s.CreateLoginStep(ctx, "s2", cp.LoginStep{UserID: bia.ID, ExpiresAt: now.Add(time.Minute)}))
	must(s.SweepLoginSteps(ctx, now))
	check("a limpeza leva só o vencido", missing(s.EndLoginStep(ctx, "s1")) && s.EndLoginStep(ctx, "s2") == nil)
	sso, err := s.UpsertUser(ctx, cp.User{Subject: "kc|eva", Email: "eva@x.com", Name: "Eva", Role: cp.RoleAdmin})
	must(err)
	for what, end := range map[string]func() error{
		"trocar a senha": func() error { _, err := s.SetPassword(ctx, bia.ID, "h2", false, false); return err },
		"bloquear":       func() error { return s.SetUserAccess(ctx, bia.ID, cp.RoleAdmin, true) },
	} {
		must(s.CreateLoginStep(ctx, what, cp.LoginStep{UserID: bia.ID, ExpiresAt: now.Add(time.Hour)}))
		must(end())
		_, err = s.GetLoginStep(ctx, what, now)
		check(what+" encerra o login à espera", missing(err))
	}

	// A limpeza apaga o login que a regra não aceita mais: ela pode afrouxar de novo.
	must(s.SetUserAccess(ctx, bia.ID, cp.RoleAdmin, false))
	sweep := func(rule cp.SecondFactorRule) {
		must(s.SweepWebLogins(ctx, cp.EffectiveLogin(cp.LoginRules{SecondFactor: rule}), now))
	}
	login("s-ana", ana, false)
	login("s-bia", bia, false)
	login("s-bia2", bia, true)
	login("s-eva", sso, false)
	sweep("")
	check("opcional", logins(ana) == 1 && logins(bia) == 2 && logins(sso) == 1)
	sweep(cp.SecondFactorAdmins)
	check("administradores: sem o fator, nem o login que provou um", logins(ana) == 1 && logins(bia) == 0 && logins(sso) == 1)
	sweep(cp.SecondFactorEveryone)
	check("todos", logins(ana) == 0 && logins(sso) == 1)
	_, _ = pending("f6", ana, "")
	_, err = activate("f6", ana, false)
	must(err)
	login("s-ana2", ana, false)
	login("s-ana3", ana, true)
	sweep("")
	check("quem tem fator", logins(ana) == 1)
	sweep(cp.SecondFactorEveryone)
	check("e o provado vale sob a regra", logins(ana) == 1)

	// A senha escolhida ao entrar com a provisória vai junto com o fator.
	_, err = s.SetPassword(ctx, bia.ID, "provisoria", true, false)
	must(err)
	_, _ = pending("f7", bia, "")
	_, err = s.ActivateFactor(ctx, cp.FactorActivation{UserID: bia.ID, ID: "nao", Step: 1, At: now, PasswordHash: "escolhida"})
	u, hash, _ := s.LocalUser(ctx, bia.Subject)
	check("sem ligar, a senha fica", errors.Is(err, cp.ErrConflict) && hash == "provisoria" && u.MustChangePassword)
	_, err = s.ActivateFactor(ctx, cp.FactorActivation{UserID: bia.ID, ID: "f7", Step: 1, At: now, PasswordHash: "escolhida"})
	u, hash, _ = s.LocalUser(ctx, bia.Subject)
	check("ligar grava a senha", err == nil && hash == "escolhida" && !u.MustChangePassword && u.SecondFactor)
}
