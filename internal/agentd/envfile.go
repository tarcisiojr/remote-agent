package agentd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// EnvFile guarda as variáveis que mudaram depois de a sandbox ligar, num arquivo que o
// shell carrega ("set -a; . arquivo; set +a"). As que já existiam na criação estão no
// ambiente das sessões. Só este processo escreve nele; o conteúdo vem da memória, então
// começa vazio a cada início.
type EnvFile struct {
	Path string
	// Keep são variáveis que o agentd definiu e que nenhuma outra troca.
	Keep []string

	mu   sync.Mutex
	vars map[string]string
	gone map[string]bool
}

// Reset apaga o arquivo da execução anterior: na nova, o ambiente já tem tudo.
func (f *EnvFile) Reset() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vars, f.gone = nil, nil
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (f *EnvFile) keeps(name string) bool { return slices.Contains(f.Keep, name) }

// Set grava a variável; unset a apaga.
func (f *EnvFile) Set(name, value string, unset bool) error {
	if f.keeps(name) {
		return fmt.Errorf("a plataforma já define %s nesta sandbox, e o valor da pessoa não vale", name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.vars == nil {
		f.vars = map[string]string{}
	}
	if unset {
		delete(f.vars, name)
	} else {
		f.vars[name] = value
		delete(f.gone, name)
	}
	return f.write()
}

// Update grava as variáveis de set e tira as de gone, também do shell que carregar o
// arquivo: elas podem ter vindo no ambiente dele.
func (f *EnvFile) Update(set map[string]string, gone []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.vars == nil {
		f.vars = map[string]string{}
	}
	if f.gone == nil {
		f.gone = map[string]bool{}
	}
	for _, name := range gone {
		delete(f.vars, name)
		f.gone[name] = true
	}
	for name, value := range set {
		delete(f.gone, name)
		f.vars[name] = value
	}
	return f.write()
}

// Load põe à frente da linha de um agente a leitura do arquivo, se ele existe: uma
// sessão nova abre com as variáveis de agora, e não com as da partida.
func (f *EnvFile) Load(line string) string {
	path := shellQuote(f.Path)
	return "[ ! -r " + path + " ] || . " + path + "; " + line
}

// LoadCommand é o que o agente roda para ter as variáveis no shell.
func (f *EnvFile) LoadCommand() string {
	return "set -a; . " + shellQuote(f.Path) + "; set +a"
}

func (f *EnvFile) write() error {
	names := slices.Sorted(maps.Keys(f.vars))
	var b strings.Builder
	b.WriteString("# Variáveis que mudaram depois de a sandbox ligar. Gerado pelo agentd.\n")
	for _, name := range names {
		b.WriteString("export " + name + "=" + shellQuote(f.vars[name]) + "\n")
	}
	for _, name := range slices.Sorted(maps.Keys(f.gone)) {
		b.WriteString("unset " + name + "\n")
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}

// shellQuote põe o texto entre aspas simples, que o shell não interpreta.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
