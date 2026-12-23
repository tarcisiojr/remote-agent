package profiles_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/profiles"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

var ctx = context.Background()

// applier finge o Relay: a sandbox busca o perfil e confirma.
type applier struct {
	service *profiles.Service
	calls   []string
	err     error
}

func (a *applier) ApplyProfile(ctx context.Context, id string) error {
	a.calls = append(a.calls, id)
	if a.err != nil {
		return a.err
	}
	p, err := a.service.ForSandbox(ctx, id)
	if err != nil {
		return err
	}
	return a.service.Applied(ctx, id, protocol.ProfileResult{Hash: p.Hash})
}

type env struct {
	cptest.Env
	*profiles.Service
	relay *applier
	lead  cp.User // maintainer do time
}

func setup(t *testing.T, secrets cp.UserSecrets) env {
	t.Helper()
	e := env{Env: cptest.Setup(t, nil, secrets), relay: &applier{}}
	e.MaintainersEdit(t, true)
	e.lead = e.Person(t, "leo", cp.RoleDev)
	e.Team(t, "time", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.lead: cp.TeamMaintainer})
	e.on(e.Store, secrets)
	return e
}

func (e *env) on(db profiles.Store, secrets cp.UserSecrets) {
	e.Service = profiles.New(db, e.Svc, e.Blueprints.Library, e.relay, cptest.QuietLog())
	e.relay.service = e.Service
}

func skill(name, body string) profiles.SkillRequest {
	return profiles.SkillRequest{Files: map[string]string{"SKILL.md": fmt.Sprintf("---\nname: %s\ndescription: Use em %s.\n---\n%s\n", name, name, body)}}
}

func (e env) create(t *testing.T, user cp.User, level, name string) cp.ProfileItem {
	t.Helper()
	i, err := e.CreateSkill(ctx, user, profiles.RefOf(user, level), skill(name, "v1"))
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func (e env) write(t *testing.T, user cp.User, level, text string) {
	t.Helper()
	if err := e.SaveInstructions(ctx, user, profiles.RefOf(user, level), text, 0); err != nil {
		t.Fatal(err)
	}
}

// sandbox cria uma sandbox da Ana, no time ou pessoal.
func (e env) sandbox(t *testing.T, team string) cp.Sandbox {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: team})
	if err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
}

func (e env) lastAudit(t *testing.T) cp.AuditEntry {
	t.Helper()
	page, err := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 1})
	if err != nil || len(page) == 0 {
		t.Fatal(err)
	}
	return page[0]
}

const no, reads, edits = 0, 1, 2

// Nível x pessoa: o que cada uma consegue. O perfil pessoal é invisível para
// todos, inclusive para quem administra.
func TestQuemPodeOQue(t *testing.T) {
	e := setup(t, nil)
	auditor := e.Person(t, "aud", cp.RoleAuditor)
	orgItem, teamItem, anaItem := e.create(t, e.Admin, "organization", "a"), e.create(t, e.lead, "time", "b"), e.create(t, e.Ana, "me", "c")

	cases := []struct {
		who             string
		user            cp.User
		org, team, mine int
	}{
		{"admin", e.Admin, edits, edits, no},
		{"maintainer", e.lead, reads, edits, no},
		{"membro, dona do pessoal", e.Ana, reads, reads, edits},
		{"dev de fora", e.Bia, reads, no, no},
		{"auditor", auditor, reads, no, no},
	}
	for _, c := range cases {
		for _, l := range []struct {
			item cp.ProfileItem
			ref  cp.ProfileRef
			want int
		}{{orgItem, orgItem.ProfileRef, c.org}, {teamItem, teamItem.ProfileRef, c.team}, {anaItem, anaItem.ProfileRef, c.mine}} {
			where := c.who + " em " + string(l.ref.Level)
			_, get := e.Get(ctx, c.user, l.ref)
			_, item := e.Item(ctx, c.user, l.item.ID, 0)
			_, versions := e.Versions(ctx, c.user, l.item.ID)
			for what, err := range map[string]error{"ver": get, "abrir": item, "histórico": versions} {
				if (err == nil) != (l.want >= reads) {
					t.Errorf("%s, %s: %v", where, what, err)
				}
			}
			req := skill(l.item.Name, "v1")
			req.Version = 1
			_, update := e.UpdateSkill(ctx, c.user, l.item.ID, req)
			_, state := e.SetState(ctx, c.user, l.item.ID, true, false)
			_, restore := e.Restore(ctx, c.user, l.item.ID, 1)
			_, imported := e.Import(ctx, c.user, l.ref, nil)
			for what, err := range map[string]error{"editar": update, "ligar": state, "voltar": restore, "instruções": e.SaveInstructions(ctx, c.user, l.ref, "", 0)} {
				if (err == nil) != (l.want == edits) {
					t.Errorf("%s, %s: %v", where, what, err)
				}
			}
			if errors.Is(imported, cp.ErrInvalidInput) != (l.want == edits) {
				t.Errorf("%s, importar: %v", where, imported)
			}
			if l.want < edits {
				if err := e.Delete(ctx, c.user, l.item.ID); err == nil {
					t.Errorf("%s apagou", where)
				}
				if _, err := e.CreateSkill(ctx, c.user, l.ref, skill("nova", "x")); err == nil {
					t.Errorf("%s criou", where)
				}
			}
			// Quem não vê não fica sabendo que existe.
			if l.want == no && !errors.Is(item, cp.ErrNotFound) {
				t.Errorf("%s: %v revela que o item existe", where, item)
			}
		}
	}
	if _, err := e.Get(ctx, e.Admin, profiles.RefOf(e.Admin, "nao-existe")); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe: %v", err)
	}
	// Rebaixada, a pessoa ainda vê e apaga o que é dela.
	ana := e.Ana
	ana.Role = cp.RoleAuditor
	if _, err := e.Item(ctx, ana, anaItem.ID, 0); err != nil || e.Delete(ctx, ana, anaItem.ID) != nil {
		t.Errorf("rebaixada: %v", err)
	}
}

