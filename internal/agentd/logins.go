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

// ErrOtherLogin recusa apagar um login que já é de outra conta.
var ErrOtherLogin = errors.New("o login guardado é de outra conta")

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
	return root.RemoveAll(place)
}

// savedLogin lê o login do agente; nil, não há nenhum. place é o que se apaga para tirá-lo: o
// arquivo ou, com Odd, o primeiro pedaço do caminho que não é o que deveria. Um link não é
// seguido: ele pode levar a um lugar aqui e a outro na sandbox, onde a pasta fica noutro
// endereço. O arquivo que existe e não se deixa ler é um erro, e não uma troca de conta.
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
	if err != nil {
		return nil, "", err
	}
	account, found := a.LoginAccount(data)
	if !found {
		return nil, "", nil
	}
	return &protocol.SavedLogin{Agent: a.ID(), Account: account}, place, nil
}
