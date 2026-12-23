package agentd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

const (
	variablesTimeout = 8 * time.Second
	// variablesPatience é quanto a preparação espera pelas variáveis, ao todo.
	variablesPatience = 10 * time.Second
)

// Variables busca na plataforma as variáveis que a sandbox recebe agora. O ambiente do
// container não serve: ele é o de quando a sandbox foi criada, e uma suspensa voltaria
// com o que já não vale. O que um processo aberto já leu fica com ele.
type Variables struct {
	RelayURL string
	RelayCA  string
	Identity *Identity
	// File entrega às sessões o que mudou depois da partida.
	File *EnvFile
	// Initial são os nomes que vieram no ambiente do container (AGENTD_USER_ENV): o que
	// não vale mais sai dele.
	Initial []string
	// Keep são variáveis que o agentd definiu e que nenhuma outra troca.
	Keep    []string
	Log     *slog.Logger
	Backoff Backoff
	// Patience troca variablesPatience; zero o mantém.
	Patience time.Duration

	mu      sync.Mutex // uma busca por vez
	started bool
	current map[string]string // o que a última busca trouxe
	retry   sync.Mutex        // preso enquanto há tentativas em segundo plano
}

// Start aplica as variáveis antes da preparação e das primeiras sessões. Se a plataforma
// não responder, a sandbox segue só com as que vieram no container, e as tentativas
// continuam em segundo plano.
func (v *Variables) Start(ctx context.Context) {
	first, cancel := context.WithTimeout(ctx, cmp.Or(v.Patience, variablesPatience))
	defer cancel()
	_, err := v.refresh(first)
	for retryVariables(first, err) {
		v.sleep(first)
		_, err = v.refresh(first)
	}
	v.mu.Lock()
	v.started = true
	v.mu.Unlock()
	if err != nil && !errors.Is(err, errNotServed) {
		v.Log.Warn("variáveis de time e de repositório não carregadas; vou tentar de novo", "erro", err)
		v.keepTrying(ctx)
	}
}

// Refresh busca as variáveis de agora e devolve o nome das que chegaram ou mudaram. Se
// falhar, continua tentando em segundo plano: uma pode ter deixado de valer.
func (v *Variables) Refresh(ctx context.Context) ([]string, error) {
	changed, err := v.refresh(ctx)
	if retryVariables(ctx, err) {
		v.keepTrying(ctx)
	}
	return changed, err
}

func (v *Variables) keepTrying(ctx context.Context) {
	if !v.retry.TryLock() {
		return
	}
	go func() {
		defer v.retry.Unlock()
		for err := errors.New("ainda não"); retryVariables(ctx, err); {
			v.sleep(ctx)
			_, err = v.refresh(ctx)
		}
	}()
}

func retryVariables(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && !errors.Is(err, errNotServed)
}

func (v *Variables) sleep(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(v.Backoff.Next()):
	}
}

func (v *Variables) refresh(ctx context.Context) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, variablesTimeout)
	defer cancel()
	data, err := platformRoute{v.RelayURL, v.RelayCA, v.Identity, protocol.AgentVariablesPath, protocol.MaxVariablesSize, "as variáveis"}.call(ctx, http.MethodGet, nil)
	if err != nil {
		return nil, err
	}
	var got protocol.Variables
	if json.Unmarshal(data, &got) != nil || got.Check() != nil { // sem o erro, que citaria um valor
		return nil, errors.New("a plataforma mandou variáveis que não entendo")
	}
	v.Backoff.Reset()
	return v.apply(got.Values)
}

// apply deixa a sandbox com estas variáveis: o ambiente do agentd, que a preparação e o
// tmux herdam, e o arquivo, que as sessões novas carregam.
func (v *Variables) apply(values map[string]string) ([]string, error) {
	next := maps.Clone(values)
	for _, name := range v.Keep {
		delete(next, name)
	}
	had := slices.Collect(maps.Keys(v.current))
	if v.current == nil {
		had = slices.DeleteFunc(slices.Clone(v.Initial), func(name string) bool { return slices.Contains(v.Keep, name) })
	}
	set, names := map[string]string{}, []string{}
	for name, value := range next {
		old, known := v.current[name]
		if !known && v.current == nil {
			old, known = os.LookupEnv(name)
		}
		if !known || old != value {
			set[name] = value
			names = append(names, name)
		}
	}
	gone := slices.DeleteFunc(had, func(name string) bool { _, stays := next[name]; return stays })
	var errs []error
	for name, value := range set {
		errs = append(errs, os.Setenv(name, value))
	}
	for _, name := range gone {
		errs = append(errs, os.Unsetenv(name))
	}
	// Antes das primeiras sessões, o ambiente basta.
	if v.started && len(set)+len(gone) > 0 {
		errs = append(errs, v.File.Update(set, gone))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("aplicando as variáveis: %w", err)
	}
	v.current = next
	slices.Sort(names)
	return names, nil
}