func TestToken(t *testing.T) {
	e := setup(t, nil)
	teamItem, mine := e.create(t, e.lead, "time", "b"), e.create(t, e.Ana, "me", "c")
	ana := e.Ana
	ana.Token = &cp.TokenUse{ID: "t", Scopes: []cp.Scope{cp.ProfileRead, cp.ProfileWrite}}
	if _, err := e.Item(ctx, ana, mine.ID, 0); err != nil {
		t.Errorf("o próprio: %v", err)
	}
	for _, level := range []string{"organization", "time"} {
		if _, err := e.Get(ctx, ana, profiles.RefOf(ana, level)); !errors.Is(err, cp.ErrTokenForbidden) {
			t.Errorf("%s: %v", level, err)
		}
	}
	if _, err := e.Item(ctx, ana, teamItem.ID, 0); !errors.Is(err, cp.ErrTokenForbidden) {
		t.Errorf("skill do time: %v", err)
	}
	ana.Token.Scopes = []cp.Scope{cp.ProfileRead}
	if _, err := e.CreateSkill(ctx, ana, profiles.RefOf(ana, "me"), skill("x", "x")); !errors.Is(err, cp.ErrTokenForbidden) {
		t.Errorf("só leitura: %v", err)
	}
}

func TestVersoesEAuditoria(t *testing.T) {
	e := setup(t, nil)
	i := e.create(t, e.lead, "time", "deploy")
	first := i.Hash
	if got := e.lastAudit(t); got.Action != "profile.create" || got.Target != i.ID || !strings.Contains(got.Detail, first) || !strings.Contains(got.Detail, "team=time, skill deploy, versão 1") {
		t.Errorf("auditoria: %+v", got)
	}
	req := skill("publicar", "conteúdo-secreto")
	req.Version = 1
	i, err := e.UpdateSkill(ctx, e.lead, i.ID, req)
	if err != nil || i.Version != 2 || i.Name != "publicar" || i.Hash == first {
		t.Fatalf("%+v %v", i, err)
	}
	if got := e.lastAudit(t); got.Action != "profile.update" || strings.Contains(got.Detail, "secreto") {
		t.Errorf("auditoria: %+v", got)
	}
	if _, err := e.UpdateSkill(ctx, e.lead, i.ID, req); !errors.Is(err, cp.ErrProfileStale) {
		t.Errorf("outra pessoa salvou antes: %v", err)
	}
	req.Version = 2
	if same, err := e.UpdateSkill(ctx, e.lead, i.ID, req); err != nil || same.Version != 2 {
		t.Errorf("sem mudança não há versão nova: %+v %v", same, err)
	}
	i, err = e.Restore(ctx, e.lead, i.ID, 1)
	if err != nil || i.Version != 3 || i.Hash != first || i.Name != "deploy" || e.lastAudit(t).Action != "profile.restore" {
		t.Errorf("voltar: %+v %v", i, err)
	}
	if list, err := e.Versions(ctx, e.Ana, i.ID); err != nil || len(list) != 3 || list[0].AuthorID != e.lead.ID {
		t.Errorf("histórico: %+v %v", list, err)
	}
	if _, err := e.Restore(ctx, e.lead, i.ID, 9); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("versão que não existe: %v", err)
	}
	if _, err := e.CreateSkill(ctx, e.lead, i.ProfileRef, skill("deploy", "x")); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "deploy") {
		t.Errorf("nome repetido: %v", err)
	}
	if got, err := e.SetState(ctx, e.lead, i.ID, false, true); err != nil || got.Enabled || !got.Required || e.lastAudit(t).Action != "profile.state" {
		t.Errorf("desligar: %+v %v", got, err)
	}
	if err := e.Delete(ctx, e.lead, i.ID); err != nil || e.lastAudit(t).Action != "profile.delete" {
		t.Error(err)
	}
	e.create(t, e.Ana, "me", "minha")
	if got := e.lastAudit(t); got.Action != "profile.personal_create" {
		t.Errorf("a pessoal tem ação própria: %+v", got)
	}
}

