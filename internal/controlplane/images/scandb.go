package images

import (
	"context"
	"errors"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

const (
	// dbEvery é de quanto em quanto tempo se confere a base de falhas; quem decide se é
	// hora de baixar é o provider, pela data da guardada.
	dbEvery = 6 * time.Hour
	// dbRetry é a primeira espera depois de um download que falhou; ela dobra até dbEvery.
	dbRetry = 5 * time.Minute
)

// scanDB é o que se sabe da base de falhas.
type scanDB struct {
	at      time.Time // de quando ela é
	changed time.Time // quando se soube dela
	tried   time.Time
	next    time.Time
	wait    time.Duration
	err     string
}

func (s *Service) scanDB() scanDB {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	return s.db
}

// sawDB guarda a data da base, se ela é mais nova que a conhecida.
func (s *Service) sawDB(at time.Time) {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if at.After(s.db.at) {
		s.db.at, s.db.changed = at, s.now()
		s.Meter.ScanDB(at)
	}
}

// UpdateDB atualiza a base de falhas, se for hora. A falha não apaga a que existe.
func (s *Service) UpdateDB(ctx context.Context) error {
	scanner, ok := s.scanner()
	if !ok || s.now().Before(s.scanDB().next) {
		return nil
	}
	at, err := scanner.UpdateScanDB(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		s.sawDB(at)
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	now := s.now()
	s.db.tried, s.db.err = now, ""
	switch {
	case err == nil:
		s.db.wait, s.db.next = 0, now.Add(dbEvery)
		return nil
	case errors.Is(err, provider.ErrNoScanDB):
		s.db.err = cp.ScanReasons[cp.ScanNoDB]
	default:
		s.db.err = "não foi possível baixar a base de falhas; o motivo está no registro do servidor"
	}
	s.db.wait = min(max(2*s.db.wait, dbRetry), dbEvery)
	s.db.next = now.Add(s.db.wait)
	return err
}
