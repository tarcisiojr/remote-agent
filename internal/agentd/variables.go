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
	// sessionPatience é quanto uma sessão espera para abrir.
	sessionPatience = 3 * time.Second
	// sessionAgain é por quanto tempo as sessões seguintes nem esperam, depois de uma falha.
	sessionAgain = 5 * time.Second
)

// Variables busca na plataforma as variáveis que a sandbox recebe agora. O ambiente do
// container não serve: ele é o de quando a sandbox foi criada, e uma suspensa voltaria
// com o que já não vale. O que um processo aberto já leu fica com ele.
type Variables struct {
	RelayURL string
	RelayCA  string
	Identity *Identity
	// File entrega às sessões o que mudou depois da partida. Os nomes de File.Keep não
	// mudam.
	File *EnvFile
	// Initial são os nomes que vieram no ambiente do container (AGENTD_USER_ENV): o que
	// não vale mais sai dele. O valor que a imagem lhes dava não chegou aqui.
	Initial []string
	Log     *slog.Logger
	Backoff Backoff
	// Patience troca as esperas da preparação e das sessões; zero as mantém.
	Patience time.Duration

	retry sync.Mutex // preso enquanto há tentativas em segundo plano

	mu      sync.Mutex // guarda o que segue
	life    context.Context
	started bool
	// asked numera as buscas, e applied é a mais nova que valeu: uma resposta atrasada não
	// desfaz a seguinte.
	asked, applied int
	current        map[string]string // o que a última busca trouxe
	team           []string          // as de current que são do time
	original       map[string]string // o que a imagem definia, das que trocamos
	unseen         map[string]bool   // as que mudaram e Refresh ainda não contou
	withheld       bool              // as do time saíram porque a última busca falhou
	failed         time.Time         // quando uma sessão esperou em vão
}

// Start aplica as variáveis antes da preparação e das primeiras sessões. Se a plataforma
// não responder, a sandbox segue só com as que vieram no container, e as tentativas
// continuam em segundo plano.
func (v *Variables) Start(ctx context.Context) {
	first, cancel := context.WithTimeout(ctx, cmp.Or(v.Patience, variablesPatience))
	defer cancel()
	err := v.refresh(first)
	for retryVariables(first, err) {
		v.sleep(first)
		err = v.refresh(first)
	}
	v.mu.Lock()
	v.started, v.life, v.unseen = true, ctx, nil
	v.mu.Unlock()
	if err != nil && !errors.Is(err, errNotServed) {
		v.Log.Warn("variáveis de time e de repositório não carregadas; vou tentar de novo", "erro", err)
		v.keepTrying(ctx)
	}
}

