package storetest

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// scimScene é um provedor de login que manda pessoas por SCIM.
type scimScene struct {
	*testing.T
	cp.Store
	at time.Time
	n  int
}

func newSCIMScene(t *testing.T, s cp.Store, d cp.Directory) *scimScene {
	c := &scimScene{T: t, Store: s, at: time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)}
	// Outro administrador: sem ele, ninguém poderia ser desligado.
	c.enter("idp-chefe|1", cp.RoleAdmin)
	c.must(s.PutLoginProvider(ctx, cp.LoginProvider{ID: "idp-s", Name: "Acme", Kind: cp.LoginOIDC, IssuerURL: "https://login.example.com", ClientID: "c", Allowed: []string{}, Enabled: true}))
	d.Provider, d.Enabled = "idp-s", true
	c.must(s.PutDirectory(ctx, d))
	return c
}

func (c *scimScene) must(err error) {
	c.Helper()
	if err != nil {
		c.Fatal(err)
	}
}

func (c *scimScene) check(what string, ok bool) {
	c.Helper()
	if !ok {
		c.Errorf("%s: não confere", what)
	}
}

func (c *scimScene) enter(subject string, role cp.Role) cp.User {
	c.Helper()
	u, err := c.UpsertUser(ctx, cp.User{Subject: subject, Email: "x@example.com", Name: subject, Role: role})
	c.must(err)
	return u
}

func (c *scimScene) send(external string, active bool) (cp.DirectoryChange, error) {
	c.n++
	return c.CreateDirectoryUser(ctx, cp.DirectoryUser{ID: fmt.Sprintf("scu-%d", c.n), Provider: "idp-s", ExternalID: external, UserName: external + "@Example.com", Active: active, CreatedAt: c.at.Add(time.Duration(c.n) * time.Second)})
}

func (c *scimScene) sent(external string, active bool) cp.DirectoryChange {
	c.Helper()
	out, err := c.send(external, active)
	c.must(err)
	return out
}

func (c *scimScene) turn(id string, active bool, at time.Time) (cp.DirectoryChange, error) {
	return c.ChangeDirectoryUser(ctx, "idp-s", id, at, func(u *cp.DirectoryUser) error {
		u.Active = active
		return nil
	})
}

func (c *scimScene) remove(id string) cp.DirectoryChange {
	c.Helper()
	out, err := c.ChangeDirectoryUser(ctx, "idp-s", id, c.at, func(u *cp.DirectoryUser) error {
		u.DeletedAt = &c.at
		return nil
	})
	c.must(err)
	return out
}

func (c *scimScene) account(id string) cp.User {
	c.Helper()
	u, err := c.GetUser(ctx, id)
	c.must(err)
	return u
}

