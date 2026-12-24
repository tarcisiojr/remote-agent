package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/editor"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/recordings"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/controlplane/teams"
	"remote-agents/internal/protocol"
)

func TestRelaySemTLSSoNoAmbienteLocal(t *testing.T) {
	for _, c := range []struct {
		agent, api string
		ok         bool
	}{
		{"wss://relay:8080", "https://relay:8080", true},
		{"ws://relay:8080", "https://relay:8080", false},
		{"wss://relay:8080", "http://relay:8080", false},
	} {
		if err := requireRelayTLS(c.agent, c.api); (err == nil) != c.ok {
			t.Errorf("%s %s: %v", c.agent, c.api, err)
		}
	}
}

func TestProviderDesconhecido(t *testing.T) {
	t.Setenv("CP_PROVIDER", "vmware")
	if _, err := computeProvider(); err == nil {
		t.Fatal("um provider desconhecido não pode cair no padrão")
	}
}

func TestInstanciaDoDocker(t *testing.T) {
	t.Setenv("CP_PROVIDER", "docker")
	for _, id := range []string{"", "a", "ra-e2e-79d871-1-abc", strings.Repeat("x", 63)} {
		t.Setenv("CP_INSTANCE_ID", id)
		p, err := computeProvider()
		if err != nil {
			t.Errorf("%q: %v", id, err)
			continue
		}
		if docker, ok := p.(*provider.Docker); !ok || docker.Instance != id {
			t.Errorf("%q não chegou ao provider: %+v", id, p)
		}
	}
	// O valor vira rótulo e filtro do Docker: nada que mude o sentido deles.
	for _, id := range []string{"-a", "Maiuscula", "a b", "a=b", `a"]`, "a\n", "ação", strings.Repeat("x", 64)} {
		t.Setenv("CP_INSTANCE_ID", id)
		if _, err := computeProvider(); err == nil || !strings.Contains(err.Error(), "CP_INSTANCE_ID") {
			t.Errorf("%q deveria ser recusado: %v", id, err)
		}
	}
}

func TestVerificador(t *testing.T) {
	const image = "registry.example.com/trivy:1@sha256:"
	digest := strings.Repeat("a", 64)
	scan, err := scanConfig("")
	if err != nil || scan.Image != "" || scan.Volume != "ra-vulndb" {
		t.Fatalf("sem nada configurado, não verifica: %+v %v", scan, err)
	}
	for _, bad := range []string{"trivy", "trivy:latest", image, image + digest[:63], image + digest + "0"} {
		t.Setenv("CP_SCAN_IMAGE", bad)
		if _, err := scanConfig(""); err == nil {
			t.Errorf("%q deveria ser recusada: não fixa o conteúdo", bad)
		}
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"a.crt": "ca-a\n", "b.crt": "ca-b", "README.md": "não é CA"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CP_SCAN_IMAGE", image+digest)
	t.Setenv("CP_SCAN_CA_DIR", dir)
	scan, err = scanConfig("outra")
	if err != nil || scan.Volume != "ra-vulndb-outra" || scan.CA != "ca-a\nca-b\n" || !strings.Contains(scan.DBRepository, "trivy-db") || !strings.Contains(scan.JavaDBRepository, "java") {
		t.Fatalf("%+v %v", scan, err)
	}
	t.Setenv("CP_SCAN_DB_REPOSITORY", "off")
	if scan, _ = scanConfig(""); scan.DBRepository != "" || scan.JavaDBRepository != "" {
		t.Fatalf("desligado, nada é baixado: %+v", scan)
	}
}

// O verificador é o mesmo que confere as versões publicadas, que o Dependabot atualiza.
func TestVerificadorIgualEmTodaParte(t *testing.T) {
	tools, err := os.ReadFile("../../scripts/release/tools.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	image := regexp.MustCompile(`(?m)^FROM (\S+) AS trivy$`).FindSubmatch(tools)
	if image == nil {
		t.Fatal("tools.Dockerfile não tem o trivy")
	}
	for _, file := range []string{"../../deploy/compose/docker-compose.yml", "../../deploy/helm/remote-agents/values.yaml"} {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), string(image[1])) {
			t.Errorf("%s não usa %s", file, image[1])
		}
	}
}