func TestInstrucoes(t *testing.T) {
	e := setup(t, nil)
	mine := profiles.RefOf(e.Ana, "me")
	e.write(t, e.Ana, "me", " Prefira testes de tabela.\r\n")
	p, err := e.Get(ctx, e.Ana, mine)
	if err != nil || p.Instructions == nil || p.Instructions.Files[cp.InstructionsFile] != "Prefira testes de tabela." || !p.CanEdit || p.Size == 0 {
		t.Fatalf("%+v %v", p, err)
	}
	id := p.Instructions.ID
	for name, err := range map[string]error{
		"sem ver a versão": e.SaveInstructions(ctx, e.Ana, mine, "x", 0),
		"longa":            e.SaveInstructions(ctx, e.Ana, mine, strings.Repeat("a", 16001), 1),
		"com credencial":   e.SaveInstructions(ctx, e.Ana, mine, "AKIA"+strings.Repeat("A", 16), 1),
		"invisível":        e.SaveInstructions(ctx, e.Ana, mine, "a\u200bb", 1),
	} {
		if err == nil {
			t.Error(name)
		}
	}
	if err := e.SaveInstructions(ctx, e.Ana, mine, "Outra", 1); err != nil {
		t.Fatal(err)
	}
	if i, err := e.Restore(ctx, e.Ana, id, 1); err != nil || i.Version != 3 || i.Files[cp.InstructionsFile] != "Prefira testes de tabela." {
		t.Errorf("voltar: %+v %v", i, err)
	}
	// As instruções não são uma skill.
	_, update := e.UpdateSkill(ctx, e.Ana, id, skill("x", "x"))
	_, state := e.SetState(ctx, e.Ana, id, false, false)
	if !errors.Is(update, cp.ErrNotFound) || !errors.Is(state, cp.ErrNotFound) {
		t.Errorf("%v %v", update, state)
	}
	if err := e.SaveInstructions(ctx, e.Ana, mine, " ", 3); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.Get(ctx, e.Ana, mine); p.Instructions != nil {
		t.Error("vazias, são apagadas")
	}
}

// lostRace finge que outra aba gravou entre a conferência e a gravação.
type lostRace struct{ profiles.Store }

func (lostRace) SaveProfileItem(context.Context, cp.ProfileItem, cp.ProfilePolicy) error {
	return cp.ErrConflict
}

func TestInstrucoesEmDuasAbas(t *testing.T) {
	e := setup(t, nil)
	e.on(lostRace{e.Store}, nil)
	if err := e.SaveInstructions(ctx, e.Ana, profiles.RefOf(e.Ana, "me"), "Texto", 0); !errors.Is(err, cp.ErrProfileStale) {
		t.Errorf("%v", err)
	}
	if _, err := e.CreateSkill(ctx, e.Ana, profiles.RefOf(e.Ana, "me"), skill("deploy", "x")); err == nil || !strings.Contains(err.Error(), "uma skill chamada deploy") {
		t.Errorf("%v", err)
	}
}

func TestDispensar(t *testing.T) {
	e := setup(t, nil)
	i, mine := e.create(t, e.lead, "time", "deploy"), e.create(t, e.Ana, "me", "minha")
	if err := e.Dismiss(ctx, e.Ana, i.ID, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.Get(ctx, e.Ana, i.ProfileRef); !slices.Equal(p.Dismissed, []string{i.ID}) {
		t.Errorf("%+v", p.Dismissed)
	}
	if p, _ := e.Get(ctx, e.lead, i.ProfileRef); len(p.Dismissed) != 0 {
		t.Error("a dispensa é só de quem dispensou")
	}
	if _, err := e.SetState(ctx, e.lead, i.ID, true, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Dismiss(ctx, e.Ana, i.ID, true); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("obrigatória: %v", err)
	}
	if err := e.Dismiss(ctx, e.Bia, i.ID, true); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de um time que não é dela: %v", err)
	}
	_, required := e.SetState(ctx, e.Ana, mine.ID, true, true)
	if err := e.Dismiss(ctx, e.Ana, mine.ID, true); !errors.Is(err, cp.ErrInvalidInput) || !errors.Is(required, cp.ErrInvalidInput) {
		t.Errorf("pessoal: %v %v", err, required)
	}
}

func TestRegras(t *testing.T) {
	e := setup(t, nil)
	policy := cp.DefaultProfilePolicy
	policy.Commands = true
	if err := e.SetPolicy(ctx, e.lead, policy); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("maintainer mudando a organização: %v", err)
	}
	if err := e.SetPolicy(ctx, e.Admin, policy); err != nil || e.lastAudit(t).Action != "profile.policy" {
		t.Fatal(err)
	}
	for _, bad := range []func(*cp.ProfilePolicy){
		func(p *cp.ProfilePolicy) { p.MaxFileKB = 1 }, func(p *cp.ProfilePolicy) { p.MaxFiles = 0 },
		func(p *cp.ProfilePolicy) { p.MaxSkills = 101 }, func(p *cp.ProfilePolicy) { p.MaxLevelKB = 4097 },
	} {
		p := policy
		bad(&p)
		if err := e.SetPolicy(ctx, e.Admin, p); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v: %v", p, err)
		}
	}
	run := skill("roda", "!`make`")
	i, err := e.CreateSkill(ctx, e.lead, profiles.RefOf(e.lead, "time"), run)
	if err != nil || !i.Commands {
		t.Fatalf("%+v %v", i, err)
	}
	// O time fecha o que a organização abriu; só quem administra decide.
	closed := cp.TeamProfilePolicy{}
	if err := e.SetTeamPolicy(ctx, e.lead, "time", closed); err == nil {
		t.Error("o maintainer não muda as regras do time")
	}
	if err := e.SetTeamPolicy(ctx, e.Admin, "time", closed); err != nil {
		t.Fatal(err)
	}
	if got, err := e.TeamPolicy(ctx, e.Ana, "time"); err != nil || got != closed {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := e.TeamPolicy(ctx, e.Bia, "time"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de fora: %v", err)
	}
	if _, err := e.CreateSkill(ctx, e.lead, i.ProfileRef, skill("outra", "!`make`")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("com o time fechado: %v", err)
	}
	mine := e.create(t, e.Ana, "me", "minha")
	p, err := e.Preview(ctx, e.Ana, "time", "linux-claude")
	if err != nil || len(p.Skills) != 2 || p.Skills[0].State != profiles.Blocked || p.Skills[1].State != profiles.Blocked {
		t.Errorf("no time: %+v %v", p.Skills, err)
	}
	if p, err := e.Preview(ctx, e.Ana, "", "linux-claude"); err != nil || len(p.Skills) != 1 || p.Skills[0].ID != mine.ID || p.Skills[0].State != profiles.Active {
		t.Errorf("pessoal: %+v %v", p.Skills, err)
	}
	policy.PersonalSkills, policy.MaxSkills = false, 1
	if err := e.SetPolicy(ctx, e.Admin, policy); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Policy(ctx); got != policy {
		t.Errorf("%+v", got)
	}
	if _, err := e.CreateSkill(ctx, e.Ana, mine.ProfileRef, skill("mais", "x")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("pessoais fechadas: %v", err)
	}
	e.create(t, e.Admin, "organization", "uma")
	if _, err := e.CreateSkill(ctx, e.Admin, profiles.RefOf(e.Admin, "organization"), skill("duas", "x")); !errors.Is(err, cp.ErrProfileFull) {
		t.Errorf("além do limite: %v", err)
	}
}

