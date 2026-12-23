package sharing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo cuida do preview que o dono abre num convite: a aplicação de uma porta, para
// uma pessoa. Uma página faz centenas de pedidos, e conferir cada um no banco a deixaria
// lenta. Por isso o que se confere é a visita, uma conexão registrada como a da tela: os
// pedidos e os WebSockets vivem dentro dela e caem com ela.

// visitLinger é por quanto tempo uma visita dura sem nenhum pedido.
const visitLinger = 30 * time.Second

// OpenPreview confere que a pessoa pode abrir a aplicação do convite, registra que ela a
// abriu e diz em qual porta.
func (s *Service) OpenPreview(ctx context.Context, user cp.User, shareID string) (port int, err error) {
	got, err := s.readable(ctx, user, shareID, cp.SharePreview)
	if err != nil {
		return 0, err
	}
	s.audit.Audit(ctx, user, "session.preview_open", got.sandbox.ID,
		fmt.Sprintf("sessão=%s dono=%s porta=%d", got.share.Session, got.owner.Email, got.share.PreviewPort))
	return got.share.PreviewPort, nil
}

// PreviewGuest é quem chega ao endereço de um preview: a pessoa, o login com que ela o abriu,
// o convite e a porta.
type PreviewGuest struct {
	UserID, LoginID, ShareID string
	Port                     int
}

// PreviewVisit é um pedido ao preview de um convite. O contexto acaba com o acesso; quem
// chama usa Leave no fim, e não Close: a visita serve a outros pedidos.
type PreviewVisit struct {
	*Watch
	Leave func()
}

// visits são as visitas abertas. O valor zero está pronto para uso.
type visits struct {
	mu   sync.Mutex
	open map[PreviewGuest]*visit
}

// visit é a visita de um login a um preview. watch e err só valem depois de ready.
type visit struct {
	ready chan struct{}
	watch *Watch
	err   error
	// using são os pedidos em andamento, e idle, o fim marcado quando não há nenhum.
	using int
	idle  *time.Timer
}

// EnterPreview confere que quem chegou pode usar o preview agora. signedIn diz se o login
// ainda vale. cp.ErrLoginEnded é o login que acabou, e cp.ErrNotFound, o acesso que não há;
// outro erro, não deu para saber.
func (s *Service) EnterPreview(ctx context.Context, who PreviewGuest, signedIn func(context.Context) error) (*PreviewVisit, error) {
	v, first := s.join(who)
	if first {
		v.watch, v.err = s.visit(ctx, who, signedIn)
		close(v.ready)
	}
	select {
	case <-v.ready:
	case <-ctx.Done():
		s.leave(who, v)
		return nil, ctx.Err()
	}
	err := v.err
	if err == nil {
		err = context.Cause(v.watch)
	}
	if err != nil {
		s.leave(who, v)
		return nil, previewRefusal(err)
	}
	return &PreviewVisit{Watch: v.watch, Leave: sync.OnceFunc(func() { s.leave(who, v) })}, nil
}

// join entra na visita aberta deste login ou começa outra, que quem chamou confere.
func (s *Service) join(who PreviewGuest) (v *visit, first bool) {
	s.visits.mu.Lock()
	defer s.visits.mu.Unlock()
	v = s.visits.open[who]
	if v == nil || !s.serves(v) {
		v, first = &visit{ready: make(chan struct{})}, true
		if s.visits.open == nil {
			s.visits.open = map[PreviewGuest]*visit{}
		}
		s.visits.open[who] = v
	}
	if v.idle != nil {
		v.idle.Stop()
	}
	v.using++
	return v, first
}

// serves diz se a visita recebe mais um pedido: a que ainda está sendo conferida, ou a que
// vale e não ficou sem confirmação.
func (s *Service) serves(v *visit) bool {
	select {
	case <-v.ready:
		return v.err == nil && s.watching.sure(v.watch)
	default:
		return true
	}
}

// leave tira um pedido da visita, que acaba se nenhum outro chegar.
func (s *Service) leave(who PreviewGuest, v *visit) {
	s.visits.mu.Lock()
	defer s.visits.mu.Unlock()
	if v.using--; v.using > 0 {
		return
	}
	v.idle = time.AfterFunc(s.visitLinger, func() {
		s.visits.mu.Lock()
		defer s.visits.mu.Unlock()
		if v.using > 0 {
			return
		}
		if s.visits.open[who] == v {
			delete(s.visits.open, who)
		}
		if v.watch != nil {
			v.watch.Close()
		}
	})
}

// visit confere e registra uma visita. Ela não acaba com o pedido que a começou.
func (s *Service) visit(ctx context.Context, who PreviewGuest, signedIn func(context.Context) error) (*Watch, error) {
	lasting := context.WithoutCancel(ctx)
	ctx, done := s.settle(ctx)
	defer done()
	if err := signedIn(ctx); err != nil {
		return nil, err
	}
	user, err := s.store.GetUser(ctx, who.UserID)
	if err != nil {
		return nil, err
	}
	got, err := s.previewable(ctx, user, who)
	if err != nil {
		return nil, err
	}
	w, err := s.connect(lasting, got, cp.SharePreview, signedIn)
	if err != nil {
		return nil, err
	}
	// O que acabou entre a conferência e o registro não achou esta visita.
	if err = signedIn(ctx); err == nil {
		_, err = s.previewable(ctx, user, who)
	}
	if err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// previewable confere o convite, a permissão e a porta: o endereço de uma não abre outra.
func (s *Service) previewable(ctx context.Context, user cp.User, who PreviewGuest) (access, error) {
	got, err := s.readable(ctx, user, who.ShareID, cp.SharePreview)
	if err == nil && got.port() != who.Port {
		err = errPartNotGiven
	}
	return got, err
}

// previewRefusal deixa só o que o preview precisa distinguir.
func previewRefusal(err error) error {
	why, ended := errors.AsType[Reason](err)
	_, refused := errors.AsType[*Refusal](err)
	switch {
	case why == SignedOut:
		return cp.ErrLoginEnded
	case ended && why != Unavailable, refused, errors.Is(err, cp.ErrForbidden):
		return cp.ErrNotFound
	}
	return err
}