func testDirectory(t *testing.T, s cp.Store) {
	none, err := s.Directory(ctx, "idp-nada")
	if err != nil || none.Enabled || none.Claim != cp.SubClaim || none.MaxBlocks != cp.DefaultMaxBlocks || none.Stopped != cp.GroupsAbsent {
		t.Fatalf("de fábrica: %+v %v", none, err)
	}
	c := newSCIMScene(t, s, cp.NewDirectory(""))
	c.must(errors.Join(s.NoteDirectoryProblem(ctx, "idp-nada", "x", c.at), s.NoteDirectoryProblem(ctx, "idp-s", "outro", c.at.Add(time.Minute))))
	got, _ := s.Directory(ctx, "idp-s")
	c.check("o último problema", got.Problem == "outro" && got.ProblemAt.Equal(c.at.Add(time.Minute)) && got.Active())
	claim := func(provider, key string, minutes int) bool {
		at := c.at.Add(time.Duration(minutes) * time.Minute)
		due, err := s.ClaimDirectoryNotice(ctx, provider, key, at, at.Add(-time.Hour))
		c.must(err)
		return due
	}
	c.check("sem SCIM, não há o que avisar", !claim("idp-nada", "freio", 0))
	c.check("um aviso por período", claim("idp-s", "freio", 0) && !claim("idp-s", "freio", 59) && claim("idp-s", "freio", 60))
	c.check("um assunto não segura o outro", claim("idp-s", "admin", 60))
	won := make([]bool, 8)
	var wg sync.WaitGroup
	for i := range won {
		wg.Go(func() { won[i] = claim("idp-s", "junto", 0) })
	}
	wg.Wait()
	c.check("em paralelo, só um avisa", len(slices.DeleteFunc(won, func(w bool) bool { return !w })) == 1)
	c.check("os antigos são esquecidos", claim("idp-s", "depois", 60*24*30) && claim("idp-s", "freio", 60))

	token := func(id string, minutes int, expires *time.Time) error {
		at := c.at.Add(time.Duration(minutes) * time.Minute)
		return s.CreateDirectoryToken(ctx, cp.DirectoryToken{ID: id, Provider: "idp-s", Hint: id, CreatedAt: at, ExpiresAt: expires}, "rsc_"+id, at.Add(time.Hour))
	}
	c.check("provedor sem SCIM", errors.Is(s.CreateDirectoryToken(ctx, cp.DirectoryToken{ID: "x", Provider: "idp-nada", CreatedAt: c.at}, "x", c.at), cp.ErrNotFound))
	c.must(token("a", 0, nil))
	c.must(token("b", 1, nil))
	list, err := s.ListDirectoryTokens(ctx, "idp-s")
	c.check("o novo primeiro, e o anterior com prazo", err == nil && len(list) == 2 && list[0].ID == "b" && list[0].ExpiresAt == nil && list[1].ExpiresAt.Equal(c.at.Add(61*time.Minute)))
	c.check("só dois valem", errors.Is(token("c", 2, nil), cp.ErrConflict))
	list, _ = s.ListDirectoryTokens(ctx, "idp-s")
	c.check("a recusa não encurta o que vale", len(list) == 2 && list[0].ExpiresAt == nil)
	c.must(token("c", 90, nil))
	_, err = s.FindDirectoryToken(ctx, "rsc_a")
	c.check("o vencido sai quando nasce outro", errors.Is(err, cp.ErrNotFound))
	c.must(s.SetDirectoryTokenUsed(ctx, "c", c.at))
	found, err := s.FindDirectoryToken(ctx, "rsc_c")
	c.check("achar pelo valor", err == nil && found.Provider == "idp-s" && found.LastUsedAt.Equal(c.at))
	c.check("outro provedor não o apaga", errors.Is(s.DeleteDirectoryToken(ctx, "sso", "c"), cp.ErrNotFound))
	c.must(s.DeleteDirectoryToken(ctx, "idp-s", "c"))
	c.check("usar o apagado", errors.Is(s.SetDirectoryTokenUsed(ctx, "c", c.at), cp.ErrNotFound))

	// Outro servidor: nada do anterior vale, e a pessoa bloqueada continua.
	ana := c.enter("idp-s|ana", cp.RoleDev)
	c.check("desligada já na chegada", c.sent("ana", false).Blocked && c.account(ana.ID).Disabled)
	c.must(s.PutLoginProvider(ctx, cp.LoginProvider{ID: "idp-s", Name: "Acme", Kind: cp.LoginOIDC, IssuerURL: "https://outro.example.com", ClientID: "c", Allowed: []string{}}))
	got, _ = s.Directory(ctx, "idp-s")
	c.check("outro endereço o para", got.Stopped == cp.GroupsMoved && !got.Active())
	met, err := s.MeetDirectory(ctx, "idp-s", ana.ID, "ana", c.at)
	c.check("parado, um login não muda nada", err == nil && met.User.ID == "" && met.Account.Disabled)
	c.must(s.PutDirectory(ctx, got))
	got, _ = s.Directory(ctx, "idp-s")
	_, total, err := s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{})
	list, _ = s.ListDirectoryTokens(ctx, "idp-s")
	c.check("conferido, recomeça vazio, também com o provedor desligado", err == nil && got.Active() && got.Problem == "" && total == 0 && len(list) == 0 && c.account(ana.ID).Disabled)
	c.must(s.ReleaseFromProvider(ctx, ana.ID))
	c.check("liberada", !c.account(ana.ID).Disabled && errors.Is(s.ReleaseFromProvider(ctx, "nao"), cp.ErrNotFound))

	c.sent("bia", true)
	c.must(s.DeleteLoginProvider(ctx, "idp-s"))
	got, _ = s.Directory(ctx, "idp-s")
	_, total, _ = s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{})
	c.check("o provedor leva o SCIM", !got.Enabled && total == 0)
}

