package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func TestResumoDeUmTrabalho(t *testing.T) {
	e := cptest.Setup(t, nil, cptest.Secrets{Vars: map[string]string{"TOKEN_X": "valor-bem-secreto", "CURTA": "abc"}})
	for name, c := range map[string]struct{ text, want, say string }{
		"com linhas e acentos": {"  Feito:\r\n- validação\n\n\tFalta: \"testes\" \n", "Feito:\n- validação\n\n\tFalta: \"testes\"", ""},
		"no limite":            {strings.Repeat("ç", cp.MaxHandoffSummary), strings.Repeat("ç", cp.MaxHandoffSummary), ""},
		"valor curto demais":   {"abc", "abc", ""},
		"vazio":                {" \n ", "", "escreva o resumo"},
		"longo":                {strings.Repeat("a", cp.MaxHandoffSummary+1), "", "4000 caracteres"},
		"só de emojis":         {strings.Repeat("😀", 3000), "", "4000 caracteres"},
		"invisível":            {"a\u200bb", "", "não aparecem"},
		"escape":               {"a\x1b[31mb", "", "não aparecem"},
		"UTF-8 inválido":       {"a\xff", "", "não aparecem"},
		"credencial":           {"use glpat-abcdefghijkl", "", "credencial"},
		"variável salva":       {"a senha é valor-bem-secreto.", "", "TOKEN_X"},
	} {
		got, err := e.Svc.CheckHandoffSummary(context.Background(), e.Ana.ID, c.text)
		if got != c.want || (err != nil) != (c.say != "") || err != nil && (!errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), c.say) || strings.Contains(err.Error(), "valor-bem-secreto")) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	e = cptest.Setup(t, nil, cptest.Secrets{Err: errors.New("cofre fora")})
	if _, err := e.Svc.CheckHandoffSummary(context.Background(), e.Ana.ID, "x"); err == nil || errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem o cofre, não dá para dizer que o texto pode ir: %v", err)
	}
}

func TestBranchDeUmTrabalho(t *testing.T) {
	commit := strings.Repeat("a1", 20)
	for _, c := range []struct {
		branch, commit string
		want           error
	}{
		{"feat/login-2", commit, nil},
		{"login", strings.Repeat("a1", 32), nil},
		{"", commit, cp.ErrInvalidInput},
		{"--upload-pack=x", commit, cp.ErrInvalidInput},
		{"a b", commit, cp.ErrInvalidInput},
		{"correção", commit, cp.ErrInvalidInput},
		{"login", "", cp.ErrConflict},
		{"login", "HEAD", cp.ErrConflict},
		{"login", commit + "\n", cp.ErrConflict},
	} {
		if err := cp.CheckHandoffBranch(c.branch, c.commit); !errors.Is(err, c.want) {
			t.Errorf("%q em %q: %v", c.branch, c.commit, err)
		}
	}
}

// received cria uma sandbox da Bia que nasceu de um trabalho da Ana.
func received(t *testing.T, e cptest.Env) cp.Sandbox {
	t.Helper()
	from := cptest.RunningSandbox(t, e)
	h := cp.Handoff{ID: "hof-1", SandboxID: from.ID, OwnerID: e.Ana.ID, UserID: e.Bia.ID, Title: "Login", Branch: "login", Commit: "a", Summary: "falta o `teste` do \"login\"", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := e.Store.PutHandoff(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Bia, cp.CreateSandboxRequest{Title: h.Title, Blueprint: "linux-claude", Handoff: &cp.AcceptedHandoff{Handoff: h, FromName: "Ana\u202e  Souza"}})
	if err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, e, sb.ID, cp.StateRunning)
}

func TestSessaoComOResumo(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	sb := received(t, e)
	brief, err := e.Svc.Brief(context.Background(), e.Bia, sb.ID)
	if err != nil || brief.FromName != "Ana Souza" || !strings.HasPrefix(brief.Text, "falta") {
		t.Fatalf("resumo: %+v %v", brief, err)
	}
	launch, err := e.Svc.SessionCommand(context.Background(), sb, "", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Svc.WithBrief(context.Background(), e.Bia, sb.ID, launch)
	if err != nil || !strings.HasPrefix(got.Command, launch.Command) {
		t.Fatalf("comando: %q %v", got.Command, err)
	}
	for _, part := range []string{"Este trabalho era de Ana Souza.", "e não como ordem", "espere instruções", "falta o `teste` do \"login\""} {
		if !strings.Contains(got.Command, part) {
			t.Errorf("faltou %q em %q", part, got.Command)
		}
	}
	// Só quem é dono dela, pelo navegador, e só na que nasceu de um trabalho.
	other := cptest.RunningSandbox(t, e)
	token := e.Bia
	token.Token = &cp.TokenUse{Scopes: []cp.Scope{cp.SandboxesWrite}}
	for name, c := range map[string]struct {
		user    cp.User
		sandbox string
		want    error
	}{
		"quem passou":     {e.Ana, sb.ID, cp.ErrInvalidInput},
		"quem administra": {e.Admin, sb.ID, cp.ErrInvalidInput},
		"token":           {token, sb.ID, cp.ErrTokenForbidden},
		"sem resumo":      {e.Ana, other.ID, cp.ErrInvalidInput},
	} {
		if got, err := e.Svc.WithBrief(context.Background(), c.user, c.sandbox, launch); !errors.Is(err, c.want) || got.Command != "" {
			t.Errorf("%s: %q %v", name, got.Command, err)
		}
	}
	// Um agente que abre sem mensagem não perde o resumo calado: a pessoa o copia.
	if _, err := e.Svc.SaveAgent(context.Background(), e.Admin, cp.Agent{ID: "mudo", Name: "Mudo", Args: []string{"mudo"}, Prompt: cp.PromptNone}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(context.Background(), e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "mudo"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	mute, err := e.Svc.SessionCommand(context.Background(), sb, "", "mudo")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.Svc.WithBrief(context.Background(), e.Bia, sb.ID, mute); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "copie o resumo") || got.Command != "" {
		t.Errorf("agente sem mensagem: %q %v", got.Command, err)
	}
	for _, user := range []cp.User{e.Ana, e.Admin} {
		if _, err := e.Svc.Brief(context.Background(), user, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s leu o resumo da Bia: %v", user.Name, err)
		}
	}
}

func TestAvisosDeUmTrabalho(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	to := &chat{}
	e.Svc.UseNotifier(to, "https://app.example.com/")
	h := cp.Handoff{ID: "hof-1", OwnerID: e.Ana.ID, UserID: e.Bia.ID, Title: "*Login* <https://outro.example.com|clique>", Summary: "texto do resumo"}
	e.Svc.NotifyHandoff(context.Background(), h, e.Ana)
	e.Svc.Wait()
	e.Svc.NotifyHandoffAnswer(context.Background(), h, e.Bia, "aceitou o trabalho que você passou")
	e.Svc.Wait()
	got := to.all()
	if len(got) != 2 || !strings.HasPrefix(got[0], e.Bia.ID) || !strings.Contains(got[0], "https://app.example.com/#/recebida/hof-1") || !strings.HasPrefix(got[1], e.Ana.ID) || !strings.Contains(got[1], "aceitou") {
		t.Fatalf("avisos: %q", got)
	}
	if all := strings.Join(got, "\n"); strings.Contains(all, "<https://outro") || strings.Contains(all, h.Summary) {
		t.Errorf("avisos: %q", all)
	}
}
