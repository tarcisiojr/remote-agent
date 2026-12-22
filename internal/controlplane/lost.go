package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/controlplane/provider"
)

const (
	// DefaultLostAfter é o padrão de Config.LostAfter.
	DefaultLostAfter = 2 * time.Minute
	// lostTimeout é o prazo de cada pergunta.
	lostTimeout = 10 * time.Second
	// lostFailures é quantas falhas encerram a rodada: o provider está fora do ar.
	lostFailures = 3
)

// finding é o que o provider disse de uma sandbox que deveria estar rodando.
type finding string

const (
	foundUp      finding = ""
	foundGone    finding = "gone"
	foundStopped finding = "stopped"
)

// absence é uma sandbox sem conexão.
type absence struct {
	version time.Time // UpdatedAt: se muda, a contagem recomeça
	since   time.Time
	last    finding // da conferência anterior
	// outage diz que ela já estava assim na primeira resposta do provider depois de
	// a plataforma subir.
	outage bool
}

// LostCheck procura as sandboxes que constam como rodando e cujo container foi
// removido ou parado por fora. Guarda o que viu entre as rodadas: o estado só
// muda quando duas conferências seguidas dizem a mesma coisa. Um provider que não
// responde não diz nada.
type LostCheck struct {
	s      *Service
	absent map[string]absence
	// missing é desde quando cada sandbox ligada falta no provider. Fica até ele a
	// achar, mesmo que ela conecte: a de outro Docker continua ligada ao Relay.
	missing map[string]time.Time
	// unanswered são as que já estavam ligadas na primeira rodada e sobre as quais
	// o provider ainda não respondeu, com a hora dela: nem conectadas provam algo.
	unanswered map[string]time.Time
	started    bool
	from       string // a sandbox em que a rodada anterior parou, por falhas
	elsewhere  bool   // já se avisou que todas sumiram, com os volumes
}

// NewLostCheck começa a procura.
func (s *Service) NewLostCheck() *LostCheck { return &LostCheck{s: s, absent: map[string]absence{}} }

// WatchLost faz uma rodada agora e outra a cada interval, até ctx terminar.
func (s *Service) WatchLost(ctx context.Context, interval time.Duration) {
	check := s.NewLostCheck()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.routineDone(ctx, RoutineLost, "conferência das sandboxes sem conexão falhou", check.Round(ctx))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Round confere as sandboxes rodando sem conexão há mais de LostAfter. A primeira
// rodada confere todas: não se sabe o que houve com o control plane desligado.
func (c *LostCheck) Round(ctx context.Context) error {
	// As sandboxes antes das conexões: a que conectar no meio conta como conectada.
	list, err := c.s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return err
	}
	connected, relayErr := c.connected(ctx)
	errs := []error{relayErr}
	now, failures, stoppedAt := c.s.now(), 0, ""
	var present []Sandbox // as que o provider ou o Relay viram
	next := make(map[string]absence, len(c.absent))
	missing := make(map[string]time.Time, len(c.missing))
	unanswered := make(map[string]time.Time, len(c.unanswered))
	var gone []Sandbox
	strays := 0  // as conectadas que o provider não acha
	waiting := 0 // as que ainda não se sabe se existem
	for _, sb := range c.resumeOrder(list) {
		if sb.State != StateRunning {
			continue
		}
		since, isMissing := c.missing[sb.ID]
		first, unknown := c.unanswered[sb.ID]
		if !c.started {
			first, unknown = now, true
		}
		if connected[sb.ID] && c.started {
			if (isMissing || unknown) && failures == lostFailures {
				stoppedAt = cmp.Or(stoppedAt, sb.ID)
			} else if isMissing || unknown {
				found, err := c.ask(ctx, sb)
				switch {
				case err != nil:
					failures++
					errs = append(errs, fmt.Errorf("%s: %w", sb.ID, err))
				case found == foundGone && !isMissing:
					since, isMissing, unknown = first, true, false
				default:
					isMissing, unknown = found == foundGone, false
				}
			}
			switch {
			case unknown:
				unanswered[sb.ID] = first
				waiting++
			case isMissing:
				missing[sb.ID] = since
				strays++
			default:
				present = append(present, sb)
			}
			continue
		}
		seen, ok := c.absent[sb.ID]
		if !ok || !seen.version.Equal(sb.UpdatedAt) {
			seen = absence{version: sb.UpdatedAt, since: now}
		}
		// Sem o Relay, não se sabe quem está sem conexão: só segue quem já era suspeita.
		due := !c.started || seen.last != foundUp || relayErr == nil && now.Sub(seen.since) >= c.s.cfg.LostAfter
		if due && failures == lostFailures {
			stoppedAt = cmp.Or(stoppedAt, sb.ID)
			due = false
		}
		if due {
			found, err := c.ask(ctx, sb)
			confirmed := err == nil && found == seen.last
			if err == nil {
				seen.outage = found != foundUp && (seen.outage || unknown)
			}
			unknown = unknown && err != nil
			switch {
			case err != nil:
			case found == foundGone:
				if !isMissing {
					since, isMissing = seen.since, true
				}
				if confirmed {
					gone = append(gone, sb)
				}
			default:
				isMissing = false
				present = append(present, sb)
				if found == foundStopped && confirmed {
					if err = c.s.stoppedOutside(ctx, sb, seen.outage); err == nil {
						continue
					}
				}
			}
			if err != nil {
				found = foundUp
				failures++
				errs = append(errs, fmt.Errorf("%s: %w", sb.ID, err))
			}
			seen.last = found
			if err != nil || found == foundGone && !confirmed {
				waiting++
			}
		} else {
			waiting++
		}
		next[sb.ID] = seen
		if isMissing {
			missing[sb.ID] = since
		}
		if unknown {
			unanswered[sb.ID] = first
		}
	}
	c.missing, c.unanswered = missing, unanswered
	errs = append(errs, c.lose(ctx, gone, present, waiting, strays, next))
	c.absent, c.started, c.from = next, true, stoppedAt
	return errors.Join(errs...)
}