func TestRitmoDasRotinas(t *testing.T) {
	const key = "CP_LOST_AFTER"
	for raw, want := range map[string]time.Duration{"": 2 * time.Minute, "10s": 10 * time.Second, "1s": time.Second} {
		t.Setenv(key, raw)
		if got, err := interval(key, 2*time.Minute); err != nil || got != want {
			t.Errorf("%q: %v %v", raw, got, err)
		}
	}
	// Zero ou negativo derrubaria o processo ao criar a rotina.
	for _, raw := range []string{"0", "-1m", "999ms", "10", "logo"} {
		t.Setenv(key, raw)
		if _, err := interval(key, 2*time.Minute); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%q deveria ser recusado: %v", raw, err)
		}
	}
}

func TestLimiteDeRepeticoes(t *testing.T) {
	for value, want := range map[string]int{"": 3, "1": 1, "100": 100, "0": 0, "101": 0, "-1": 0, "x": 0} {
		t.Setenv("CP_AGENT_REPEAT_LIMIT", value)
		if got, err := repeatLimit(); got != want || (err == nil) != (want > 0) {
			t.Errorf("%q: %d %v", value, got, err)
		}
	}
}

// Sem esta ligação, tirar alguém do time ou mudar uma regra só cortaria o acesso na
// conferência seguinte.
func TestMudancasDeAcessoConferemOsConvites(t *testing.T) {
	people, auto := &teams.Service{}, &automation.Service{}
	recheckShares(&access.Sessions{}, func(context.Context) {}, &sharing.Service{}, people, auto)
	if people.AccessChanged == nil || people.Leaving == nil || auto.TeamChanged == nil {
		t.Error("alguém muda o acesso sem conferir os convites")
	}
}

// silentSandbox é o Relay com uma sandbox que nunca fala.
type silentSandbox struct{ url string }

func (s silentSandbox) Editor(ctx context.Context, _ string) (*websocket.Conn, error) {
	conn, _, err := websocket.Dial(ctx, s.url, nil)
	return conn, err
}

