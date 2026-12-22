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
		RelayURL: "ws" + strings.TrimPrefix(ts.URL, "http"), Token: "tok", Dirs: dirs, SavedPath: filepath.Join(home, "perfil.md"),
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
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(what)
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
	eventually(t, "o perfil novo não chegou", func() bool {
		return tree(t, e.Dirs[0]) == "nova/SKILL.md" && strings.Contains(read(t, e.Context.Path), "Segundo.")
	})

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
