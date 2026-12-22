package images

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// ExceptionRequest é uma exceção pedida.
type ExceptionRequest struct {
	Scope    string `json:"scope"`
	TargetID string `json:"targetId"`
	Kind     string `json:"kind"`
	VulnID   string `json:"vulnId"`
	Package  string `json:"package"`
	Reason   string `json:"reason"`
	Days     int    `json:"days"`
}

// Exceptions devolve as exceções que alcançam o que a pessoa vê, das mais novas para
// as mais antigas, com as que não valem mais.
func (s *Service) Exceptions(ctx context.Context, user cp.User) ([]cp.ImageException, error) {
	list, err := s.Store.ImageExceptions(ctx)
	if err != nil || cp.Can(user, cp.ManageImageExceptions, cp.OrgWide) {
		return list, err
	}
	seen, err := s.Library.ForUser(ctx, user)
	return slices.DeleteFunc(list, func(e cp.ImageException) bool {
		return e.Scope == cp.ExceptionBlueprint && !slices.ContainsFunc(seen, func(b cp.Blueprint) bool { return b.ID == e.TargetID })
	}), err
}

// CreateException deixa usar uma imagem apesar de uma falha, por um prazo.
func (s *Service) CreateException(ctx context.Context, user cp.User, req ExceptionRequest) (cp.ImageException, error) {
	if err := cp.Authorize(user, cp.ManageImageExceptions, cp.OrgWide); err != nil {
		return cp.ImageException{}, err
	}
	now := s.now().UTC()
	if req.Days < 1 || req.Days > cp.MaxExceptionDays {
		return cp.ImageException{}, fmt.Errorf("%w: a exceção vale de 1 a %d dias", cp.ErrInvalidInput, cp.MaxExceptionDays)
	}
	e := cp.ImageException{
		ID: ids.New("exc-"), Scope: req.Scope, TargetID: req.TargetID, Kind: req.Kind, VulnID: req.VulnID, Package: req.Package,
		Reason: strings.TrimSpace(req.Reason), Author: user.Name, AuthorID: user.ID, CreatedAt: now, ExpiresAt: now.AddDate(0, 0, req.Days),
	}
	if err := e.Check(now); err != nil {
		return cp.ImageException{}, err
	}
	if err := s.checkTarget(ctx, e); err != nil {
		return cp.ImageException{}, err
	}
	if err := s.Store.CreateImageException(ctx, e); err != nil {
		return cp.ImageException{}, err
	}
	s.Audit.Audit(ctx, user, "image_exception.create", e.ID, describe(e)+", até "+e.ExpiresAt.Format(time.DateOnly)+": "+e.Reason)
	s.settleNow(ctx)
	return e, nil
}

func (s *Service) checkTarget(ctx context.Context, e cp.ImageException) error {
	switch e.Scope {
	case cp.ExceptionBlueprint:
		_, err := s.Library.ByID(ctx, e.TargetID)
		return err
	case cp.ExceptionAgent:
		agents, err := s.Store.CustomAgents(ctx)
		if err == nil && !slices.ContainsFunc(agents, func(a cp.Agent) bool { return a.ID == e.TargetID }) {
			err = fmt.Errorf("%w: o agente %q não está cadastrado", cp.ErrInvalidInput, e.TargetID)
		}
		return err
	}
	return nil
}

// RevokeException encerra uma exceção antes do prazo.
func (s *Service) RevokeException(ctx context.Context, user cp.User, id string) error {
	if err := cp.Authorize(user, cp.ManageImageExceptions, cp.OrgWide); err != nil {
		return err
	}
	if err := s.Store.RevokeImageException(ctx, id, user.Name, s.now().UTC()); err != nil {
		return err
	}
	s.Audit.Audit(ctx, user, "image_exception.revoke", id, "")
	return nil
}

// settleNow decide na hora o que a mudança liberou; se falhar, a rotina decide depois.
func (s *Service) settleNow(ctx context.Context) {
	if err := s.Settle(ctx); err != nil {
		s.Log.WarnContext(ctx, "versões impedidas não reavaliadas", "erro", err)
	}
}

// ExpireExceptions avisa o autor de uma exceção que está para vencer e registra as que
// venceram. Elas param de valer sozinhas, na hora.
func (s *Service) ExpireExceptions(ctx context.Context) error {
	list, err := s.Store.ImageExceptions(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, e := range list {
		over := !now.Before(e.ExpiresAt)
		// Uma exceção curta não é avisada logo ao nascer.
		ahead := min(cp.ExceptionNoticeAhead, e.ExpiresAt.Sub(e.CreatedAt)/2)
		near := !over && !now.Before(e.ExpiresAt.Add(-ahead))
		if e.RevokedAt != nil || over && e.Closed || !over && (!near || e.Noticed) {
			continue
		}
		first, err := s.Store.MarkImageException(ctx, e.ID, over)
		if err != nil {
			return err
		}
		switch {
		case !first:
		case over:
			s.Audit.Audit(ctx, platform, "image_exception.expire", e.ID, describe(e))
		case s.Notify != nil:
			s.Notify(e.AuthorID, fmt.Sprintf("Sua exceção de segurança (%s) vence em %s. Depois disso a imagem volta a ser impedida: construa-a de novo com a correção ou registre outra exceção.", describe(e), e.ExpiresAt.Format("02/01/2006")))
		}
	}
	return nil
}

func describe(e cp.ImageException) string {
	what := "imagem não verificada"
	if e.Kind == cp.ExceptionVulnerability {
		what = e.VulnID + " em " + e.Package
	}
	switch e.Scope {
	case cp.ExceptionBlueprint:
		return what + ", no blueprint " + e.TargetID
	case cp.ExceptionAgent:
		return what + ", no agente " + e.TargetID
	}
	return what + ", em toda a organização"
}
