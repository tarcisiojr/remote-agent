// Package health diz se o control plane pode atender: confere as dependências
// com prazo curto e guarda a resposta por alguns segundos, para que muitas
// consultas não virem carga sobre elas.
package health

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Estados do control plane e de cada dependência.
const (
	OK = "ok"
	// Degraded: algo opcional está fora. A interface abre e explica.
	Degraded = "degraded"
	// Unavailable: falta algo sem o qual nada funciona.
	Unavailable = "unavailable"
)

const (
	defaultTimeout = 2 * time.Second
	defaultTTL     = 5 * time.Second
)

// Check é a conferência de uma dependência.
type Check struct {
	Name string
	// Required tira o control plane do ar enquanto a dependência falhar.
	Required bool
	Probe    func(ctx context.Context) error
}

// Report é o resultado. Ele vai a quem não está logado: só tem nomes e estados,
// e o motivo de cada falha fica nos registros.
type Report struct {
	Status string `json:"status"`
	// Role é o papel desta réplica, onde há reserva.
	Role   string            `json:"role,omitempty"`
	Checks map[string]string `json:"checks"`
}

// Checker confere as dependências.
type Checker struct {
	Timeout time.Duration // prazo de cada conferência
	TTL     time.Duration // por quanto tempo o resultado vale
	Role    string        // vai em Report.Role

	checks []*running
	log    *slog.Logger
	mu     sync.Mutex
	last   Report
	at     time.Time
}

// running é uma conferência e o que se sabe dela.
type running struct {
	Check
	busy   chan struct{} // cheio enquanto uma conferência não volta
	failed bool
}

// New cria o Checker.
func New(log *slog.Logger, checks ...Check) *Checker {
	c := &Checker{Timeout: defaultTimeout, TTL: defaultTTL, log: log}
	for _, check := range checks {
		c.checks = append(c.checks, &running{Check: check, busy: make(chan struct{}, 1)})
	}
	return c
}

// Report confere tudo ao mesmo tempo, ou devolve o resultado recente. Quem chega
// durante uma conferência espera por ela.
func (c *Checker) Report() Report {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < c.TTL {
		return c.last
	}
	errs := make([]error, len(c.checks))
	var wg sync.WaitGroup
	for i, check := range c.checks {
		wg.Go(func() { errs[i] = check.run(c.Timeout) })
	}
	wg.Wait()
	report := Report{Status: OK, Role: c.Role, Checks: map[string]string{}}
	for i, check := range c.checks {
		c.note(check, errs[i])
		switch {
		case errs[i] == nil:
			report.Checks[check.Name] = OK
		case check.Required:
			report.Checks[check.Name], report.Status = Unavailable, Unavailable
		default:
			report.Checks[check.Name] = Unavailable
			if report.Status == OK {
				report.Status = Degraded
			}
		}
	}
	c.last, c.at = report, time.Now()
	return report
}

// note registra só a mudança: uma dependência fora não enche os registros.
func (c *Checker) note(check *running, err error) {
	switch {
	case err != nil && !check.failed:
		c.log.Warn("dependência fora do ar", "dependencia", check.Name, "erro", err)
	case err == nil && check.failed:
		c.log.Info("dependência de volta", "dependencia", check.Name)
	}
	check.failed = err != nil
}

var errStuck = errors.New("a conferência anterior ainda não terminou")

// run confere dentro do prazo, mesmo que a dependência ignore o contexto. A que
// ficou presa não ganha outra conferência até voltar.
func (r *running) run(timeout time.Duration) error {
	select {
	case r.busy <- struct{}{}:
	default:
		return errStuck
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		err := r.Probe(ctx)
		// Libera antes de responder: quem confere em seguida não a acha presa.
		<-r.busy
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
