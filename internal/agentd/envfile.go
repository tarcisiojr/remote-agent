package agentd

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// EnvFile guarda as variáveis que a pessoa salvou depois de a sandbox ligar,
// num arquivo que o shell carrega ("set -a; . arquivo; set +a"). As que já
// existiam na criação estão no ambiente das sessões. Só este processo escreve
// nele; o conteúdo vem da memória, então começa vazio a cada início.
type EnvFile struct {
	Path string

	mu   sync.Mutex
	vars map[string]string
}

// Reset apaga o arquivo da execução anterior: na nova, o ambiente já tem tudo.
func (f *EnvFile) Reset() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vars = nil
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Set grava a variável; unset a apaga.
func (f *EnvFile) Set(name, value string, unset bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.vars == nil {
		f.vars = map[string]string{}
	}
	if unset {
		delete(f.vars, name)
	} else {
		f.vars[name] = value
	}
	return f.write()
}

// LoadCommand é o que o agente roda para ter as variáveis no shell.
func (f *EnvFile) LoadCommand() string {
	return "set -a; . " + shellQuote(f.Path) + "; set +a"
}

func (f *EnvFile) write() error {
	names := make([]string, 0, len(f.vars))
	for name := range f.vars {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("# Variáveis salvas pela pessoa depois de a sandbox ligar. Gerado pelo agentd.\n")
	for _, name := range names {
		b.WriteString("export " + name + "=" + shellQuote(f.vars[name]) + "\n")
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
