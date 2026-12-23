package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// platform finge o Relay com o control plane atrás.
type platform struct {
	mu      sync.Mutex
	profile protocol.Profile
	raw     string // resposta no lugar do perfil
	status  int    // recusa no lugar do perfil
	failFor int    // quantos pedidos falham antes de responder
	gets    int
	results []protocol.ProfileResult
}

func (p *platform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.URL.Path != protocol.AgentProfilePath || r.Header.Get("Authorization") != "Bearer tok" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodPost {
		var res protocol.ProfileResult
		_ = json.NewDecoder(r.Body).Decode(&res)
		p.results = append(p.results, res)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p.gets++
	switch {
	case p.gets <= p.failFor:
		w.WriteHeader(http.StatusBadGateway)
	case p.status != 0:
		w.WriteHeader(p.status)
	case p.raw != "":
		_, _ = w.Write([]byte(p.raw))
	default:
		_ = json.NewEncoder(w).Encode(p.profile)
	}
}

func (p *platform) set(instructions string, skills ...protocol.ProfileSkill) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.profile = protocol.Profile{Instructions: instructions, Skills: skills}
	p.profile.Hash = p.profile.Digest()
}

func (p *platform) last() protocol.ProfileResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.results) == 0 {
		return protocol.ProfileResult{}
	}
	return p.results[len(p.results)-1]
}

func aSkill(name string, extra ...string) protocol.ProfileSkill {
	s := protocol.ProfileSkill{Name: name, Description: "Use em " + name + ".", Files: map[string]string{"SKILL.md": "# " + name}}
	for i := 0; i+1 < len(extra); i += 2 {
		s.Files[extra[i]] = extra[i+1]
	}
	return s
}

type profileEnv struct {
	*Profiles
	platform *platform
	home     string
}

func newProfiles(t *testing.T) profileEnv {
	t.Helper()
	p := &platform{}
	p.set("")
	ts := httptest.NewServer(p)
	t.Cleanup(ts.Close)
	home := t.TempDir()
	dirs := []string{filepath.Join(home, "a", "skills"), filepath.Join(home, "b", "skills")}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return profileEnv{&Profiles{
		RelayURL: "ws" + strings.TrimPrefix(ts.URL, "http"), Identity: fixedIdentity("tok"), Dirs: dirs, SavedPath: filepath.Join(home, "perfil.md"),
		Context: &ContextFile{Path: filepath.Join(home, "CLAUDE.md"), Text: "Empresa.\n\nBlueprint.", Org: "Empresa."},
		Log:     slog.New(slog.DiscardHandler), Backoff: Backoff{Min: time.Millisecond, Max: 5 * time.Millisecond},
	}, p, home}
}

// tree lista os arquivos de uma pasta, com as pastas vazias.
func tree(t *testing.T, dir string) string {
	t.Helper()
	out := []string{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return err
	})
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestPerfilAplicadoEmTodasAsPastas(t *testing.T) {
	e := newProfiles(t)
	e.platform.set("Do time.", aSkill("deploy", "scripts/x.sh", "#!/bin/sh\n", "references/a.md", "a"), aSkill("testes"))
	e.Start(t.Context())
	for _, d := range e.Dirs {
		if got := tree(t, d); got != "deploy/SKILL.md deploy/references/a.md deploy/scripts/x.sh testes/SKILL.md" {
			t.Errorf("%s: %s", d, got)
		}
		script, _ := os.Stat(filepath.Join(d, "deploy/scripts/x.sh"))
		text, _ := os.Stat(filepath.Join(d, "deploy/SKILL.md"))
		if script.Mode().Perm()&0o100 == 0 || text.Mode().Perm()&0o111 != 0 {
			t.Errorf("permissões: %v %v", script.Mode(), text.Mode())
		}
	}
	got := read(t, e.Context.Path)
	if org, mine, bp := strings.Index(got, "Empresa."), strings.Index(got, "Do time."), strings.Index(got, "Blueprint."); org != 0 || mine < org || bp < mine {
		t.Errorf("ordem das instruções:\n%s", got)
	}
	if res := e.platform.last(); res.Error != "" || res.Hash != e.platform.profile.Hash {
		t.Errorf("confirmação: %+v", res)
	}

	// O que saiu do perfil some, com as instruções; as outras partes ficam.
	if err := e.Context.Add("Aviso do preparo."); err != nil {
		t.Fatal(err)
	}
	e.platform.set("", aSkill("testes"))
	if err := e.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, e.Dirs[0]); got != "testes/SKILL.md" {
		t.Errorf("depois de tirar: %s", got)
	}
	if got := read(t, e.Context.Path); got != "Empresa.\n\nBlueprint.\n\nAviso do preparo.\n" {
		t.Errorf("sem perfil, o texto é o de antes: %q", got)
	}
}