func TestImportar(t *testing.T) {
	e := setup(t, nil)
	mine := profiles.RefOf(e.Ana, "me")
	pack := func(name, text string) []byte {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, _ := w.Create(name)
		_, _ = f.Write([]byte(text))
		_ = w.Close()
		return buf.Bytes()
	}
	want := skill("deploy", "x").Files["SKILL.md"]
	files, err := e.Import(ctx, e.Ana, mine, pack("deploy/SKILL.md", want))
	if err != nil || files["SKILL.md"] != want {
		t.Fatalf("%v %v", files, err)
	}
	if p, _ := e.Get(ctx, e.Ana, mine); len(p.Skills) != 0 {
		t.Error("importar só lê: quem salva é a pessoa, depois de rever")
	}
	if _, err := e.Import(ctx, e.Ana, mine, pack("SKILL.md", "sem cabeçalho")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("fora do formato: %v", err)
	}
}

func TestSegredoDaPessoa(t *testing.T) {
	e := setup(t, cptest.Secrets{Vars: map[string]string{"API_KEY": "valor-bem-secreto"}})
	if _, err := e.CreateSkill(ctx, e.lead, profiles.RefOf(e.lead, "time"), skill("x", "use valor-bem-secreto")); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "API_KEY") || strings.Contains(err.Error(), "valor-bem") {
		t.Errorf("%v", err)
	}
}

// Sem perfil, o agente recebe byte a byte o texto de antes.
func TestTextoIgualSemPerfil(t *testing.T) {
	e := setup(t, nil)
	sb := e.sandbox(t, "")
	before := e.Prov.Specs[0].Env["AGENTD_CONTEXT"]
	p, err := e.Preview(ctx, e.Ana, "", "linux-claude")
	if err != nil || p.Context != before || before == "" {
		t.Errorf("%q\n%q %v", p.Context, before, err)
	}
	bundle, err := e.ForSandbox(ctx, sb.ID)
	if err != nil || bundle.Instructions != "" || len(bundle.Skills) != 0 {
		t.Errorf("%+v %v", bundle, err)
	}
	e.write(t, e.Admin, "organization", "Escreva em pt-BR.")
	p, _ = e.Preview(ctx, e.Ana, "", "")
	org, mine, bp := strings.Index(p.Context, "Siga o guia da empresa."), strings.Index(p.Context, "Escreva em pt-BR."), strings.LastIndex(p.Context, "Use pt-BR.")
	if org != 0 || mine < org || bp < mine {
		t.Errorf("ordem %d %d %d em:\n%s", org, mine, bp, p.Context)
	}
	if _, err := e.Preview(ctx, e.Bia, "time", ""); err == nil {
		t.Error("prévia num time que não é dela")
	}
	if _, err := e.Preview(ctx, e.Ana, "", "nao-existe"); err == nil {
		t.Error("blueprint que não existe")
	}
}

func names(p protocol.Profile) string {
	out := []string{}
	for _, s := range p.Skills {
		out = append(out, s.Name)
	}
	return strings.Join(out, " ")
}

