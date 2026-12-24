package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
)

var (
	// ErrOtherLogin recusa apagar um login que já é de outra conta.
	ErrOtherLogin = errors.New("o login guardado é de outra conta")
	// ErrLoginNotOwned: o que está no lugar do login é de outro usuário, e quem roda não o apaga.
	ErrLoginNotOwned = errors.New("o login guardado é de outro usuário do sistema")
)

// RunLogins escreve em out, em JSON, de que conta é o login de cada agente guardado em dir.
// Quem o chama é a plataforma, num container à parte e com a pasta só para leitura: qualquer
// sandbox da pessoa pode ter escrito nela.
func RunLogins(dir string, out io.Writer) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	logins := []protocol.SavedLogin{}
	for _, a := range adapter.All() {
		login, _, err := savedLogin(root, a)
		if err != nil {
			return err
		}
		if login != nil {
			logins = append(logins, *login)
		}
	}
	return json.NewEncoder(out).Encode(logins)
}

// EraseLogin apaga de dir o login do agente se ele ainda é de account; senão, ErrOtherLogin.
// Confere e apaga no mesmo lugar: entre a tela e aqui, uma sandbox pode ter trocado o arquivo.
func EraseLogin(dir, agent, account string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	a, _ := adapter.ByID(agent)
	login, place, err := savedLogin(root, a)
	if err != nil || login == nil {
		return err
	}
	if login.Account != account {
		return ErrOtherLogin
	}
	openTo(root, place)
	err = removeLocked(root, place)
	if errors.Is(err, fs.ErrPermission) {
		return errors.Join(ErrLoginNotOwned, err)
	}
	return err
}

// openTo devolve ao dono o acesso às pastas acima de place. A de outro usuário fica como está,
// e quem diz se isso impediu é a remoção. Links não são seguidos.
func openTo(root *os.Root, place string) {
	parts := strings.Split(place, "/")
	for i := range parts {
		dir := path.Join(append([]string{"."}, parts[:i]...)...)
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		if info.Mode()&ownerAll != ownerAll {
			_ = root.Chmod(dir, info.Mode()|ownerAll)
		}
	}
}

// savedLogin lê o login do agente; nil, não há nenhum. place é o que se apaga para tirá-lo: o
// arquivo ou, com Odd, o primeiro pedaço do caminho que não é o que deveria. Um link não é
// seguido: ele pode levar a um lugar aqui e a outro na sandbox, onde a pasta fica noutro
// endereço. O que não dá permissão de leitura também é Odd: qualquer sandbox pode tirá-la, e
// uma falha deixaria a pessoa sem ter como sair dela. As outras falhas são erros.
func savedLogin(root *os.Root, a adapter.Adapter) (login *protocol.SavedLogin, place string, err error) {
	name := a.LoginFile()
	if name == "" {
		return nil, "", nil
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		place = path.Join(parts[:i+1]...)
		info, err := root.Lstat(place)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", nil
		}
		if errors.Is(err, fs.ErrPermission) {
			return &protocol.SavedLogin{Agent: a.ID(), Odd: true}, place, nil
		}
		if err != nil {
			return nil, "", err
		}
		fits := info.IsDir()
		if i == len(parts)-1 {
			fits = info.Mode().IsRegular() && info.Size() <= protocol.MaxProfileSize
		}
		if !fits {
			return &protocol.SavedLogin{Agent: a.ID(), Odd: true}, place, nil
		}
	}
	data, err := readSaved(path.Join(root.Name(), name))
	if errors.Is(err, fs.ErrPermission) {
		return &protocol.SavedLogin{Agent: a.ID(), Odd: true}, place, nil
	}
	if err != nil {
		return nil, "", err
	}
	account, found := a.LoginAccount(data)
	if !found {
		return nil, "", nil
	}
	return &protocol.SavedLogin{Agent: a.ID(), Account: account}, place, nil
}
