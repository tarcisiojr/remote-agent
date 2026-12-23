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

// compactDue diz se é hora: alguém pediu, ou há o que recuperar na hora marcada.
func (s *Service) compactDue(c cp.ImageCleanup) bool {
	if _, ok := s.compactor(); !ok {
		return false
	}
	if c.CompactAt != nil {
		return true
	}
	if c.CompactHour == nil || !c.Pending || s.now().Sub(s.stopTried) < time.Hour {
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
		if _, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error { c.StoppedAt = &at; return nil }); err != nil {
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if err == nil {
		return s.compacted(ctx, compactor, before.Probe)
	}
	text := shortError(err)
	_, saved := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		c.CompactAt, c.CompactError = nil, text
		return nil
	})
	if stopped {
		_, back := s.restartRegistry(ctx, builder)
		saved = errors.Join(saved, back)
	}
	return errors.Join(fmt.Errorf("recuperando o disco do registry: %w", err), saved)
}

// compacted confere que o espaço voltou: uma falha na coleta de lixo não impede o
// registry de subir, e só aparece aqui.
func (s *Service) compacted(ctx context.Context, compactor provider.RegistryCompactor, probe string) error {
	kept := false
	if image, layer, ok := strings.Cut(probe, "@"); ok {
		var err error
		if kept, err = compactor.HasLayer(ctx, image, layer); err != nil {
			s.Log.WarnContext(ctx, "não foi possível conferir se o disco voltou", "erro", err)
		}
	}
	at := s.now().UTC()
	_, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		c.StoppedAt, c.CompactAt = nil, nil
		if kept {
			c.CompactError = "o registry voltou, mas ainda guarda o que foi apagado: veja os registros do initContainer compact, no pod dele"
			return nil
		}
		c.CompactedAt, c.CompactError, c.Pending, c.PendingBytes, c.Probe = &at, "", false, 0, ""
		return nil
	})
	if err != nil {
		return err // StoppedAt continua: a próxima rodada confere o registry de novo
	}
	s.Meter.RegistryStopped(false)
	result := "concluída"
	if kept {
		result = "o disco não voltou"
	}
	s.Audit.Audit(ctx, platform, "images.compact", "", result)
	return nil
}

// restartRegistry liga o registry que paramos e não religamos, e espera ele responder.
func (s *Service) restartRegistry(ctx context.Context, builder provider.ImageBuilder) (cp.ImageCleanup, error) {
	s.Meter.RegistryStopped(true)
	if compactor, ok := builder.(provider.RegistryCompactor); ok {
		wait, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := compactor.StartRegistry(wait); err != nil {
			return cp.ImageCleanup{}, fmt.Errorf("religando o registry: %w", err)
		}
	}
	c, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error { c.StoppedAt, c.CompactAt = nil, nil; return nil })
	if err == nil {
		s.Meter.RegistryStopped(false)
	}
	return c, err
}