func TestEntrega(t *testing.T) {
	e := setup(t, nil)
	e.create(t, e.Admin, "organization", "org")
	team := e.create(t, e.lead, "time", "do-time")
	e.create(t, e.Ana, "me", "da-ana")
	e.create(t, e.Bia, "me", "da-bia")
	e.create(t, e.lead, "me", "do-leo")
	ofTeam, personal := e.sandbox(t, "time"), e.sandbox(t, "")

	// Cada sandbox recebe só o do dono e do time dela, inclusive o que o
	// maintainer tem de pessoal, que não vaza para o time.
	b, err := e.ForSandbox(ctx, ofTeam.ID)
	if err != nil || names(b) != "org do-time da-ana" || b.Check() != nil {
		t.Fatalf("no time: %s %v", names(b), err)
	}
	if b, _ := e.ForSandbox(ctx, personal.ID); names(b) != "org da-ana" {
		t.Errorf("pessoal: %s", names(b))
	}
	v, err := e.SandboxStatus(ctx, e.Ana, ofTeam.ID)
	if err != nil || v.Applied || !v.Outdated || v.AppliedAt != nil {
		t.Errorf("antes de confirmar: %+v %v", v, err)
	}
	if err := e.Applied(ctx, ofTeam.ID, protocol.ProfileResult{Hash: "outro"}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("hash que ela não buscou: %v", err)
	}
	if err := e.Applied(ctx, ofTeam.ID, protocol.ProfileResult{Hash: b.Hash}); err != nil {
		t.Fatal(err)
	}
	if got := e.lastAudit(t); got.Action != "sandbox.profile" || !strings.Contains(got.Detail, "organização: 1, time: 1, pessoa: 1, sha256="+b.Hash) || strings.Contains(got.Detail, "da-ana") {
		t.Errorf("auditoria: %+v", got)
	}
	v, _ = e.SandboxStatus(ctx, e.Ana, ofTeam.ID)
	if !v.Applied || v.Outdated || v.Hash != b.Hash || len(v.Layers) != 3 || v.Layers[1].Version != 1 || v.AppliedAt == nil {
		t.Errorf("aplicado: %+v", v)
	}
	for who, user := range map[string]cp.User{"admin": e.Admin, "maintainer": e.lead, "de fora": e.Bia} {
		if _, err := e.SandboxStatus(ctx, user, ofTeam.ID); err == nil {
			t.Errorf("%s viu as skills pessoais da Ana", who)
		}
		if _, err := e.Apply(ctx, user, ofTeam.ID); err == nil {
			t.Errorf("%s aplicou na sandbox da Ana", who)
		}
	}

	// Mudou: a sandbox avisa e só recebe quando a pessoa pede.
	req := skill("do-time", "v2")
	req.Version = 1
	if _, err := e.UpdateSkill(ctx, e.lead, team.ID, req); err != nil {
		t.Fatal(err)
	}
	if v, _ = e.SandboxStatus(ctx, e.Ana, ofTeam.ID); !v.Outdated || v.Layers[1].Version != 1 {
		t.Errorf("com versão nova: %+v", v)
	}
	if v, err = e.Apply(ctx, e.Ana, ofTeam.ID); err != nil || v.Outdated || v.Layers[1].Version != 2 {
		t.Errorf("depois de aplicar: %+v %v", v, err)
	}
	e.relay.err = errors.New("caiu")
	if _, err := e.Apply(ctx, e.Ana, ofTeam.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("Relay fora: %v", err)
	}
	e.Refresh(ctx, ofTeam.ID) // não interrompe quem chamou

	// Quem sai do time deixa de receber o dele, mesmo na sandbox do time.
	if err := e.Store.RemoveMember(ctx, "time", e.Ana.ID); err != nil {
		t.Fatal(err)
	}
	if b, err := e.ForSandbox(ctx, ofTeam.ID); err != nil || names(b) != "org da-ana" {
		t.Errorf("fora do time: %s %v", names(b), err)
	}
}

// mcpServers são os servidores que toda sandbox recebe.
type mcpServers struct {
	list []cp.MCPServer
	out  []string // os que a rede não alcança
	err  error
}

func (m *mcpServers) ForSandbox(context.Context, cp.Sandbox, cp.User) ([]cp.MCPServer, error) {
	return m.list, m.err
}

func (m *mcpServers) Unreachable(context.Context, cp.NetworkTarget, []cp.MCPServer) ([]string, error) {
	return m.out, m.err
}