func testDirectoryUsers(t *testing.T, s cp.Store) {
	c := newSCIMScene(t, s, cp.NewDirectory(""))
	ana := c.enter("idp-s|ana", cp.RoleDev)
	other := c.enter("idp-outro|ana", cp.RoleDev)
	made := c.sent("ana", true)
	c.check("a conta que já existe é achada pelo sub", made.User.AccountID == ana.ID && !made.Blocked && !made.Released)
	waiting := c.sent("caio", true)
	c.check("sem conta, espera", waiting.User.AccountID == "" && !waiting.User.Conflict)
	_, err := c.send("ana", true)
	c.check("identificador repetido", errors.Is(err, cp.ErrConflict))
	_, err = s.CreateDirectoryUser(ctx, cp.DirectoryUser{ID: "scu-x", Provider: "idp-s", ExternalID: "z", UserName: "ANA@example.com", CreatedAt: c.at})
	c.check("userName repetido, sem ligar para maiúsculas", errors.Is(err, cp.ErrConflict))
	_, err = s.ChangeDirectoryUser(ctx, "idp-s", waiting.User.ID, c.at, func(u *cp.DirectoryUser) error { u.ExternalID = "ana"; return nil })
	c.check("trocar para um repetido", errors.Is(err, cp.ErrConflict))

	for _, q := range []struct {
		q     cp.DirectoryQuery
		n, of int
	}{
		{cp.DirectoryQuery{Limit: 10}, 2, 2}, {cp.DirectoryQuery{}, 0, 2}, {cp.DirectoryQuery{Offset: 1, Limit: 10}, 1, 2}, {cp.DirectoryQuery{Offset: 9, Limit: 10}, 0, 2},
		{cp.DirectoryQuery{Field: cp.DirectoryByUserName, Value: "ANA@EXAMPLE.COM", Limit: 10}, 1, 1}, {cp.DirectoryQuery{Field: cp.DirectoryByExternalID, Value: "ANA", Limit: 10}, 0, 0},
		{cp.DirectoryQuery{Field: cp.DirectoryByID, Value: made.User.ID, Limit: 10}, 1, 1}, {cp.DirectoryQuery{Field: cp.DirectoryByUserName, Value: "' OR 1=1 --", Limit: 10}, 0, 0},
	} {
		list, total, err := s.FindDirectoryUsers(ctx, "idp-s", q.q)
		c.check(fmt.Sprintf("busca %+v", q.q), err == nil && len(list) == q.n && total == q.of)
	}

	// Desligar leva os logins, os tokens de API e a conta de chat, e nada mais dela.
	c.must(s.CreateWebLogin(ctx, "cookie-ana", cp.WebLogin{ID: "lgn-ana", UserID: ana.ID, CreatedAt: c.at, LastSeenAt: c.at, ExpiresAt: c.at.Add(time.Hour)}))
	c.must(s.CreateAPIToken(ctx, cp.APIToken{ID: "tok-ana", OwnerID: ana.ID, Name: "CI", Scopes: []cp.Scope{}, CreatedAt: c.at, ExpiresAt: c.at}, "rat_ana", 5))
	c.must(s.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: "T1", UpdatedAt: c.at}))
	c.must(s.PutChatCode(ctx, ana.ID, "slack", "c1", c.at.Add(time.Hour)))
	_, err = s.TakeChatCode(ctx, "c1", cp.ChatLink{Service: "slack", Account: "U1", Channel: "D1", CreatedAt: c.at})
	c.must(err)
	off, err := c.turn(made.User.ID, false, c.at)
	c.check("desligar", err == nil && off.Blocked && off.Before.Active && off.Account.Disabled && off.User.BlockedAt != nil)
	got := c.account(ana.ID)
	_, noLogin := s.FindWebLogin(ctx, "cookie-ana")
	tokens, _ := s.ListAPITokens(ctx, ana.ID)
	chats, _ := s.ChatLinks(ctx, ana.ID)
	c.check("a conta", got.Disabled && got.BlockedByProvider && !got.BlockedByAdmin && errors.Is(noLogin, cp.ErrNotFound) && len(tokens) == 0 && len(chats) == 0)
	c.check("a de outro provedor com o mesmo sub não muda", !c.account(other.ID).Disabled)
	again, err := c.turn(made.User.ID, false, c.at)
	c.check("repetir não muda nada", err == nil && !again.Blocked && again.Account.Disabled)
	on, err := c.turn(made.User.ID, true, c.at)
	c.check("reativar", err == nil && on.Released && !c.account(ana.ID).Disabled && on.User.BlockedAt != nil)

	// Um login gravado ao mesmo tempo que o corte não volta a valer, nem o que existia antes dele.
	late := func(cookie string) {
		c.must(s.CreateWebLogin(ctx, cookie, cp.WebLogin{ID: "lgn-" + cookie, UserID: ana.ID, CreatedAt: c.at, LastSeenAt: c.at, ExpiresAt: c.at.Add(time.Hour)}))
		c.must(s.CreateLoginStep(ctx, cookie, cp.LoginStep{UserID: ana.ID, ExpiresAt: c.at.Add(time.Hour)}))
	}
	gone := func(cookie string) bool {
		_, err := s.FindWebLogin(ctx, cookie)
		_, step := s.GetLoginStep(ctx, cookie, c.at) // a senha certa, à espera do segundo fator
		c.check("o login e o que espera o código têm o mesmo fim", errors.Is(err, cp.ErrNotFound) == errors.Is(step, cp.ErrNotFound))
		return errors.Is(err, cp.ErrNotFound)
	}
	late("antes")
	_, err = c.turn(made.User.ID, false, c.at)
	c.check("o corte apaga o que havia", err == nil && gone("antes"))
	late("repetido")
	_, err = c.turn(made.User.ID, false, c.at)
	c.check("a repetição apaga o login atrasado", err == nil && gone("repetido"))
	late("religado")
	_, err = c.turn(made.User.ID, true, c.at)
	c.check("religar também", err == nil && gone("religado"))
	late("valendo")
	_, err = c.turn(made.User.ID, true, c.at)
	c.check("quem não foi desligada continua dentro", err == nil && !gone("valendo"))

	// Cada um só desfaz o seu.
	c.must(s.SetUserAccess(ctx, ana.ID, cp.RoleDev, true))
	_, err = c.turn(made.User.ID, false, c.at)
	c.must(err)
	on, err = c.turn(made.User.ID, true, c.at)
	c.check("o provedor não desfaz o bloqueio da administração", err == nil && on.Account.Disabled && c.account(ana.ID).Disabled && c.account(ana.ID).BlockedByAdmin)
	_, err = c.turn(made.User.ID, false, c.at)
	c.must(errors.Join(err, s.SetUserAccess(ctx, ana.ID, cp.RoleAuditor, false)))
	got = c.account(ana.ID)
	c.check("nem ela o do provedor", got.Disabled && got.Role == cp.RoleAuditor && !got.BlockedByAdmin)

	// Apagar é desligar, e a mesma pessoa pode voltar com outro registro.
	c.check("apagar quem já estava desligada", !c.remove(made.User.ID).Blocked)
	_, err = c.turn(made.User.ID, true, c.at)
	c.check("o apagado não muda mais", errors.Is(err, cp.ErrNotFound))
	list, total, err := s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{Field: cp.DirectoryByAccount, Value: ana.ID, Limit: 1})
	c.check("a apagada ainda explica o bloqueio", err == nil && total == 1 && list[0].DeletedAt != nil)
	managed, err := s.ManagedAccounts(ctx, "idp-s")
	c.check("e só o provedor a libera", err == nil && slices.Equal(managed, []string{ana.ID}))
	back := c.sent("ana", true)
	c.check("recontratada", back.Released && back.User.AccountID == ana.ID && !c.account(ana.ID).Disabled)
	c.check("apagar desliga", c.remove(back.User.ID).Blocked)
	wrong := errors.New("não")
	_, err = s.ChangeDirectoryUser(ctx, "idp-s", waiting.User.ID, c.at, func(u *cp.DirectoryUser) error { u.Active = false; return wrong })
	list, _, _ = s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{Limit: 10})
	c.check("recusada, a mudança não fica", errors.Is(err, wrong) && len(list) == 1 && list[0].Active)

	// Quem fala pelo SSO da instalação não alcança conta de outra origem.
	own, err := s.CreateLocalUser(ctx, cp.User{Subject: "local|eva@example.com", Email: "eva@example.com", Name: "Eva", Role: cp.RoleDev}, "h")
	c.must(errors.Join(err, s.PutDirectory(ctx, cp.Directory{Provider: cp.SSOProvider, Enabled: true, Claim: cp.SubClaim})))
	for i, external := range []string{own.Subject, "idp-outro|ana"} {
		out, err := s.CreateDirectoryUser(ctx, cp.DirectoryUser{ID: fmt.Sprint("scu-sso", i), Provider: cp.SSOProvider, ExternalID: external, UserName: external, CreatedAt: c.at})
		c.check(external, err == nil && out.User.AccountID == "" && !out.Blocked)
	}
	c.check("nenhuma mudou", !c.account(own.ID).Disabled && !c.account(other.ID).Disabled)
}

