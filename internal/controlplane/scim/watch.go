package scim

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

const (
	// expiryAhead é a antecedência do aviso de que o último token vai vencer.
	expiryAhead = 7 * 24 * time.Hour
	// remindEvery é de quanto em quanto tempo quem administra é lembrado do SCIM parado.
	remindEvery = 7 * 24 * time.Hour
	// Um registro apagado sem conta recusa quem nunca entrou. Fica um ano, até este tanto.
	keepDeletedFor = 365 * 24 * time.Hour
	keepDeleted    = 10_000
)

// Watch confere o SCIM de cada provedor a cada interval, até ctx terminar. Um provedor sem
// token, ou parado, não chama: o aviso precisa sair daqui.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.again: // a rodada que começa atende o que foi pedido até aqui
		default:
		}
		err := s.Maintain(ctx)
		if ctx.Err() != nil { // o desligamento não é falha
			return
		}
		if s.Meter != nil {
			s.Meter.Routine(cp.RoutineDirectory, err)
		}
		if err != nil {
			s.log.WarnContext(ctx, "rotina do SCIM falhou", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.again:
		}
	}
}

// wake pede uma rodada agora. Um pedido já à espera basta: a rodada olha tudo.
func (s *Service) wake() {
	select {
	case s.again <- struct{}{}:
	default:
	}
}

// Maintain avisa do SCIM que parou, ou vai parar, de receber, termina o que os grupos pediram e
// apaga os registros antigos.
func (s *Service) Maintain(ctx context.Context) error {
	list, err := s.sources(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, provider := range list {
		errs = append(errs, s.maintain(ctx, provider))
	}
	return errors.Join(errs...)
}

func (s *Service) maintain(ctx context.Context, provider cp.LoginProvider) error {
	d, err := s.store.Directory(ctx, provider.ID)
	if err != nil || d.Issuer == "" { // nunca foi ligado
		return err
	}
	now := s.now().UTC()
	if err := s.store.SweepDirectoryUsers(ctx, provider.ID, now, keepDeletedFor, keepDeleted); err != nil {
		return err
	}
	if !d.Enabled {
		return nil
	}
	tokens, err := s.store.ListDirectoryTokens(ctx, provider.ID)
	if err != nil {
		return err
	}
	if key, problem := ailing(d, tokens, now); key != "" && s.claim(ctx, provider.ID, key, remindEvery) {
		s.tell(ctx, provider.Name, problem)
	}
	if s.Follow != nil && d.Active() {
		return s.Follow(ctx, provider.ID, "")
	}
	return nil
}

// ailing diz por que o provedor não consegue, ou logo não vai conseguir, avisar quem saiu.
func ailing(d cp.Directory, tokens []cp.DirectoryToken, now time.Time) (key, problem string) {
	if d.Stopped != "" {
		return "stopped", "o SCIM parou, porque o endereço do provedor mudou ou o login saiu da instalação. Quem for desligado nele continua com acesso até alguém conferir"
	}
	valid := slices.DeleteFunc(slices.Clone(tokens), func(t cp.DirectoryToken) bool { return t.Expired(now) })
	if len(valid) == 0 {
		if len(tokens) == 0 && d.LastChangeAt == nil {
			return "", "" // acabou de ser ligado: a tela já pede o token
		}
		key := "no_token" // de novo, se o provedor voltou a mandar depois do último aviso
		if d.LastChangeAt != nil {
			key = fmt.Sprint("no_token:", d.LastChangeAt.Unix())
		}
		return key, "nenhum token vale, e o provedor não consegue avisar quem saiu. Crie outro e cole-o nele"
	}
	last := slices.MaxFunc(valid, func(a, b cp.DirectoryToken) int {
		switch {
		case a.ExpiresAt == nil:
			return 1
		case b.ExpiresAt == nil:
			return -1
		}
		return a.ExpiresAt.Compare(*b.ExpiresAt)
	})
	// Um token curto não é avisado logo ao nascer.
	if last.ExpiresAt == nil || now.Before(last.ExpiresAt.Add(-min(expiryAhead, last.ExpiresAt.Sub(last.CreatedAt)/2))) {
		return "", ""
	}
	return "expiring:" + last.ID, fmt.Sprintf("o último token vence em %s, e depois o provedor não consegue avisar quem saiu. Crie outro e cole-o nele", last.ExpiresAt.Format("02/01/2006"))
}