// Refresh busca as variáveis de agora e devolve o nome das que chegaram ou mudaram desde a
// última vez. Se falhar, continua tentando em segundo plano: uma pode ter deixado de valer.
func (v *Variables) Refresh(ctx context.Context) ([]string, error) {
	if err := v.refresh(ctx); err != nil {
		if retryVariables(ctx, err) {
			v.keepTrying(ctx)
		}
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	changed := slices.Sorted(maps.Keys(v.unseen))
	v.unseen = nil
	return changed, nil
}

// BeforeSession confere as variáveis antes de uma sessão abrir: o aviso de que uma deixou
// de valer pode ter se perdido. Sem resposta em pouco tempo, tira as do time, que talvez
// não valham mais, e missing diz que a sessão abre sem elas. Elas voltam quando a
// plataforma responder. Só não abre, com erro, se nem tirá-las foi possível.
func (v *Variables) BeforeSession(ctx context.Context) (missing bool, err error) {
	v.mu.Lock()
	ask := time.Since(v.failed) > sessionAgain
	v.mu.Unlock()
	if ask {
		short, cancel := context.WithTimeout(ctx, cmp.Or(v.Patience, sessionPatience))
		err = v.refresh(short)
		cancel()
		if err == nil {
			return false, nil
		}
		v.Log.Warn("variáveis não conferidas antes de abrir a sessão", "erro", err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if ask && !errors.Is(err, errNotServed) {
		v.failed = time.Now()
		if v.life != nil {
			v.keepTrying(v.life)
		}
	}
	if err := v.withhold(); err != nil {
		return false, err
	}
	return v.withheld || v.current == nil && !errors.Is(err, errNotServed), nil
}

// withhold tira as do time. As buscas já feitas deixam de contar: podem ser de antes de
// uma saída.
func (v *Variables) withhold() error {
	v.applied = v.asked
	if len(v.team) == 0 {
		return nil
	}
	next := maps.Clone(v.current)
	for _, name := range v.team {
		delete(next, name)
	}
	if err := v.apply(protocol.Variables{Values: next}); err != nil {
		return err
	}
	v.withheld = true
	return nil
}

func (v *Variables) keepTrying(ctx context.Context) {
	if !v.retry.TryLock() {
		return
	}
	go func() {
		defer v.retry.Unlock()
		for err := errors.New("ainda não"); retryVariables(ctx, err); {
			v.sleep(ctx)
			err = v.refresh(ctx)
		}
	}()
}

func retryVariables(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && !errors.Is(err, errNotServed)
}

func (v *Variables) sleep(ctx context.Context) {
	v.mu.Lock()
	wait := v.Backoff.Next()
	v.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}

// refresh busca e aplica. Se outra busca mais nova terminou antes, pergunta de novo.
func (v *Variables) refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, variablesTimeout)
	defer cancel()
	for {
		v.mu.Lock()
		v.asked++
		turn := v.asked
		v.mu.Unlock()
		got, err := v.fetch(ctx)
		if err != nil {
			return err
		}
		if done, err := v.accept(turn, got); done {
			return err
		}
	}
}

func (v *Variables) accept(turn int, got protocol.Variables) (done bool, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if turn <= v.applied {
		return false, nil
	}
	if err := v.apply(got); err != nil {
		return true, err
	}
	v.Backoff.Reset()
	v.applied, v.failed, v.withheld = turn, time.Time{}, false
	return true, nil
}

func (v *Variables) fetch(ctx context.Context) (protocol.Variables, error) {
	data, err := platformRoute{v.RelayURL, v.RelayCA, v.Identity, protocol.AgentVariablesPath, protocol.MaxVariablesSize, "as variáveis"}.call(ctx, http.MethodGet, nil)
	if err != nil {
		return protocol.Variables{}, err
	}
	var got protocol.Variables
	if json.Unmarshal(data, &got) != nil || got.Check() != nil { // sem o erro, que citaria um valor
		return protocol.Variables{}, errors.New("a plataforma mandou variáveis que não entendo")
	}
	return got, nil
}

// apply deixa a sandbox com estas variáveis: o ambiente do agentd, que a preparação e o
// tmux herdam, e o arquivo, que as sessões novas carregam. A que sai volta a ser a que a
// imagem definia, se ela definia uma.
func (v *Variables) apply(got protocol.Variables) error {
	next := maps.Clone(got.Values)
	for _, name := range v.File.Keep {
		delete(next, name)
	}
	had := slices.Collect(maps.Keys(v.current))
	if v.current == nil {
		had = slices.DeleteFunc(slices.Clone(v.Initial), v.File.keeps)
	}
	set, changed := map[string]string{}, []string{}
	for name, value := range next {
		old, known := v.current[name]
		if !known {
			env, defined := os.LookupEnv(name)
			if defined && !slices.Contains(v.Initial, name) {
				if v.original == nil {
					v.original = map[string]string{}
				}
				v.original[name] = env
			}
			if v.current == nil {
				old, known = env, defined
			}
		}
		if !known || old != value {
			set[name] = value
			changed = append(changed, name)
		}
	}
	gone := []string{}
	for _, name := range had {
		if _, stays := next[name]; stays {
			continue
		}
		if value, ok := v.original[name]; ok {
			set[name] = value
		} else {
			gone = append(gone, name)
		}
	}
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
		return fmt.Errorf("aplicando as variáveis: %w", err)
	}
	v.current, v.team = next, got.Team
	if v.unseen == nil {
		v.unseen = map[string]bool{}
	}
	for _, name := range changed {
		v.unseen[name] = true
	}
	return nil
}
