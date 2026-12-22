package scm

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"time"
)

// ErrNoDefaultBranch indica que o servidor não disse qual é o branch padrão.
var ErrNoDefaultBranch = errors.New("o servidor de código não disse qual é o branch padrão")

// defaultBranchTTL é por quanto tempo o branch padrão vale sem perguntar de novo.
const defaultBranchTTL = 5 * time.Minute

// DefaultBranches lembra o branch padrão de cada repositório, para não perguntar
// ao servidor a cada push.
type DefaultBranches struct {
	now func() time.Time

	mu    sync.Mutex
	known map[string]knownBranch
}

type knownBranch struct {
	name  string
	until time.Time
}

// NewDefaultBranches cria a memória vazia; now é o relógio.
func NewDefaultBranches(now func() time.Time) *DefaultBranches {
	return &DefaultBranches{now: now, known: map[string]knownBranch{}}
}

// Get devolve o branch padrão, ou vazio se o repositório não tem nenhum. O que
// venceu não serve nem com o servidor fora do ar: quem protege o branch recusa.
func (d *DefaultBranches) Get(ctx context.Context, c Client, base, token, project string) (string, error) {
	key := NormalizeBaseURL(base) + "/" + strings.ToLower(project)
	now := d.now()
	d.mu.Lock()
	b, ok := d.known[key]
	d.mu.Unlock()
	if ok && now.Before(b.until) {
		return b.name, nil
	}
	name, err := c.DefaultBranch(ctx, base, token, project)
	// O repositório vazio ganha o branch padrão no primeiro push: isso não se guarda.
	if err != nil || name == "" {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	maps.DeleteFunc(d.known, func(_ string, b knownBranch) bool { return !now.Before(b.until) })
	d.known[key] = knownBranch{name, now.Add(defaultBranchTTL)}
	return name, nil
}