// O editor aberto cai pelos mesmos avisos do terminal: o login que acaba, o time e a regra. O
// relógio de verdade só chegaria à conferência de rotina meio minuto depois.
func TestEditorAbertoCaiComOAcesso(t *testing.T) {
	ctx, log := context.Background(), cptest.QuietLog()
	sandbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			_, _, _ = conn.Read(context.Background())
		}
	}))
	defer sandbox.Close()
	type scene struct {
		cptest.Env
		sessions *access.Sessions
		logins   *access.Service
		people   *teams.Service
		auto     *automation.Service
		login    string
	}
	for name, do := range map[string]func(s scene) error{
		"a pessoa sai":             func(s scene) error { return s.sessions.End(ctx, s.login) },
		"a administração bloqueia": func(s scene) error { return s.logins.SetAccess(ctx, s.Admin, s.Ana.ID, cp.RoleDev, true) },
		"a pessoa sai do time":     func(s scene) error { return s.people.Remove(ctx, s.Admin, "web", s.Ana.ID) },
		"a regra desliga": func(s scene) error {
			_, err := s.people.SetOrganization(ctx, s.Admin, "Acme", teams.PolicyChange{Sandbox: &cp.SandboxRules{Editor: new(false)}}, "")
			return err
		},
		"o agendamento muda de time com as sandboxes": func(s scene) error {
			// O que vale na sandbox mudou direto no banco: só o aviso do agendamento diz.
			err := s.Store.SetOrganization(ctx, cp.Organization{Name: "Acme"})
			s.auto.TeamChanged(ctx)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := scene{Env: cptest.Setup(t, nil, nil)}
			s.Team(t, "web", map[*cp.User]cp.TeamRole{&s.Ana: cp.TeamMember})
			sb := cp.Sandbox{ID: "sbx-web", OwnerID: s.Ana.ID, TeamID: "web", Blueprint: "linux-claude", State: cp.StateRunning}
			if err := errors.Join(s.Store.CreateSandbox(ctx, sb, cp.Quota{}),
				s.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Editor: new(true)}}})); err != nil {
				t.Fatal(err)
			}
			s.sessions, s.logins, s.people = access.NewSessions(s.Store, s.Svc, log), access.New(s.Svc, s.Store, nil), teams.New(s.Store, s.Svc, cptest.NoAccounts{})
			shares, directory := sharing.New(s.Store, s.Svc, nil, nil, nil, log), scim.New(s.Store, s.Svc, log)
			editors := editor.New(s.Svc, silentSandbox{"ws" + strings.TrimPrefix(sandbox.URL, "http")}, s.sessions.Check, log)
			defer editors.Close()
			recheck := func(ctx context.Context) { editors.Recheck(); shares.Recheck(ctx) }
			wireLogins(s.sessions, s.logins, directory, s.Svc, recheck, nil, preview.Config{})
			s.auto = &automation.Service{}
			recheckShares(s.sessions, recheck, shares, s.people, s.auto)

			token, _, err := s.sessions.Start(ctx, s.Ana, false, "Firefox/140.0 (Linux)", "")
			if err != nil {
				t.Fatal(err)
			}
			s.login = token
			_, login, err := s.sessions.Find(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			code, err := editors.NewCode(ctx, s.Ana, login.ID, sb.ID)
			if err != nil {
				t.Fatal(err)
			}
			credential, err := editors.Exchange(ctx, code.Code, "")
			if err != nil {
				t.Fatal(err)
			}
			front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				open, err := editors.Open(r.Context(), credential.Token)
				if err != nil {
					http.Error(w, err.Error(), http.StatusConflict)
					return
				}
				conn, _ := websocket.Accept(w, r, nil)
				open.Carry(r.Context(), conn)
			}))
			defer front.Close()
			limit, stop := context.WithTimeout(ctx, 10*time.Second) // menos que a conferência de rotina
			defer stop()
			conn, _, err := websocket.Dial(limit, "ws"+strings.TrimPrefix(front.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if err := do(s); err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.Read(limit); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Errorf("a conexão continuou: %v", err)
			}
			if again, err := editors.Open(ctx, credential.Token); !errors.Is(err, editor.ErrRejected) {
				t.Errorf("a credencial ainda vale: %v", err)
				if err == nil {
					again.Drop()
				}
			}
		})
	}
}

