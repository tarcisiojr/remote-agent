package images

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

// compactLimit é quantas paradas seguidas sem o disco voltar a plataforma tenta sozinha.
const compactLimit = 2

// compactor é quem recupera o disco, se a instalação deixa.
func (s *Service) compactor() (provider.RegistryCompactor, bool) {
	c, ok := s.Provider.(provider.RegistryCompactor)
	return c, ok && c.CanCompact()
}

func (s *Service) needCompactor() error {
	if _, ok := s.compactor(); !ok {
		return fmt.Errorf("%w: para recuperar o disco por aqui, ligue registry.compact.enabled no chart", cp.ErrConflict)
	}
	return nil
}

// RequestCompact pede para parar o registry e recuperar o disco na próxima folga.
func (s *Service) RequestCompact(ctx context.Context, user cp.User) error {
	if err := cp.Authorize(user, cp.CleanImages, cp.OrgWide); err != nil {
		return err
	}
	if err := s.needCompactor(); err != nil {
		return err
	}
	at := s.now().UTC()
	_, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		if c.CompactAt != nil || c.StoppedAt != nil {
			return fmt.Errorf("%w: a recuperação do disco já foi pedida", cp.ErrConflict)
		}
		c.CompactAt = &at
		return nil
	})
	if err != nil {
		return err
	}
	s.Audit.Audit(ctx, user, "images.compact", "", "pedida")
	signal(s.cleanWoken)
	return nil
}

// compactDue diz se é hora: alguém pediu, ou há o que recuperar na hora marcada. Sozinha,
// a plataforma não para o registry com a limpeza desligada nem se não tem adiantado.
func (s *Service) compactDue(c cp.ImageCleanup) bool {
	if _, ok := s.compactor(); !ok {
		return false
	}
	if c.CompactAt != nil {
		return true
	}
	if c.Mode == cp.CleanupOff || c.CompactHour == nil || !c.Pending || c.CompactTries >= compactLimit || s.now().Sub(s.stopTried) < time.Hour {
		return false
	}
	zone, err := time.LoadLocation(c.TimeZone)
	return err == nil && s.now().In(zone).Hour() == *c.CompactHour
}

// compact para o registry e o liga de novo. Com uma imagem sendo construída ou
// verificada, fica para a próxima rodada.
func (s *Service) compact(ctx context.Context, builder provider.ImageBuilder) error {
	compactor, _ := s.compactor()
	before, err := s.Store.ImageCleanup(ctx)
	if err != nil {
		return err
	}
	stopped := false
	err = compactor.CompactRegistry(ctx, func() error {
		at := s.now().UTC()
		if _, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
			c.StoppedAt = &at
			c.CompactTries++ // até se ver que o disco voltou
			return nil
		}); err != nil {
			return err
		}
		stopped = true
		s.Meter.RegistryStopped(true)
		return nil
	})
	if errors.Is(err, provider.ErrRegistryBusy) {
		return nil
	}
	s.stopTried = s.now()
	// O registry pode ter voltado com o control plane já desligando.
	ctx, cancel := detached(ctx)
	defer cancel()
	if err == nil {
		return s.compacted(ctx, builder, compactor, before.Probe)
	}
	text := shortError(err)
	_, saved := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		c.CompactAt, c.CompactError, c.CompactDoubt = nil, text, ""
		return nil
	})
	if stopped {
		_, back := s.restartRegistry(ctx, builder)
		saved = errors.Join(saved, back)
	}
	return errors.Join(fmt.Errorf("recuperando o disco do registry: %w", err), saved)
}

// Como terminou uma recuperação do disco, para a auditoria.
const (
	diskBack    = "concluída"
	diskKept    = "o disco não voltou"
	diskUnknown = "não conferida"
)

// checkDisk vê se o espaço voltou: uma falha na coleta de lixo não impede o registry de
// subir, e só aparece aqui. Sem ver a parte guardada sumir, ela não é dada como feita.
func (s *Service) checkDisk(ctx context.Context, builder provider.ImageBuilder, compactor provider.RegistryCompactor, probe string) (result, why string, err error) {
	const shared = "nenhuma parte das imagens apagadas é só delas"
	image, layer, ok := strings.Cut(probe, "@")
	if !ok {
		return diskUnknown, shared, nil
	}
	kept, err := compactor.HasLayer(ctx, image, layer)
	if err != nil {
		return diskUnknown, "o registry não respondeu à conferência", err
	}
	if !kept {
		return diskBack, "", nil
	}
	// Uma imagem nova pode ter passado a usar a mesma parte.
	stored, err := builder.ListImages(ctx)
	if err != nil {
		return diskUnknown, "o registry não respondeu à conferência", err
	}
	if len(ownersOf(stored)[layer]) > 0 {
		return diskUnknown, shared, nil
	}
	return diskKept, "", nil
}

// compacted grava como terminou a recuperação do disco.
func (s *Service) compacted(ctx context.Context, builder provider.ImageBuilder, compactor provider.RegistryCompactor, probe string) error {
	result, why, failure := s.checkDisk(ctx, builder, compactor, probe)
	if failure != nil {
		s.Log.WarnContext(ctx, "não foi possível conferir se o disco voltou", "erro", failure)
	}
	at := s.now().UTC()
	_, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		c.StoppedAt, c.CompactAt, c.CompactError, c.CompactDoubt = nil, nil, "", why
		switch {
		case result == diskBack:
			recovered(c, at)
		case result == diskKept:
			c.CompactError = "o registry voltou, mas ainda guarda o que foi apagado: veja os registros do initContainer compact, no pod dele"
		case failure == nil: // tentar de novo não diria mais: não conta contra as próximas
			tries := c.CompactTries - 1
			recovered(c, at)
			c.CompactTries, c.CompactDoubt = max(tries, 0), why
		}
		return nil
	})
	if err != nil {
		return err // StoppedAt continua: a próxima rodada confere o registry de novo
	}
	s.Meter.RegistryStopped(false)
	s.Audit.Audit(ctx, platform, "images.compact", "", strings.TrimSuffix(result+": "+why, ": "))
	return nil
}

// recovered fecha a conta do que havia a recuperar.
func recovered(c *cp.ImageCleanup, at time.Time) {
	c.CompactedAt, c.CompactError, c.CompactDoubt, c.CompactTries = &at, "", "", 0
	c.Pending, c.PendingBytes, c.Probe = false, 0, ""
}

// restartRegistry liga o registry que paramos e não religamos, e espera ele responder. Se
// a coleta só demorou mais que o prazo, é aqui que se vê que ela terminou bem.
func (s *Service) restartRegistry(ctx context.Context, builder provider.ImageBuilder) (cp.ImageCleanup, error) {
	s.Meter.RegistryStopped(true)
	done := false
	if compactor, ok := builder.(provider.RegistryCompactor); ok {
		wait, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := compactor.StartRegistry(wait); err != nil {
			return cp.ImageCleanup{}, fmt.Errorf("religando o registry: %w", err)
		}
		before, err := s.Store.ImageCleanup(ctx)
		if err != nil {
			return cp.ImageCleanup{}, err
		}
		result, _, _ := s.checkDisk(ctx, builder, compactor, before.Probe)
		done = result == diskBack
	}
	at := s.now().UTC()
	c, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		c.StoppedAt, c.CompactAt = nil, nil
		if done {
			recovered(c, at)
		}
		return nil
	})
	if err != nil {
		return c, err
	}
	s.Meter.RegistryStopped(false)
	if done {
		s.Audit.Audit(ctx, platform, "images.compact", "", diskBack)
	}
	return c, nil
}