// resumeOrder começa pela sandbox em que a rodada anterior parou: as que sempre
// falham não escondem as outras.
func (c *LostCheck) resumeOrder(list []Sandbox) []Sandbox {
	i := slices.IndexFunc(list, func(sb Sandbox) bool { return sb.ID == c.from })
	if i <= 0 {
		return list
	}
	return slices.Concat(list[i:], list[:i])
}

// errElsewhere é o sinal de que a plataforma olha para o lugar errado.
var errElsewhere = errors.New("nenhuma sandbox ligada existe no provider, nem os volumes delas: a plataforma pode estar ligada a outro Docker ou a outro cluster. Nenhuma foi marcada como perdida")

// lose registra as que sumiram, e tira de next as que mudaram de estado. present
// são as que foram vistas; waiting, quantas faltam conferir; strays, as conectadas
// que o provider não acha. Se todas somem com os volumes, é mais provável que o
// provider seja outro: ninguém deve ser levado a apagá-las. Uma criada depois do
// primeiro sumiço existiria também no provider errado, e não prova nada, nem com os
// volumes dela.
func (c *LostCheck) lose(ctx context.Context, gone []Sandbox, present []Sandbox, waiting, strays int, next map[string]absence) error {
	var errs []error
	losses := make(map[string]Loss, len(gone))
	first := c.s.now() // de quando é o sumiço mais antigo
	for _, since := range c.missing {
		if since.Before(first) {
			first = since
		}
	}
	for _, sb := range gone {
		if len(errs) == lostFailures {
			continue // espera a próxima rodada, como está
		}
		loss, err := c.findLoss(ctx, sb)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sb.ID, err))
			next[sb.ID] = absence{version: sb.UpdatedAt, since: next[sb.ID].since, outage: next[sb.ID].outage}
			continue
		}
		losses[sb.ID] = loss
		if loss != LossWorkspace {
			present = append(present, sb)
		}
	}
	if slices.ContainsFunc(present, func(sb Sandbox) bool { return sb.CreatedAt.Before(first) }) {
		c.elsewhere = false
	} else if len(gone) > 0 && len(gone)+waiting+strays > 1 {
		if len(losses) < len(gone) || waiting > 0 {
			return errors.Join(errs...) // as outras dizem na próxima rodada
		}
		if !c.elsewhere {
			c.elsewhere = true
			c.s.Audit(ctx, platformUser, "sandbox.lost_all", "", fmt.Sprintf("sandboxes=%d", len(gone)))
		}
		return errors.Join(append(errs, errElsewhere)...)
	}
	for _, sb := range gone {
		loss, ok := losses[sb.ID]
		if !ok {
			continue
		}
		if err := c.s.lose(ctx, sb, loss, next[sb.ID].outage); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sb.ID, err))
			continue
		}
		delete(next, sb.ID)
	}
	return errors.Join(errs...)
}