// Uma sessão gravada: quem entra é avisado, o valor entregue à sandbox no meio dela não vai para
// o banco, a regra que muda a para na hora, e a sessão que acaba também.
func TestLigacoesDoGravador(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, live, log := t.Context(), &cptest.Live{}, cptest.QuietLog()
		vault := secrets.NewStore(secrets.NewMemory())
		e := cptest.Setup(t, live, vault)
		ok := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		allow := func(on bool) {
			t.Helper()
			ok(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Recording: cp.RecordingRules{Enabled: &on}}}))
		}
		allow(true)
		sb := cptest.RunningSandbox(t, e)
		live.Connected = []cp.LiveSandbox{{ID: sb.ID, Reported: true, Sessions: []protocol.SessionInfo{{Name: "main", CreatedAt: time.Now()}}}}
		shares := sharing.New(e.Store, e.Svc, live, nil, nil, log)
		screens := make(chan stillScreen, 9)
		recorder := recordings.New(recordings.Deps{
			Store: e.Store, Platform: e.Svc, Live: live, Tell: shares.TellRecording, Keys: vault, Log: log, Now: time.Now,
			Open: func(context.Context, string, string) (recordings.Screen, error) {
				s := make(stillScreen)
				screens <- s
				return s, nil
			},
		})
		defer recorder.Wait()
		recheck := wireRecordings(e.Svc, shares, recorder)
		start := func() (recordings.Recording, stillScreen) {
			t.Helper()
			r, err := recorder.Start(ctx, e.Ana, sb.ID, "main")
			ok(err)
			return r, <-screens
		}

		r, screen := start()
		told := false
		ok(shares.Listen(&sharing.Watch{Context: ctx, SandboxID: sb.ID, Received: sharing.Received{Session: "main"}}, true, func(on bool) error { told = on; return nil }))
		if !told {
			t.Error("quem entra numa sessão gravada não é avisado")
		}
		ok(vault.SetEnv(ctx, e.Ana.ID, "CHAVE", "chegou-no-meio"))
		if _, err := e.Svc.StartingVariables(ctx, sb.ID); err != nil {
			t.Fatal(err)
		}
		screen <- "valor chegou-no-meio"
		synctest.Wait()
		allow(false)
		recheck(ctx) // o relógio não anda: a conferência periódica não ajuda
		if recorder.Active(sb.ID, "main") {
			t.Fatal("a regra mudou e a gravação seguiu")
		}
		content, err := recorder.Read(ctx, e.Ana, r.ID, false)
		ok(err)
		var cast strings.Builder
		ok(content.Copy(ctx, &cast))
		if strings.Contains(cast.String(), "chegou-no-meio") || !strings.Contains(cast.String(), "valor **************") {
			t.Errorf("gravou o valor entregue no meio: %s", cast.String())
		}

		allow(true)
		start()
		_, err = e.Svc.Suspend(ctx, e.Ana, sb.ID)
		ok(err)
		synctest.Wait()
		if recorder.Active(sb.ID, "main") {
			t.Error("a sandbox parou e a gravação seguiu")
		}
	})
}

// stillScreen é uma tela que mostra o que se escreve nela.
type stillScreen chan string

func (s stillScreen) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case text := <-s:
		return websocket.MessageBinary, []byte(text), nil
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (s stillScreen) CloseNow() error { return nil }

// O terminal aberto por quem só entrou com a senha fecha quando a regra passa a exigir o
// segundo fator, e não na conferência seguinte.
func TestRegraQueMudaFechaAsConexoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e, log := t.Context(), cptest.Setup(t, nil, nil), cptest.QuietLog()
		lia, err := e.Store.CreateLocalUser(ctx, cp.User{Subject: cp.LocalPrefix + "lia@example.com", Email: "lia@example.com", Name: "Lia", Role: cp.RoleDev}, "h")
		if err != nil {
			t.Fatal(err)
		}
		sessions, people := access.NewSessions(e.Store, e.Svc, log), teams.New(e.Store, e.Svc, cptest.NoAccounts{})
		shares := sharing.New(e.Store, e.Svc, nil, nil, nil, log)
		recheckShares(sessions, shares.Recheck, shares, people, &automation.Service{})
		hold := func(u cp.User) (context.Context, func()) {
			token, _, err := sessions.Start(ctx, u, false, "Firefox/140.0 (Linux)", "")
			if err != nil {
				t.Fatal(err)
			}
			_, login, err := sessions.Find(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			return sessions.Hold(ctx, u.ID, login.ID)
		}
		local, release := hold(lia)
		defer release()
		sso, release := hold(e.Ana)
		defer release()
		synctest.Wait()
		if local.Err() != nil || sso.Err() != nil {
			t.Fatal("a conexão nem abriu")
		}
		rule := cp.SecondFactorEveryone
		if _, err := people.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{Login: &cp.LoginRules{SecondFactor: rule}}, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // o relógio não anda: a conferência periódica não ajuda
		if local.Err() == nil || sso.Err() != nil {
			t.Errorf("com senha: %v; por SSO: %v", local.Err(), sso.Err())
		}
	})
}

