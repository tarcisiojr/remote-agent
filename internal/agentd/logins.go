package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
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
		name := a.LoginFile()
		if name == "" {
			continue
		}
		data, err := readLogin(root, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		account, found := "", true // o que não se deixa ler não passa por falta de login
		if err == nil {
			account, found = a.LoginAccount(data)
		}
		if found {
			logins = append(logins, protocol.SavedLogin{Agent: a.ID(), Account: account})
		}
	}
	return json.NewEncoder(out).Encode(logins)
}

// readLogin lê um arquivo de login. Um link no caminho é recusado: ele pode levar a um lugar
// aqui e a outro na sandbox, onde a pasta fica noutro endereço.
func readLogin(root *os.Root, name string) ([]byte, error) {
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("a pasta do login não é uma pasta")
		}
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > protocol.MaxProfileSize {
		return nil, errors.New("o login não é um arquivo comum")
	}
	return readSaved(path.Join(root.Name(), name))
}