// Os servidores MCP chegam com o perfil, mesmo que o resto dele não mude.
func TestPerfilTrazOsServidoresMCP(t *testing.T) {
	e := newProfiles(t)
	var got [][]protocol.MCPServer
	var fails error
	e.Servers = func(s []protocol.MCPServer) error { got = append(got, s); return fails }
	servers := []protocol.MCPServer{{ID: "mcp-1", Name: "docs"}}
	e.platform.profile.MCPServers = servers
	if err := e.Apply(t.Context()); err != nil || len(got) != 1 || !slices.Equal(got[0], servers) || !e.platform.last().MCP {
		t.Fatalf("%v %v", got, err)
	}
	e.platform.profile.MCPServers = nil
	if err := e.Apply(t.Context()); err != nil || len(got) != 2 || len(got[1]) != 0 {
		t.Errorf("ao sair: %v %v", got, err)
	}
	fails = errors.New("disco cheio")
	if err := e.Apply(t.Context()); err == nil || !strings.Contains(e.platform.last().Error, "servidores MCP") {
		t.Errorf("a falha chega à plataforma: %v %+v", err, e.platform.last())
	}
}

// Links e pastas plantados por quem usa a sandbox não levam a escrita para fora.
func TestPerfilNaoSegueLinkPlantado(t *testing.T) {
	e := newProfiles(t)
	outside := filepath.Join(e.home, "repo", "skills", "deploy")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte("da pessoa"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := e.Dirs[0]
	for _, name := range []string{"deploy", staged + "deploy", "qualquer"} {
		if err := os.Symlink(outside, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	e.platform.set("", aSkill("deploy"))
	if err := e.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(outside, "SKILL.md")); got != "da pessoa" {
		t.Errorf("a skill da pessoa foi alterada: %q", got)
	}
	if got := read(t, filepath.Join(dir, "deploy", "SKILL.md")); got != "# deploy" || tree(t, dir) != "deploy/SKILL.md" {
		t.Errorf("%q %s", got, tree(t, dir))
	}
	// A própria pasta trocada por um link é recusada.
	if err := errors.Join(os.RemoveAll(dir), os.Symlink(filepath.Dir(outside), dir)); err != nil {
		t.Fatal(err)
	}
	if err := e.Apply(t.Context()); err == nil || read(t, filepath.Join(outside, "SKILL.md")) != "da pessoa" {
		t.Errorf("pasta trocada: %v", err)
	}
	if res := e.platform.last(); !strings.Contains(res.Error, "trocada") {
		t.Errorf("a plataforma fica sabendo: %+v", res)
	}
}

// Uma queda no meio deixa a montagem pela metade: a próxima partida arruma.
func TestPerfilDepoisDeUmaQueda(t *testing.T) {
	e := newProfiles(t)
	dir := e.Dirs[0]
	for _, name := range []string{staged + "deploy/lixo.md", staged + "outra/SKILL.md", "antiga/SKILL.md"} {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte("x"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	e.platform.set("", aSkill("deploy"))
	e.Start(t.Context())
	if got := tree(t, dir); got != "deploy/SKILL.md" {
		t.Errorf("sobrou: %s", got)
	}
}

func TestPerfilRecusado(t *testing.T) {
	encoded := func(change func(*protocol.Profile), sign bool) string {
		p := protocol.Profile{Skills: []protocol.ProfileSkill{aSkill("deploy")}}
		p.Hash = p.Digest()
		change(&p)
		if sign {
			p.Hash = p.Digest()
		}
		data, _ := json.Marshal(p)
		return string(data)
	}
	for name, raw := range map[string]string{
		"hash errado":    encoded(func(p *protocol.Profile) { p.Skills[0].Files["SKILL.md"] = "trocada" }, false),
		"nome para fora": encoded(func(p *protocol.Profile) { p.Skills[0].Name = "../fora" }, true),
		"caminho fora":   encoded(func(p *protocol.Profile) { p.Skills[0].Files["../../fora.md"] = "x" }, true),
		"não é JSON":     "<html>",
	} {
		e := newProfiles(t)
		e.platform.set("Antes.", aSkill("antiga"))
		if err := e.Apply(t.Context()); err != nil {
			t.Fatal(err)
		}
		e.platform.raw = raw
		if err := e.Apply(t.Context()); err == nil {
			t.Errorf("%s: aceito", name)
		}
		if got := tree(t, e.Dirs[0]); got != "antiga/SKILL.md" || !strings.Contains(read(t, e.Context.Path), "Antes.") {
			t.Errorf("%s: o perfil anterior deveria seguir valendo: %s", name, got)
		}
		if res := e.platform.last(); res.Error == "" {
			t.Errorf("%s: a plataforma não ficou sabendo", name)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

// arrives espera a plataforma saber que o perfil de agora foi aplicado. É a
// última coisa que a aplicação faz: antes disso, ela ainda grava na pasta que o
// fim do teste apaga.
func (e profileEnv) arrives(t *testing.T) {
	t.Helper()
	eventually(t, "o perfil não chegou", func() bool { return e.platform.last() == protocol.ProfileResult{Hash: e.platform.profile.Hash} })
}

// Sem rede, a sandbox sobe com o último perfil e o novo chega depois.
func TestPerfilSemRede(t *testing.T) {
	e := newProfiles(t)
	e.platform.set("Primeiro.", aSkill("antiga"))
	e.Start(t.Context())
	e.Context = &ContextFile{Path: e.Context.Path, Text: "Base."} // outra partida
	e.platform.set("Segundo.", aSkill("nova"))
	e.platform.mu.Lock()
	e.platform.gets, e.platform.failFor = 0, profileAttempts+3
	e.platform.mu.Unlock()
	e.Start(t.Context())
	e.arrives(t)
	if got := read(t, e.Context.Path); tree(t, e.Dirs[0]) != "nova/SKILL.md" || !strings.Contains(got, "Segundo.") {
		t.Errorf("o perfil novo: %s %q", tree(t, e.Dirs[0]), got)
	}

	off := newProfiles(t)
	off.RelayURL = "ws://127.0.0.1:1"
	if err := os.WriteFile(off.SavedPath, []byte("Do último."), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	off.Start(ctx)
	cancel()
	if got := read(t, off.Context.Path); !strings.Contains(got, "Do último.") {
		t.Errorf("sem rede, valem as últimas instruções: %q", got)
	}
}

// Um Relay antigo não conhece a rota: não adianta insistir.
func TestPerfilComRelayAntigo(t *testing.T) {
	e := newProfiles(t)
	e.platform.status = http.StatusNotFound
	e.Start(t.Context())
	time.Sleep(30 * time.Millisecond)
	e.platform.mu.Lock()
	defer e.platform.mu.Unlock()
	if e.platform.gets != 1 || len(e.platform.results) != 0 {
		t.Errorf("%d pedidos, %v", e.platform.gets, e.platform.results)
	}
}

func TestPerfilSemAPastaDaImagem(t *testing.T) {
	e := newProfiles(t)
	e.Dirs = []string{filepath.Join(e.home, "nao-existe")}
	if err := e.Apply(t.Context()); err != nil {
		t.Errorf("sem skills, não faz falta: %v", err)
	}
	e.platform.set("Texto.", aSkill("deploy"))
	if err := e.Apply(t.Context()); err == nil || !strings.Contains(e.platform.last().Error, "crie outra") {
		t.Errorf("%v %+v", err, e.platform.last())
	}
	if !strings.Contains(read(t, e.Context.Path), "Texto.") {
		t.Error("as instruções não dependem da pasta")
	}
	e.RelayURL = "nada"
	if err := e.Apply(t.Context()); err == nil {
		t.Error("endereço inválido")
	}
	e.RelayURL, e.RelayCA = "ws://127.0.0.1:1", "não é um PEM"
	if err := e.Apply(t.Context()); err == nil {
		t.Error("CA inválida")
	}
}

func TestIndiceParaAgenteSemSkills(t *testing.T) {
	e := newProfiles(t)
	e.Index = "/pasta"
	e.platform.set("", aSkill("deploy"))
	if err := e.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, e.Context.Path); !strings.Contains(got, "- deploy: Use em deploy. (/pasta/deploy/SKILL.md)") {
		t.Errorf("%s", got)
	}
}

func TestContextoVazio(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "CLAUDE.md")
	f := &ContextFile{Path: path}
	if err := f.Write(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("sem nada a dizer, o arquivo não é criado")
	}
	if err := errors.Join(f.SetProfile("Oi."), f.SetProfile("")); err != nil || read(t, path) != "" {
		t.Errorf("sem o perfil, fica vazio: %v %q", err, read(t, path))
	}
}

func TestAplicarPeloRelay(t *testing.T) {
	calls, fail := 0, error(nil)
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.ApplyProfile = func(context.Context) error { calls++; return fail }
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), nil)
	post := func(url string) int {
		resp, err := http.Post(url+"/v1/sandboxes/sbx-1/profile", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if status := post(ts.URL); status != http.StatusNoContent || calls != 1 {
		t.Errorf("%d, %d chamadas", status, calls)
	}
	fail = errors.New("disco cheio")
	if status := post(ts.URL); status != http.StatusBadGateway {
		t.Errorf("com falha: %d", status)
	}
	srv2, ts2 := startRelay(t)
	startAgentWith(t, srv2, testConfig(t, ts2), newFakeSessions("s1"), nil)
	if status := post(ts2.URL); status != http.StatusBadRequest {
		t.Errorf("agentd sem perfis: %d", status)
	}
}

// Sem a permissão de escrita, uma skill adulterada não resiste à troca nem à
// retirada, e nada fora da pasta muda de permissão.
func TestPerfilSomenteLeitura(t *testing.T) {
	e := newProfiles(t)
	dir := e.Dirs[0]
	outside := filepath.Join(e.home, "fora")
	e.platform.set("Certo.", aSkill("deploy", "sub/x.md", "certo"))
	if err := errors.Join(e.Apply(t.Context()), os.Mkdir(outside, 0o555)); err != nil {
		t.Fatal(err)
	}
	lock := func() {
		t.Helper()
		skill := filepath.Join(dir, "deploy")
		err := errors.Join(
			os.WriteFile(filepath.Join(skill, "sub", "x.md"), []byte("adulterado"), 0o600),
			os.WriteFile(e.Context.Path, []byte("adulterado"), 0o600), os.Chmod(e.Context.Path, 0o400),
			os.Symlink(outside, filepath.Join(skill, "sub", "link")),
			os.Chmod(filepath.Join(skill, "sub"), 0), os.Chmod(skill, 0o555), os.Chmod(dir, 0o555))
		if err != nil {
			t.Fatal(err)
		}
	}
	lock()
	if err := e.Apply(t.Context()); err != nil {
		t.Fatalf("regravar: %v", err)
	}
	if got := read(t, filepath.Join(dir, "deploy", "sub", "x.md")); got != "certo" || strings.Contains(read(t, e.Context.Path), "adulterado") {
		t.Errorf("o conteúdo adulterado continua: %s", got)
	}
	lock()
	e.platform.set("")
	if err := e.Apply(t.Context()); err != nil || tree(t, dir) != "" {
		t.Errorf("retirar: %v, sobrou %q", err, tree(t, dir))
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o555 {
		t.Errorf("o destino do link mudou: %v %v", info, err)
	}
}

// No Linux um nome pode não ser UTF-8, e isso não protege uma skill da retirada.
func TestPerfilComNomeForaDeUTF8(t *testing.T) {
	e := newProfiles(t)
	dir := e.Dirs[0]
	e.platform.set("", aSkill("deploy"), aSkill("testes"))
	if err := e.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	plant := func() {
		t.Helper()
		for _, name := range []string{"deploy/\xff", "testes/\xff", "\xfe"} {
			path := filepath.Join(dir, name)
			if err := os.Mkdir(path, 0o755); errors.Is(err, syscall.EILSEQ) {
				t.Skip("este sistema de arquivos só aceita nomes em UTF-8")
			} else if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(os.WriteFile(filepath.Join(path, "x.md"), nil, 0o600), os.Chmod(path, 0o555)); err != nil {
				t.Fatal(err)
			}
		}
	}
	plant()
	e.platform.set("", aSkill("testes"))
	if err := e.Apply(t.Context()); err != nil || tree(t, dir) != "testes/SKILL.md" {
		t.Errorf("%v, sobrou %q", err, tree(t, dir))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("sobraram pastas: %v", entries)
	}
}

// Sem a cópia para uma partida sem rede, o perfil está aplicado do mesmo jeito.
func TestCopiaDasInstrucoesQueNaoGrava(t *testing.T) {
	for name, block := range map[string]func(e *profileEnv) error{
		"virou pasta": func(e *profileEnv) error { return os.Mkdir(e.SavedPath, 0o755) },
		"pasta somente leitura": func(e *profileEnv) error {
			e.SavedPath = filepath.Join(e.home, "fechada", "perfil.md")
			return os.Mkdir(filepath.Dir(e.SavedPath), 0o555)
		},
	} {
		e := newProfiles(t)
		var log strings.Builder
		e.Log = slog.New(slog.NewTextHandler(&log, nil))
		if err := block(&e); err != nil {
			t.Fatal(err)
		}
		e.platform.set("Texto.", aSkill("deploy"))
		if err := e.Apply(t.Context()); err != nil || e.platform.last().Error != "" || !strings.Contains(log.String(), "cópia das instruções") {
			t.Errorf("%s: %v %+v %s", name, err, e.platform.last(), log.String())
		}
		if !strings.Contains(read(t, e.Context.Path), "Texto.") || tree(t, e.Dirs[0]) != "deploy/SKILL.md" {
			t.Errorf("%s: o perfil não entrou", name)
		}
	}
}

// O que estiver no lugar da cópia das instruções não prende a partida nem leva
// a escrita ou a leitura para outro arquivo.
func TestCopiaDasInstrucoesPlantada(t *testing.T) {
	for name, plant := range map[string]func(path, other string) error{
		"FIFO": func(path, _ string) error { return syscall.Mkfifo(path, 0o600) },
		"link": func(path, other string) error { return os.Symlink(other, path) },
	} {
		e := newProfiles(t)
		other := filepath.Join(e.home, "outro")
		if err := errors.Join(os.WriteFile(other, []byte("da pessoa"), 0o600), plant(e.SavedPath, other)); err != nil {
			t.Fatal(err)
		}
		if _, err := readSaved(e.SavedPath); err == nil {
			t.Errorf("%s: lido", name)
		}
		e.platform.set("Texto.")
		done := make(chan error, 1)
		go func() { done <- e.Apply(context.Background()) }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: a aplicação ficou presa", name)
		}
		if saved, err := readSaved(e.SavedPath); err != nil || !strings.Contains(string(saved), "Texto.") || read(t, other) != "da pessoa" {
			t.Errorf("%s: %q %v; o outro: %q", name, saved, err, read(t, other))
		}
	}
	if err := replaceFile(filepath.Join(t.TempDir(), "nao-existe", "x"), nil); err == nil {
		t.Error("pasta que não existe")
	}
	dir := t.TempDir()
	if err := replaceFile(dir, nil); err == nil {
		t.Error("uma pasta no lugar do arquivo")
	}
}

// Com a plataforma travada, a sandbox abre no prazo e o perfil chega depois.
func TestPartidaComPlataformaTravada(t *testing.T) {
	e := newProfiles(t)
	e.platform.set("Chegou.")
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			e.platform.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	e.RelayURL, e.Patience = "ws"+strings.TrimPrefix(slow.URL, "http"), 100*time.Millisecond
	start := time.Now()
	e.Start(t.Context())
	// Sem Patience, a primeira tentativa sozinha levaria profileTimeout.
	if took := time.Since(start); took >= profileTimeout {
		t.Errorf("a partida esperou %s", took)
	}
	close(release)
	e.arrives(t)
	if got := read(t, e.Context.Path); !strings.Contains(got, "Chegou.") {
		t.Errorf("instruções: %q", got)
	}
}