func (c *LostCheck) connected(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	if c.s.live == nil {
		return out, nil
	}
	live, err := c.s.live.List(ctx)
	for _, l := range live {
		out[l.ID] = true
	}
	return out, err
}

// findLoss é a do serviço, com o prazo de cada pergunta: um volume que não
// responde não pode prender a rodada.
func (c *LostCheck) findLoss(ctx context.Context, sb Sandbox) (Loss, error) {
	ctx, cancel := context.WithTimeout(ctx, lostTimeout)
	defer cancel()
	return c.s.findLoss(ctx, sb)
}

func (c *LostCheck) ask(ctx context.Context, sb Sandbox) (finding, error) {
	ctx, cancel := context.WithTimeout(ctx, lostTimeout)
	defer cancel()
	stopped, err := c.s.prov.Stopped(ctx, sb.ProviderRef)
	switch {
	case errors.Is(err, provider.ErrNotFound):
		return foundGone, nil
	case err != nil:
		return foundUp, err
	case stopped:
		return foundStopped, nil
	}
	return foundUp, nil
}

// lose marca como perdida a sandbox que não existe mais. outage diz que ela sumiu
// enquanto a plataforma estava fora do ar.
func (s *Service) lose(ctx context.Context, sb Sandbox, loss Loss, outage bool) error {
	next, err := Transition(sb.State, EventLost)
	if err != nil {
		return err
	}
	changed, err := s.ifUnchanged(ctx, sb, func() error {
		if err := s.endAtLastBeat(ctx, sb, outage); err != nil {
			return err
		}
		return s.store.UpdateSandbox(ctx, sb.ID, sb.State, next, "", s.withReplaced(ctx, sb, &LossError{Loss: loss}).Error())
	})
	if changed {
		s.Decided(ctx, DecisionLost, "sandbox.lost", sb.ID, "perdido="+string(loss))
	}
	return err
}

// stoppedOutside passa a suspensa a sandbox desligada por fora. Passa por
// suspending, como quem suspende: ninguém perguntou pelo trabalho não enviado, e
// é lá que ele fica como "não se sabe".
func (s *Service) stoppedOutside(ctx context.Context, sb Sandbox, outage bool) error {
	changed, err := s.ifUnchanged(ctx, sb, func() error {
		if err := s.endAtLastBeat(ctx, sb, outage); err != nil {
			return err
		}
		if err := s.store.UpdateSandbox(ctx, sb.ID, sb.State, StateSuspending, "", ""); err != nil {
			return err
		}
		return s.store.UpdateSandbox(ctx, sb.ID, StateSuspending, StateSuspended, "", "")
	})
	if changed {
		s.Decided(ctx, DecisionStopped, "sandbox.stopped_outside", sb.ID, "")
	}
	return err
}

// ifUnchanged roda change se ninguém mexeu na sandbox desde que ela foi lida.
// Quem a suspendeu, retomou ou apagou enquanto se perguntava ao provider ganha.
func (s *Service) ifUnchanged(ctx context.Context, sb Sandbox, change func() error) (bool, error) {
	now, err := s.store.GetSandbox(ctx, sb.ID)
	if err == nil && (now.State != sb.State || !now.UpdatedAt.Equal(sb.UpdatedAt)) {
		return false, nil
	}
	if err == nil {
		err = change()
	}
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