func testMeetDirectory(t *testing.T, s cp.Store) {
	d := cp.NewDirectory("")
	d.Claim = "oid"
	c := newSCIMScene(t, s, d)
	meet := func(u cp.User, key string) cp.DirectoryChange {
		t.Helper()
		out, err := s.MeetDirectory(ctx, "idp-s", u.ID, key, c.at)
		c.must(err)
		return out
	}
	ana, bia := c.enter("idp-s|a", cp.RoleDev), c.enter("idp-s|b", cp.RoleDev)
	c.check("quem o provedor não mandou", meet(ana, "ana").User.ID == "")
	made := c.sent("ana", true)
	c.check("achada pelo último login", made.User.AccountID == ana.ID)
	late := c.sent("bia", false)
	out := meet(bia, "bia")
	c.check("desligada antes do primeiro login", late.User.AccountID == "" && out.Blocked && out.User.AccountID == bia.ID && c.account(bia.ID).Disabled)
	before, _ := s.Directory(ctx, "idp-s")
	c.at = c.at.Add(time.Minute)
	c.check("sem o campo, vale a ligação que existe", meet(ana, "").User.ID == made.User.ID)
	after, _ := s.Directory(ctx, "idp-s")
	c.check("um login não é um aviso do provedor", before.LastChangeAt != nil && after.LastChangeAt.Equal(*before.LastChangeAt))
	_, err := s.MeetDirectory(ctx, "idp-s", "nao", "x", c.at)
	c.check("conta que não existe", errors.Is(err, cp.ErrNotFound))

	// Um campo que duas contas têm não identifica ninguém. O login de cada uma continua dizendo
	// quem entrou, também repetido, e não vale se o provedor desligou quem tem o campo.
	eva, leo := c.enter("idp-s|e", cp.RoleDev), c.enter("idp-s|l", cp.RoleDev)
	meet(eva, "vendas")
	meet(leo, "vendas")
	both := c.sent("vendas", true)
	c.check("conflito", both.User.Conflict && both.User.AccountID == "")
	for _, u := range []cp.User{eva, leo, eva} {
		out := meet(u, "vendas")
		c.check("em conflito, a conta é a de quem entrou", out.Account.ID == u.ID && out.User.Conflict && !out.Refused && !out.Blocked)
	}
	_, err = c.turn(both.User.ID, false, c.at)
	c.must(err)
	for range 2 {
		out := meet(leo, "vendas")
		c.check("em conflito e desligada, o login não vale", out.Refused && out.Account.ID == leo.ID && !c.account(leo.ID).Disabled && !c.account(eva.ID).Disabled)
	}
	meet(leo, "leo")
	c.check("resolvido, o login seguinte liga", meet(eva, "vendas").Blocked && !c.account(leo.ID).Disabled)
	c.check("a conta de outra pessoa mandada", func() bool { meet(ana, "ana2"); return c.sent("ana2", false).User.Conflict }() && !c.account(ana.ID).Disabled)

	// Uma segunda conta com o identificador de quem já está ligada.
	max, ivo := c.enter("idp-s|m", cp.RoleDev), c.enter("idp-s|i", cp.RoleDev)
	meet(max, "max")
	linked := c.sent("max", true).User
	out = meet(ivo, "max")
	c.check("a segunda conta é um conflito", out.User.Conflict && !out.Before.Conflict && out.User.AccountID == max.ID && out.Account.ID == ivo.ID && !out.Refused)
	c.check("e continua sendo no aviso seguinte", func() bool {
		out, err := c.turn(linked.ID, false, c.at)
		return err == nil && out.Blocked && out.User.Conflict
	}())
	out = meet(ivo, "max")
	c.check("desligada, nenhuma das duas entra", out.Refused && out.Account.ID == ivo.ID && !c.account(ivo.ID).Disabled && c.account(max.ID).Disabled)
	c.remove(linked.ID)
	c.check("nem depois de apagada", meet(ivo, "max").Refused)
	meet(ivo, "ivo")
	c.check("com o próprio identificador, entra", !meet(ivo, "ivo").Refused)
	boss := c.enter("idp-s|boss", cp.RoleAdmin)
	c.enter("idp-chefe|1", cp.RoleDev)
	_, err = s.MeetDirectory(ctx, "idp-s", boss.ID, "max", c.at)
	c.check("recusar o último administrador trancaria a plataforma", errors.Is(err, cp.ErrLastAdmin))
	c.enter("idp-chefe|1", cp.RoleAdmin)

	// O apagado antes do primeiro login continua recusado; o recriado vale mais que ele.
	gone := c.sent("gil", true)
	c.remove(gone.User.ID)
	gil := c.enter("idp-s|g", cp.RoleDev)
	c.check("apagado antes de entrar", meet(gil, "gil").Blocked)
	first := c.sent("rui", true)
	c.remove(first.User.ID)
	second := c.sent("rui", true)
	rui := c.enter("idp-s|r", cp.RoleDev)
	out = meet(rui, "rui")
	c.check("recriado antes de entrar", !out.Blocked && out.User.ID == second.User.ID)

	// De um backup: quem entra pelo provedor volta; quem ele já desligou, não.
	restore := func(id string) {
		_, err := s.ChangeDirectoryUser(ctx, "idp-s", id, c.at, func(u *cp.DirectoryUser) error { u.Active, u.Restored = false, true; return nil })
		c.must(err)
	}
	restore(second.User.ID)
	c.check("restaurada, espera", c.account(rui.ID).Disabled)
	got, _ := s.Directory(ctx, "idp-s")
	got.Enabled = false
	c.must(s.PutDirectory(ctx, got))
	out = meet(rui, "rui")
	c.check("entrou, também com o SCIM desligado", out.Released && !out.User.Restored && !c.account(rui.ID).Disabled)
	c.must(s.ReleaseFromProvider(ctx, bia.ID))
	c.check("desligado, o SCIM não bloqueia de novo", !meet(bia, "bia").Account.Disabled)
	got.Enabled, got.Claim = true, cp.SubClaim
	c.must(s.PutDirectory(ctx, got))
	c.check("ligado, sim", meet(bia, "bia").Blocked)
}

