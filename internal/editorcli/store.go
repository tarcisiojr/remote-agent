package editorcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// access é o acesso a uma sandbox, como fica no disco.
type access struct {
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// store guarda os acessos, um arquivo cada, e a configuração do ssh que os usa.
type store struct{ home string }

var namePattern = regexp.MustCompile(`^ra-[a-z0-9][a-z0-9-]{0,62}$`)

// validName também impede que o nome, que vem da plataforma, saia da pasta ou da linha do
// arquivo do ssh.
func validName(name string) bool { return namePattern.MatchString(name) }

func (s store) dir() string { return filepath.Join(s.home, ".config", "remote-agents", "editor") }

func (s store) file(name string) string { return filepath.Join(s.dir(), name+".json") }

func (s store) sshConfig() string { return filepath.Join(s.dir(), "ssh_config") }

func (s store) get(name string) (access, error) {
	missing := fmt.Errorf("não há acesso com o nome %q nesta máquina; veja: ra-editor list", printable(name))
	if !validName(name) {
		return access{}, missing
	}
	data, err := os.ReadFile(s.file(name))
	if errors.Is(err, fs.ErrNotExist) {
		return access{}, missing
	}
	if err != nil {
		return access{}, err
	}
	var a access
	if err := json.Unmarshal(data, &a); err != nil || a.Name != name {
		return access{}, fmt.Errorf("o arquivo %s está estragado; apague-o e ligue o editor de novo", s.file(name))
	}
	if _, err := platformURL(a.URL); err != nil {
		return access{}, err
	}
	return a, nil
}

// all são os acessos guardados, por nome.
func (s store) all() ([]access, error) {
	files, err := filepath.Glob(filepath.Join(s.dir(), "ra-*.json"))
	if err != nil {
		return nil, err
	}
	var out []access
	for _, file := range files {
		a, err := s.get(strings.TrimSuffix(filepath.Base(file), ".json"))
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (s store) put(a access, exe string) error {
	if err := os.MkdirAll(s.dir(), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.dir(), 0o700); err != nil { // já podia existir, mais aberta
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := replace(s.file(a.Name), data, 0o600); err != nil {
		return err
	}
	if err := s.writeSSH(exe); err != nil {
		return err
	}
	return s.include()
}

func (s store) remove(name, exe string) error {
	if err := os.Remove(s.file(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return s.writeSSH(exe)
}

// hostConfig é o que o ssh usa em cada sandbox. Ela é hostil: não recebe chave, senha, agente
// de chaves nem a tela da pessoa, e não vai ao known_hosts, porque a chave dela não prova nada.
// Quem diz com qual sandbox se fala é a plataforma, pelo TLS. Este arquivo vem antes do resto
// da configuração da pessoa, e no ssh vale o primeiro valor.
const hostConfig = `Host %s
  HostName %s
  User dev
  ProxyCommand %s proxy %s
  PreferredAuthentications none
  PubkeyAuthentication no
  PasswordAuthentication no
  KbdInteractiveAuthentication no
  IdentityAgent none
  IdentitiesOnly yes
  ForwardAgent no
  ForwardX11 no
  Tunnel no
  PermitLocalCommand no
  UpdateHostKeys no
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  GlobalKnownHostsFile /dev/null
  LogLevel ERROR
  ServerAliveInterval 15
  ServerAliveCountMax 3

`

func (s store) writeSSH(exe string) error {
	all, err := s.all()
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Gerado pelo ra-editor, que o reescreve a cada mudança.\n\n")
	for _, a := range all {
		fmt.Fprintf(&b, hostConfig, a.Name, a.Name, proxyWord(exe), a.Name)
	}
	return replace(s.sshConfig(), []byte(b.String()), 0o600)
}

// proxyWord escreve o caminho para o ProxyCommand: o ssh troca %, e o shell separa espaços.
func proxyWord(path string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(path, "%", "%%"), "'", `'\''`) + "'"
}

// include faz o ssh ler a configuração daqui, com uma linha no começo da configuração da
// pessoa: depois de um Host, ela só valeria nele.
func (s store) include() error {
	path := filepath.Join(s.home, ".ssh", "config")
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // muda o arquivo, e não troca o link
	}
	line := `Include "` + s.sshConfig() + `"` + "\n"
	mode := fs.FileMode(0o600)
	was, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
	case err != nil:
		return err
	case strings.Contains(string(was), line):
		return nil
	default:
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
	}
	return replace(path, append([]byte("# Sandboxes ligadas ao editor (ra-editor).\n"+line+"\n"), was...), mode)
}

// replace grava o arquivo inteiro ou nada.
func replace(path string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ra-editor-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