// Um servidor que entra ou sai muda o que a sandbox tem, embora o texto e as skills não mudem.
func TestEntregaDosServidoresMCP(t *testing.T) {
	e := setup(t, nil)
	servers := &mcpServers{}
	e.MCP = servers
	sb := e.sandbox(t, "")
	apply := func() protocol.Profile {
		t.Helper()
		b, err := e.ForSandbox(ctx, sb.ID)
		if err != nil || b.Check() != nil {
			t.Fatal(err, b.Check())
		}
		if err := e.Applied(ctx, sb.ID, protocol.ProfileResult{Hash: b.Hash, MCP: true}); err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := apply()
	servers.list = []cp.MCPServer{{ID: "mcp-1", ProfileRef: cp.ProfileRef{Level: cp.ProfileOrg}, Name: "docs", Description: "Busca.", URL: "https://mcp.example.com/v1"}}
	if v, err := e.SandboxStatus(ctx, e.Ana, sb.ID); err != nil || !v.Outdated {
		t.Errorf("com um servidor novo: %+v %v", v, err)
	}
	after := apply()
	if after.Hash != before.Hash || !slices.Equal(after.MCPServers, []protocol.MCPServer{{ID: "mcp-1", Name: "docs"}}) {
		t.Errorf("o hash é só do que o agentd confere: %+v", after)
	}
	if got := e.lastAudit(t); got.Action != "sandbox.profile" || !strings.Contains(got.Detail, "organização: 1") {
		t.Errorf("auditoria: %+v", got)
	}
	if v, _ := e.SandboxStatus(ctx, e.Ana, sb.ID); v.Outdated || len(v.Layers) != 1 || v.Layers[0].Kind != cp.ProfileMCP {
		t.Errorf("aplicado: %+v", v)
	}
	if c, err := e.Preview(ctx, e.Ana, "", ""); err != nil || len(c.MCPServers) != 1 || c.MCPServers[0].Description != "Busca." {
		t.Errorf("prévia: %+v %v", c, err)
	}
	servers.err = errors.New("banco fora")
	if _, err := e.ForSandbox(ctx, sb.ID); err == nil {
		t.Error("sem saber os servidores, a sandbox tenta de novo em vez de ficar sem eles")
	}
}

// A revisão é de todos: o que a pessoa tem de pessoal, ou dispensou, não muda nela.
func TestRevisorNaoRecebeOPessoal(t *testing.T) {
	e := setup(t, nil)
	e.create(t, e.Admin, "organization", "org")
	e.create(t, e.lead, "time", "do-time")
	e.create(t, e.Ana, "me", "da-ana")
	sb, err := e.Svc.StartReviewer(ctx, e.Ana, cp.ReviewerRequest{ReviewID: "rev-1", Title: "R", Blueprint: "linux-claude", TeamID: "time"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	if b, err := e.ForSandbox(ctx, sb.ID); err != nil || names(b) != "org do-time" {
		t.Errorf("%q %v", names(b), err)
	}
}

func TestEntregaRecusada(t *testing.T) {
	e := setup(t, nil)
	sb := e.sandbox(t, "")
	if err := e.Applied(ctx, sb.ID, protocol.ProfileResult{Hash: "x"}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("confirmou sem buscar: %v", err)
	}
	if err := e.Applied(ctx, sb.ID, protocol.ProfileResult{Error: strings.Repeat("a", protocol.MaxProfileError+1)}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("motivo longo: %v", err)
	}
	for range 2 {
		if err := e.Applied(ctx, sb.ID, protocol.ProfileResult{Error: "o Relay\nnão respondeu"}); err != nil {
			t.Fatal(err)
		}
	}
	failed := 0
	page, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	for _, a := range page {
		if a.Action == "sandbox.profile_failed" && a.Detail == "o Relay não respondeu" {
			failed++
		}
	}
	v, _ := e.SandboxStatus(ctx, e.Ana, sb.ID)
	if failed != 1 || v.Applied || v.Error != "o Relay não respondeu" {
		t.Errorf("a mesma falha entra uma vez: %d, %+v", failed, v)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
	_, bundle := e.ForSandbox(ctx, sb.ID)
	_, apply := e.Apply(ctx, e.Ana, sb.ID)
	for what, err := range map[string]error{"buscar": bundle, "aplicar": apply, "confirmar": e.Applied(ctx, sb.ID, protocol.ProfileResult{})} {
		if !errors.Is(err, cp.ErrConflict) {
			t.Errorf("suspensa, %s: %v", what, err)
		}
	}
	_, status := e.SandboxStatus(ctx, e.Ana, "nao-existe")
	if _, err := e.ForSandbox(ctx, "nao-existe"); !errors.Is(err, cp.ErrNotFound) || !errors.Is(status, cp.ErrNotFound) {
		t.Errorf("%v %v", err, status)
	}
	other := e.sandbox(t, "")
	if err := e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ForSandbox(ctx, other.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("dona bloqueada: %v", err)
	}
	service := profiles.New(e.Store, e.Svc, e.Blueprints.Library, nil, cptest.QuietLog())
	service.Refresh(ctx, other.ID)
}

// O agente alcança a rota: trocar o motivo a cada chamada não enche a auditoria.
func TestFalhasNaAuditoria(t *testing.T) {
	e := setup(t, nil)
	sb := e.sandbox(t, "")
	b, err := e.ForSandbox(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_ = e.Applied(ctx, sb.ID, protocol.ProfileResult{Error: fmt.Sprint("motivo ", i)})
			_ = e.Applied(ctx, sb.ID, protocol.ProfileResult{Hash: b.Hash})
		})
	}
	wg.Wait()
	if err := e.Applied(ctx, sb.ID, protocol.ProfileResult{Error: "o de agora"}); err != nil {
		t.Fatal(err)
	}
	failures := func() (n int) {
		page, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
		for _, a := range page {
			if a.Action == "sandbox.profile_failed" {
				n++
			}
		}
		return n
	}
	if v, _ := e.SandboxStatus(ctx, e.Ana, sb.ID); failures() != 1 || v.Error != "o de agora" {
		t.Errorf("%d registros; no painel: %q", failures(), v.Error)
	}
	// Uma hora depois, uma falha nova volta a aparecer.
	record, _ := e.Store.SandboxProfile(ctx, sb.ID)
	record.FailureAuditedAt = record.FailureAuditedAt.Add(-time.Hour)
	if err := errors.Join(e.Store.SetSandboxProfile(ctx, record), e.Applied(ctx, sb.ID, protocol.ProfileResult{Error: "outro"})); err != nil || failures() != 2 {
		t.Errorf("%d registros, %v", failures(), err)
	}
}

// O motivo vem da sandbox e pode citar uma skill pessoal: o registro só leva o status.
func TestRegistroSemOTextoDaSandbox(t *testing.T) {
	e := setup(t, nil)
	var out bytes.Buffer
	service := profiles.New(e.Store, e.Svc, e.Blueprints.Library, e.relay, slog.New(slog.NewTextHandler(&out, nil)))
	e.relay.err = &relayclient.StatusError{Status: 502, Message: "skill da-ana: sem espaço"}
	service.Refresh(ctx, "sbx-1")
	if got := out.String(); !strings.Contains(got, "status=502") || strings.Contains(got, "da-ana") {
		t.Error(got)
	}
}

// Uma falha do banco em qualquer passo chega a quem chamou.
func TestFalhasDoBanco(t *testing.T) {
	e := setup(t, nil)
	i, sb := e.create(t, e.lead, "time", "deploy"), e.sandbox(t, "time")
	e.write(t, e.lead, "time", "Texto")
	p, _ := e.Get(ctx, e.lead, i.ProfileRef)
	bundle, _ := e.ForSandbox(ctx, sb.ID)
	db := storetest.NewFaulty(e.Store)
	e.on(db, nil)
	ref, req := i.ProfileRef, skill("deploy", "outro")
	req.Version = 1
	ops := map[string]func() error{
		"Get":              func() error { _, err := e.Get(ctx, e.lead, ref); return err },
		"Item":             func() error { _, err := e.Item(ctx, e.lead, i.ID, 0); return err },
		"Versions":         func() error { _, err := e.Versions(ctx, e.lead, i.ID); return err },
		"SaveInstructions": func() error { return e.SaveInstructions(ctx, e.lead, ref, "novo", 1) },
		"CreateSkill":      func() error { _, err := e.CreateSkill(ctx, e.lead, ref, skill("nova", "x")); return err },
		"UpdateSkill":      func() error { _, err := e.UpdateSkill(ctx, e.lead, i.ID, req); return err },
		"Restore":          func() error { _, err := e.Restore(ctx, e.lead, p.Instructions.ID, 1); return err },
		"SetState":         func() error { _, err := e.SetState(ctx, e.lead, i.ID, true, true); return err },
		"Delete":           func() error { return e.Delete(ctx, e.lead, i.ID) },
		"Dismiss":          func() error { return e.Dismiss(ctx, e.Ana, i.ID, true) },
		"Import":           func() error { _, err := e.Import(ctx, e.lead, ref, nil); return err },
		"SetPolicy":        func() error { return e.SetPolicy(ctx, e.Admin, cp.DefaultProfilePolicy) },
		"SetTeamPolicy":    func() error { return e.SetTeamPolicy(ctx, e.Admin, "time", cp.DefaultTeamProfilePolicy) },
		"Preview":          func() error { _, err := e.Preview(ctx, e.Ana, "time", ""); return err },
		"ForSandbox":       func() error { _, err := e.ForSandbox(ctx, sb.ID); return err },
		"Applied":          func() error { return e.Applied(ctx, sb.ID, protocol.ProfileResult{Hash: bundle.Hash}) },
		"SandboxStatus":    func() error { _, err := e.SandboxStatus(ctx, e.Ana, sb.ID); return err },
	}
	broken := []struct {
		method string
		ops    string
	}{
		{"ProfilePolicy", "Get SaveInstructions CreateSkill Import Preview ForSandbox"},
		{"TeamProfilePolicy", "Get Restore CreateSkill UpdateSkill"},
		{"ListProfileItems", "Get SaveInstructions Preview ForSandbox SandboxStatus"},
		{"DismissedProfileItems", "Get Preview"},
		{"GetProfileItem", "Item Versions UpdateSkill Restore SetState Delete Dismiss"},
		{"ProfileVersions", "Versions"},
		{"SaveProfileItem", "SaveInstructions CreateSkill UpdateSkill"},
		{"SetProfileItemState", "SetState"},
		{"DeleteProfileItem", "Delete"},
		{"DismissProfileItem", "Dismiss"},
		{"SetProfilePolicy", "SetPolicy"},
		{"SetTeamProfilePolicy", "SetTeamPolicy"},
		{"GetTeam", "Preview"},
		{"SandboxProfile", "ForSandbox Applied SandboxStatus"},
		{"SetSandboxProfile", "ForSandbox Applied"},
	}
	for _, b := range broken {
		for _, op := range strings.Fields(b.ops) {
			db.Fail(b.method)
			if err := ops[op](); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s com %s quebrado: %v", op, b.method, err)
			}
			db.Fail()
		}
	}
}

func TestPlaybooksDoPerfil(t *testing.T) {
	e := setup(t, nil)
	team := cp.ProfileRef{Level: cp.ProfileTeam, TeamID: "time"}
	mine := profiles.RefOf(e.Ana, profiles.Mine)
	p := cp.Playbook{Name: "Revisar", Text: "Revise."}
	if _, err := e.CreatePlaybook(ctx, e.Ana, team, p); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("membro não edita o do time: %v", err)
	}
	ofTeam, err := e.CreatePlaybook(ctx, e.lead, team, p)
	if err != nil {
		t.Fatal(err)
	}
	own, err := e.CreatePlaybook(ctx, e.Ana, mine, p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.CreateSkill(ctx, e.Ana, mine, skill("deploy", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.UpdatePlaybook(ctx, e.Ana, s.ID, profiles.PlaybookRequest{Version: 1, Playbook: p}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("uma skill não é um playbook: %v", err)
	}
	if _, err := e.PlaybookUses(ctx, e.Ana, s.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("nem tem usos: %v", err)
	}
	p.Text = "Revise de novo."
	if got, err := e.UpdatePlaybook(ctx, e.Ana, own.ID, profiles.PlaybookRequest{Version: 1, Playbook: p}); err != nil || got.Version != 2 {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := e.Restore(ctx, e.Ana, own.ID, 1); err != nil || got.Version != 3 {
		t.Errorf("volta à primeira: %+v %v", got, err)
	}
	if got, err := e.Playbook(ctx, e.Ana, own.ID, 0, ""); err != nil || got.Text != "Revise." {
		t.Errorf("%+v %v", got, err)
	}

	// Um playbook não vai para a sandbox: só vale quando alguém o escolhe.
	sb := cptest.RunningSandbox(t, e.Env)
	sent, err := e.ForSandbox(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%+v", sent); strings.Contains(got, "Revise") || !strings.Contains(got, "deploy") {
		t.Errorf("perfil da sandbox: %s", got)
	}

	// O time proíbe os pessoais, e só nele.
	if err := e.SetTeamPolicy(ctx, e.Admin, "time", cp.TeamProfilePolicy{PersonalSkills: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Render(ctx, e.Ana, own.ID, profiles.RenderRequest{TeamID: "time"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("pessoal no time: %v", err)
	}
	if got, err := e.Render(ctx, e.Ana, own.ID, profiles.RenderRequest{}); err != nil || got != "Revise." {
		t.Errorf("fora do time: %q %v", got, err)
	}
	if got, err := e.Render(ctx, e.Ana, ofTeam.ID, profiles.RenderRequest{TeamID: "time"}); err != nil || got == "" {
		t.Errorf("o do time, nele: %q %v", got, err)
	}
	// O texto dele apareceria a quem vê a sandbox ou o gatilho e não é do time.
	for _, other := range []string{"", "outro"} {
		if _, err := e.Playbook(ctx, e.Ana, ofTeam.ID, 0, other); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("o do time, em %q: %v", other, err)
		}
	}
	list, err := e.Playbooks(ctx, e.Ana)
	if err != nil || len(list) != 2 {
		t.Errorf("os que a Ana pode usar: %+v %v", list, err)
	}
}

func TestPlaybooksComOBancoForaDoAr(t *testing.T) {
	e := setup(t, nil)
	p := cp.Playbook{Name: "Revisar", Text: "Revise."}
	own, err := e.CreatePlaybook(ctx, e.Ana, profiles.RefOf(e.Ana, profiles.Mine), p)
	if err != nil {
		t.Fatal(err)
	}
	db := storetest.NewFaulty(e.Store)
	e.on(db, nil)
	for _, c := range []struct {
		method string
		op     func() error
	}{
		{"ProfilePolicy", func() error { _, err := e.Playbooks(ctx, e.Ana); return err }},
		{"ListProfileItems", func() error { _, err := e.Playbooks(ctx, e.Ana); return err }},
		{"ProfilePolicy", func() error { _, err := e.Playbook(ctx, e.Ana, own.ID, 0, ""); return err }},
		{"ProfilePolicy", func() error {
			_, err := e.UpdatePlaybook(ctx, e.Ana, own.ID, profiles.PlaybookRequest{Version: 1, Playbook: p})
			return err
		}},
		{"GetProfileItem", func() error { _, err := e.PlaybookUses(ctx, e.Ana, own.ID); return err }},
		{"PlaybookTriggers", func() error { _, err := e.PlaybookUses(ctx, e.Ana, own.ID); return err }},
	} {
		db.Fail(c.method)
		if err := c.op(); err == nil || errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", c.method, err)
		}
	}
	db.Fail("CountPlaybookUse")
	e.CountUse(ctx, own.ID) // só registra
	db.Fail()
	e.CountUse(ctx, own.ID)
	if got, _ := e.Store.GetProfileItem(ctx, own.ID, 0); got.Uses != 1 {
		t.Errorf("usos: %d", got.Uses)
	}
}

func TestExemplosDePlaybook(t *testing.T) {
	list, err := profiles.Examples()
	if err != nil || len(list) != 4 {
		t.Fatalf("%d %v", len(list), err)
	}
	for _, p := range list {
		if p.Description == "" || p.RepoURL != "" || p.Agent != "" || p.Blueprint != "" {
			t.Errorf("exemplo que não é genérico: %+v", p)
		}
	}
}

// O agentd de antes dos servidores MCP aplica o resto e não os leva: a tela não pode dizer que
// eles estão em vigor.
func TestSandboxAnteriorAosServidoresMCP(t *testing.T) {
	e := setup(t, nil)
	servers := &mcpServers{list: []cp.MCPServer{{ID: "mcp-1", ProfileRef: cp.ProfileRef{Level: cp.ProfileOrg}, Name: "docs"}}, out: []string{"mcp-1"}}
	e.MCP = servers
	sb := e.sandbox(t, "")
	status := func(mcp bool) profiles.SandboxView {
		t.Helper()
		b, err := e.ForSandbox(ctx, sb.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Applied(ctx, sb.ID, protocol.ProfileResult{Hash: b.Hash, MCP: mcp}); err != nil {
			t.Fatal(err)
		}
		v, err := e.SandboxStatus(ctx, e.Ana, sb.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := status(false); !v.NoMCP || len(v.Layers) != 0 || v.Outdated {
		t.Errorf("o de antes: %+v", v)
	}
	if v := status(true); v.NoMCP || len(v.Layers) != 1 || v.Outdated {
		t.Errorf("o de agora: %+v", v)
	}
	servers.list = nil
	if v := status(false); v.NoMCP {
		t.Errorf("sem nenhum, não há o que dizer: %+v", v)
	}
	servers.list = []cp.MCPServer{{ID: "mcp-1", ProfileRef: cp.ProfileRef{Level: cp.ProfileOrg}, Name: "docs"}, {ID: "mcp-2", ProfileRef: cp.ProfileRef{Level: cp.ProfileOrg}, Name: "livre"}}
	p, err := e.Preview(ctx, e.Ana, "", "")
	if err != nil || len(p.MCPServers) != 2 || p.MCPServers[0].Blocked != "network" || p.MCPServers[1].Blocked != "" {
		t.Errorf("a prévia diz o que a rede bloqueia: %+v %v", p.MCPServers, err)
	}
}
