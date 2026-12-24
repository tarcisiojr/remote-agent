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
	"syscall"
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

var namePattern = regexp.MustCompile(`^ra-sbx-[a-z0-9][a-z0-9-]{0,58}$`)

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

// all são os acessos guardados, por nome, e o que impediu de ler os outros: um arquivo ruim não
// trava os demais.
func (s store) all() (good []access, bad []error) {
	files, _ := filepath.Glob(filepath.Join(s.dir(), "ra-*.json")) // o padrão é fixo
	for _, file := range files {
		if a, err := s.get(strings.TrimSuffix(filepath.Base(file), ".json")); err != nil {
			bad = append(bad, err)
		} else {
			good = append(good, a)
		}
	}
	return good, bad
}

// locked faz change com a pasta só deste programa: outro ra-editor espera, para nenhum
// regravar a configuração sem o acesso que o outro acabou de guardar.
func (s store) locked(change func() error) error {
	if err := os.MkdirAll(s.dir(), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.dir(), 0o700); err != nil { // já podia existir, mais aberta
		return err
	}
	lock, err := os.OpenFile(filepath.Join(s.dir(), ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // solta a trava
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return change()
}

// prepare grava tudo o que não depende do acesso novo, para o código não ser gasto à toa.
func (s store) prepare(exe string) error {
	return s.locked(func() error { return errors.Join(s.writeSSH(exe), s.include()) })
}

func (s store) put(a access, exe string) error {
	return s.locked(func() error {
		data, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if err := replace(s.file(a.Name), data, 0o600); err != nil {
			return err
		}
		return s.writeSSH(exe)
	})
}

// remove apaga o acesso, a não ser que outro tenha entrado no lugar dele.
func (s store) remove(old access, exe string) error {
	return s.locked(func() error {
		if now, err := s.get(old.Name); err == nil && now.Token != old.Token {
			return nil
		}
		if err := os.Remove(s.file(old.Name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return s.writeSSH(exe)
	})
}

// hostConfig é o que o ssh usa em cada sandbox. Ela é hostil: não recebe chave, senha, agente
// de chaves nem a tela da pessoa, e não vai ao known_hosts, porque a chave dela não prova nada.
// Quem diz com qual sandbox se fala é a plataforma, pelo TLS. Este arquivo vem antes do resto
// da configuração da pessoa, e no ssh vale o primeiro valor. As opções que se somam não têm
// como ser desfeitas daqui: quem as recusa é config.go.
//
// O bloco vale para toda sandbox, ligada ou não: sem ele, o ssh procuraria no DNS o nome da que
// acabou, com as opções que a pessoa usa para os outros endereços.
const protections = `Host ra-sbx-*
  User dev
  ProxyCommand %s proxy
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
  RemoteCommand none
  GSSAPIAuthentication no
  HostbasedAuthentication no
  CanonicalizeHostname no
  ControlMaster no
  ControlPath none
  ControlPersist no
  UpdateHostKeys no
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  GlobalKnownHostsFile /dev/null
  LogLevel ERROR
  ServerAliveInterval 15
  ServerAliveCountMax 3
`

// hostConfig é o que cada acesso acrescenta, antes de protections.
const hostConfig = `Host %s
  HostName %s
  ProxyCommand %s

`

// proxyCommand é a linha com que o ssh chama este programa.
func proxyCommand(exe, name string) string { return proxyWord(exe) + " proxy " + name }

func (s store) writeSSH(exe string) error {
	all, _ := s.all()
	var b strings.Builder
	b.WriteString("# Gerado pelo ra-editor, que o reescreve a cada mudança.\n\n")
	for _, a := range all {
		fmt.Fprintf(&b, hostConfig, a.Name, a.Name, proxyCommand(exe, a.Name))
	}
	fmt.Fprintf(&b, protections, proxyWord(exe))
	return replace(s.sshConfig(), []byte(b.String()), 0o600)
}

// proxyWord escreve o caminho para o ProxyCommand: o ssh troca %, e o shell separa espaços.
func proxyWord(path string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(path, "%", "%%"), "'", `'\''`) + "'"
}

// personal é a configuração do ssh da pessoa.
func (s store) personal() string { return filepath.Join(s.home, ".ssh", "config") }

// include faz o ssh ler a configuração daqui, com uma linha no começo da configuração da
// pessoa: depois de um Host, ela só valeria nele.
func (s store) include() error {
	path := s.personal()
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