func testDirectoryBrake(t *testing.T, s cp.Store) {
	d := cp.NewDirectory("")
	d.MaxBlocks = 3
	c := newSCIMScene(t, s, d)
	var ids []string
	for i := range 6 {
		c.enter(fmt.Sprintf("idp-s|p%d", i), cp.RoleDev)
		ids = append(ids, c.sent(fmt.Sprintf("p%d", i), true).User.ID)
	}
	// Em paralelo, como um provedor que perdeu a lista de pessoas.
	errs := make([]error, 6)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() { _, errs[i] = c.turn(id, false, c.at) })
	}
	wg.Wait()
	off, left := 0, ""
	for i, err := range errs {
		switch {
		case err == nil:
			off++
		case errors.Is(err, cp.ErrDirectoryBrake):
			left = ids[i]
		default:
			t.Error(err)
		}
	}
	c.check("só três por hora", off == 3 && left != "")
	list, _, _ := s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{Field: cp.DirectoryByID, Value: left, Limit: 1})
	c.check("a recusada continua ligada", list[0].Active && !c.account(list[0].AccountID).Disabled)
	c.check("quem não tem conta não conta", !c.sent("sem-conta", false).Blocked)
	for _, id := range ids {
		_, err := c.turn(id, true, c.at)
		c.must(err)
	}
	c.must(s.SetUserAccess(ctx, list[0].AccountID, cp.RoleDev, false))
	_, err := c.turn(left, false, c.at)
	c.check("religar não devolve a cota", errors.Is(err, cp.ErrDirectoryBrake))
	c.must(s.SetUserAccess(ctx, list[0].AccountID, cp.RoleDev, true))
	out, err := c.turn(left, false, c.at)
	c.check("quem já estava bloqueada não espera", err == nil && out.Blocked && out.User.BlockedAt == nil)
	for i, err := range errs {
		if err != nil && ids[i] != left {
			_, late := c.turn(ids[i], false, c.at.Add(cp.BrakeWindow))
			c.check("uma hora depois", late == nil)
		}
	}

	// O último administrador que consegue entrar.
	chief := c.enter("idp-s|chefe", cp.RoleAdmin)
	c.enter("idp-chefe|1", cp.RoleDev)
	last := c.sent("chefe", true)
	_, err = c.turn(last.User.ID, false, c.at.Add(3*cp.BrakeWindow))
	c.check("o último administrador", errors.Is(err, cp.ErrLastAdmin) && !c.account(chief.ID).Disabled)
}