// É a saída do único administrador que perdeu o celular e os códigos de recuperação.
func TestZerarOSegundoFatorPeloServidor(t *testing.T) {
	ctx, store, vault := t.Context(), memstore.New(), secrets.NewStore(secrets.NewMemory())
	log := cptest.QuietLog()
	logins := access.New(storeAudit{store, log}, store, vault)
	reset := func(email string) error { return resetSecondFactor(ctx, log, store, vault, email) }

	if err := logins.SetLocalEnabled(ctx, cp.Platform, true); err != nil {
		t.Fatal(err)
	}
	ana, password, err := logins.CreatePerson(ctx, cp.Platform, "ana@example.com", "Ana", cp.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := reset("outra@example.com"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("conta que não existe: %v", err)
	}
	if err := reset(ana.Email); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("conta sem segundo fator: %v", err)
	}

	const chosen = "uma senha bem comprida"
	if _, err := logins.CheckPassword(ctx, ana.Email, password, chosen); err != nil {
		t.Fatal(err)
	}
	f, err := logins.SetupFactor(ctx, ana, chosen, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := logins.ConfirmFactor(ctx, ana, cptest.TOTP(t, f.Secret, time.Now()), false); err != nil {
		t.Fatal(err)
	}
	if err := reset("Ana@Example.com"); err != nil {
		t.Fatal(err)
	}
	if in, err := logins.CheckPassword(ctx, ana.Email, chosen, ""); err != nil || in.Step != "" {
		t.Errorf("a senha devia bastar de novo: %+v, %v", in, err)
	}
	entries, err := store.TargetAudit(ctx, []string{ana.Email}, 1)
	if err != nil || len(entries) != 1 || entries[0].Action != "person.second_factor_reset" || !strings.Contains(entries[0].Detail, "pelo servidor") {
		t.Errorf("auditoria: %+v, %v", entries, err)
	}
}

func TestComandoDesconhecido(t *testing.T) {
	for _, args := range [][]string{{"second-factor-reset"}, {"outro", "ana@example.com"}} {
		if err := command(slog.Default(), args); err == nil || !strings.Contains(err.Error(), "uso:") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// portOf liga toda porta de toda sandbox a este endereço.
type portOf string

func (p portOf) DialPort(ctx context.Context, _ string, _ int) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", string(p))
}

// Os previews ficam em outro endereço, sem o cookie da plataforma: sem estas ligações,
// quem saiu continuaria neles.
func TestPreviewAbertoAcabaComOLogin(t *testing.T) {
	ctx := t.Context()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		_ = conn.Write(r.Context(), websocket.MessageText, []byte("pronto"))
		_, _, _ = conn.Read(context.WithoutCancel(r.Context()))
	}))
	defer app.Close()
	const firefox = "Firefox/140.0 (Linux)"
	type scene struct {
		cptest.Env
		sessions *access.Sessions
		logins   *access.Service
		token    string
	}
	for name, c := range map[string]struct {
		do   func(s scene) error
		ends bool
	}{
		"a pessoa sai":               {func(s scene) error { return s.sessions.End(ctx, s.token) }, true},
		"a administração encerra":    {func(s scene) error { _, err := s.sessions.EndPerson(ctx, s.Admin, s.Ana.ID); return err }, true},
		"a administração bloqueia":   {func(s scene) error { return s.logins.SetAccess(ctx, s.Admin, s.Ana.ID, cp.RoleDev, true) }, true},
		"a pessoa renova o login":    {func(s scene) error { _, _, err := s.sessions.Start(ctx, s.Ana, false, firefox, s.token); return err }, false},
		"outra pessoa encerra o seu": {func(s scene) error { return s.sessions.EndPlaces(ctx, s.Bia, "") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := scene{Env: cptest.Setup(t, nil, nil)}
			sb := cptest.RunningSandbox(t, s.Env)
			s.sessions, s.logins = access.NewSessions(s.Store, s.Svc, cptest.QuietLog()), access.New(s.Svc, s.Store, nil)
			shares := sharing.New(s.Store, s.Svc, nil, nil, nil, cptest.QuietLog())
			directory := scim.New(s.Store, s.Svc, cptest.QuietLog())
			previews := wireLogins(s.sessions, s.logins, directory, s.Svc, shares.Recheck, portOf(strings.TrimPrefix(app.URL, "http://")), preview.Config{
				Domain: "preview.localhost", Keys: agenttoken.Keys{Current: cptest.Key},
			})
			if s.logins.CutOff == nil || s.sessions.CutOff == nil || directory.CutOff == nil || directory.LoginsEnded == nil {
				t.Error("quem é bloqueado ou rebaixado não perde as sandboxes")
			}
			front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Host = sb.ID + "-5173.preview.localhost"
				previews.ServeHTTP(w, r)
			}))
			defer front.Close()

			var err error
			if s.token, _, err = s.sessions.Start(ctx, s.Ana, false, firefox, ""); err != nil {
				t.Fatal(err)
			}
			_, login, err := s.sessions.Find(ctx, s.token)
			if err != nil {
				t.Fatal(err)
			}
			link, err := previews.Link(preview.Visitor{User: s.Ana.ID, Login: login.ID}, sb.ID, 5173)
			if err != nil {
				t.Fatal(err)
			}
			enter := httptest.NewRecorder()
			previews.ServeHTTP(enter, httptest.NewRequest(http.MethodGet, link, nil))
			cookies := enter.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("entrada no preview: %d", enter.Code)
			}
			open := func() int {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, front.URL, nil)
				req.AddCookie(cookies[0])
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				return resp.StatusCode
			}
			dial, stop := context.WithTimeout(ctx, 10*time.Second)
			defer stop()
			conn, _, err := websocket.Dial(dial, "ws"+strings.TrimPrefix(front.URL, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookies[0].Name + "=" + cookies[0].Value}}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if _, _, err := conn.Read(dial); err != nil || open() != http.StatusTeapot {
				t.Fatalf("com o login, o preview abre: %v", err)
			}

			if err := c.do(s); err != nil {
				t.Fatal(err)
			}
			wait := 5 * time.Second // menos que a conferência de rotina
			if !c.ends {
				wait = 200 * time.Millisecond
			}
			read, done := context.WithTimeout(ctx, wait)
			defer done()
			_, _, err = conn.Read(read)
			if cut := err != nil && read.Err() == nil; cut != c.ends {
				t.Errorf("o aberto caiu=%v: %v", cut, err)
			}
			if refused := open() != http.StatusTeapot; refused != c.ends {
				t.Errorf("abrir de novo foi recusado=%v", refused)
			}
		})
	}
}

func TestPararEncerraOsEditores(t *testing.T) {
	editors, last := editor.New(nil, nil, nil, nil), false
	for _, stop := range stops(editors, func() { last = true }) {
		stop()
	}
	if !editors.Closed() || !last {
		t.Errorf("encerrados=%v, o resto=%v", editors.Closed(), last)
	}
}

// Um clone longo não impede a plataforma de gravar as contas antes de parar.
func TestPararComUmPedidoLongo(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { close(started); <-release })}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+l.Addr().String(), nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-started
	var order []string
	did := func(what string) func() { return func() { order = append(order, what) } }
	shutDown(slog.New(slog.DiscardHandler), srv, 20*time.Millisecond, waitLimit, did("contas"), did("automação"), did("serviço"))
	if got := strings.Join(order, " "); got != "contas automação serviço contas" {
		t.Errorf("%s", got)
	}
}