// Descobrir no login que a pessoa foi desligada não gasta a cota do provedor.
func testDirectoryBrakeLogin(t *testing.T, s cp.Store) {
	d := cp.NewDirectory("")
	d.MaxBlocks = 1
	c := newSCIMScene(t, s, d)
	c.sent("tarde", false)
	late := c.enter("idp-s|tarde", cp.RoleDev)
	out, err := s.MeetDirectory(ctx, "idp-s", late.ID, "tarde", c.at)
	c.check("bloqueada no login", err == nil && out.Blocked && out.User.BlockedAt == nil)
	c.enter("idp-s|ana", cp.RoleDev)
	_, err = c.turn(c.sent("ana", true).User.ID, false, c.at)
	c.check("a cota está inteira", err == nil)
}

func testSweepDirectory(t *testing.T, s cp.Store) {
	c := newSCIMScene(t, s, cp.NewDirectory(""))
	year := 365 * 24 * time.Hour
	count := func() int {
		// Um registro apagado só se vê pelo que ele recusa: aqui, pelo primeiro login.
		n := 0
		for _, external := range []string{"a", "b", "c"} {
			u := c.enter("idp-s|"+external, cp.RoleDev)
			if out, err := s.MeetDirectory(ctx, "idp-s", u.ID, external, c.at); err == nil && out.Blocked {
				n++
			}
		}
		return n
	}
	ana := c.enter("idp-s|ana", cp.RoleDev)
	records := func() int {
		_, n, err := s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{Field: cp.DirectoryByAccount, Value: ana.ID})
		c.must(err)
		return n
	}
	for range 3 {
		c.remove(c.sent("ana", true).User.ID)
	}
	c.must(s.SweepDirectoryUsers(ctx, "idp-nada", c.at, year, 0))
	c.must(s.SweepDirectoryUsers(ctx, "idp-s", c.at, year, 9))
	c.check("na última hora, o freio ainda os conta", records() == 3)
	c.must(s.SweepDirectoryUsers(ctx, "idp-s", c.at.Add(3*year), year, 9))
	c.check("fica o último, que explica o bloqueio", records() == 1 && c.account(ana.ID).BlockedByProvider)

	for i, external := range []string{"a", "b", "c"} {
		out := c.sent(external, true)
		at := c.at.Add(time.Duration(i) * time.Minute)
		_, err := s.ChangeDirectoryUser(ctx, "idp-s", out.User.ID, at, func(u *cp.DirectoryUser) error { u.DeletedAt = &at; return nil })
		c.must(err)
	}
	c.sent("viva", true)
	c.must(s.SweepDirectoryUsers(ctx, "idp-s", c.at.Add(time.Hour), year, 2))
	c.check("sem conta, só os mais novos", count() == 2)
	_, total, err := s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{})
	c.check("quem não foi apagado fica", err == nil && total == 1)
	c.remove(c.sent("velho", true).User.ID)
	c.must(s.SweepDirectoryUsers(ctx, "idp-s", c.at.Add(year), year, 9))
	old := c.enter("idp-s|velho", cp.RoleDev)
	out, err := s.MeetDirectory(ctx, "idp-s", old.ID, "velho", c.at)
	c.check("depois de um ano, é esquecido", err == nil && !out.Blocked && out.User.ID == "")
}

// O login e a administração mexem nas mesmas contas: a ordem das travas é uma só.
func testDirectoryAtOnce(t *testing.T, s cp.Store) {
	c := newSCIMScene(t, s, cp.NewDirectory(""))
	admins := []cp.User{c.enter("idp-s|a", cp.RoleAdmin), c.enter("idp-s|b", cp.RoleAdmin), c.enter("idp-s|c", cp.RoleAdmin)}
	for i := range admins {
		c.sent(fmt.Sprint("k", i), true)
	}
	errs := make(chan error, 2*len(admins)*10)
	var wg sync.WaitGroup
	for i, u := range admins {
		wg.Go(func() {
			for range 10 {
				_, err := s.MeetDirectory(ctx, "idp-s", u.ID, fmt.Sprint("k", i), c.at)
				errs <- err
			}
		})
		wg.Go(func() {
			for range 10 {
				errs <- s.SetUserAccess(ctx, u.ID, cp.RoleAdmin, false)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		c.must(err)
	}
}
