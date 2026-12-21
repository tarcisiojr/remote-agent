package controlplane

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/protocol"
)

// Notifier entrega um aviso à pessoa fora da plataforma (no Google Chat, por
// exemplo). Quem não escolheu um canal não recebe nada.
type Notifier interface {
	Notify(ctx context.Context, userID, text string) error
}

// notices é o estado dos avisos: o canal e os alertas já avisados.
type notices struct {
	mu        sync.Mutex
	to        Notifier
	publicURL string
	since     time.Time       // alertas de antes não são avisados (reinício)
	sent      map[string]bool // alertas já avisados, enquanto estão de pé
}

// noticeLimit é o prazo de cada aviso: o Google Chat fora do ar não segura nada.
const noticeLimit = 15 * time.Second

// UseNotifier liga os avisos fora da plataforma. publicURL é o endereço da
// interface, para os links; vazio, os avisos vão sem link.
func (s *Service) UseNotifier(n Notifier, publicURL string) {
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	s.notices.to, s.notices.publicURL, s.notices.since = n, publicURL, s.now()
	s.notices.sent = map[string]bool{}
}

// Notify avisa a pessoa em segundo plano. O aviso é um extra: a falha só vai
// para o log e não interrompe quem avisou.
func (s *Service) Notify(userID, text string) {
	s.notices.mu.Lock()
	to := s.notices.to
	s.notices.mu.Unlock()
	if to == nil || userID == "" {
		return
	}
	s.Go(noticeLimit, func(ctx context.Context) {
		if err := to.Notify(ctx, userID, text); err != nil {
			s.log.Warn("aviso não entregue", "usuario", userID, "erro", err)
		}
	})
}

// SessionURL é o endereço que abre a sessão na interface; vazio sem um
// endereço público. Só entra quem é dono da sandbox.
func (s *Service) SessionURL(sandboxID, session string) string {
	s.notices.mu.Lock()
	base := s.notices.publicURL
	s.notices.mu.Unlock()
	if !strings.HasPrefix(base, "http") || sandboxID == "" {
		return ""
	}
	link := strings.TrimRight(base, "/") + "/#/sandbox/" + url.PathEscape(sandboxID)
	if session != "" {
		link += "/" + url.PathEscape(session)
	}
	return link
}

// alertNotice diz o que cada alerta pede da pessoa; os de fora (como "done",
// que acontece a cada resposta) não viram aviso.
var alertNotice = map[string]string{
	protocol.AlertApproval: "pede permissão para continuar",
	protocol.AlertQuestion: "tem uma pergunta",
	protocol.AlertPlan:     "espera você aprovar o plano",
	protocol.AlertError:    "parou com um erro",
}

// NotifyAlerts avisa o dono de cada sessão que passou a precisar dele. Cada
// alerta é avisado uma vez; a sessão que a pessoa já está olhando, nenhuma.
func (s *Service) NotifyAlerts(ctx context.Context) error {
	s.notices.mu.Lock()
	ready := s.notices.to != nil
	s.notices.mu.Unlock()
	if !ready || s.live == nil {
		return nil
	}
	live, err := s.live.List(ctx)
	if err != nil {
		return err
	}
	standing, seen := map[string]bool{}, map[string]bool{}
	for _, l := range live {
		seen[l.ID] = true
		for _, session := range l.Sessions {
			key, fresh := s.newAlert(l.ID, session)
			standing[key] = key != ""
			if fresh {
				s.notifyAlert(ctx, l.ID, session)
			}
		}
	}
	s.forgetAlerts(standing, seen)
	return nil
}

// newAlert marca o alerta da sessão como avisado e diz se ele é novo e deve
// virar aviso. A chave muda a cada alerta, também do mesmo tipo.
func (s *Service) newAlert(sandboxID string, session protocol.SessionInfo) (string, bool) {
	a := session.Alert
	if a == nil || alertNotice[a.Kind] == "" {
		return "", false
	}
	key := sandboxID + "|" + session.Name + "|" + a.Kind + "|" + strconv.FormatInt(a.At.UnixNano(), 10)
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	if s.notices.sent[key] {
		return key, false
	}
	s.notices.sent[key] = true
	return key, a.At.After(s.notices.since) && session.Attached == 0
}

// forgetAlerts esquece os alertas resolvidos. A sandbox que sumiu da lista
// guarda os dela: ao reconectar, o mesmo alerta não vira um segundo aviso.
func (s *Service) forgetAlerts(standing, seen map[string]bool) {
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	for key := range s.notices.sent {
		sandboxID, _, _ := strings.Cut(key, "|")
		if seen[sandboxID] && !standing[key] {
			delete(s.notices.sent, key)
		}
	}
}

func (s *Service) notifyAlert(ctx context.Context, sandboxID string, session protocol.SessionInfo) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return // apagada enquanto isso
	}
	text := "*" + notify.Plain(cmp.Or(sb.Title, sb.ID)+" · "+cmp.Or(session.Title, session.Name)) + "* " + alertNotice[session.Alert.Kind]
	if detail := notify.Plain(session.Alert.Text); detail != "" {
		text += ": " + detail
	}
	if link := s.SessionURL(sb.ID, session.Name); link != "" {
		text += "\n" + notify.Link(link, "Abrir a sessão")
	}
	s.Notify(sb.OwnerID, text)
}

// WatchAlerts roda NotifyAlerts a cada interval até ctx terminar.
func (s *Service) WatchAlerts(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.NotifyAlerts(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("verificação dos alertas falhou", "erro", err)
			}
		}
	}
}

// NotifyChange avisa o dono que o agente abriu um MR ou PR para revisão.
func (s *Service) NotifyChange(sb Sandbox, title, link string) {
	text := "*" + notify.Plain(cmp.Or(sb.Title, sb.ID)) + "* abriu para revisão: " + notify.Plain(title)
	if strings.HasPrefix(link, "https://") {
		text += "\n" + notify.Link(link, "Ver no servidor de código")
	}
	s.Notify(sb.OwnerID, text)
}

// NotifyTaskFailed avisa o dono que uma tarefa autônoma parou, com o motivo.
// issueURL, se houver, leva à issue da tarefa.
func (s *Service) NotifyTaskFailed(ownerID, title, reason, issueURL string) {
	text := "*Tarefa autônoma falhou* · " + notify.Plain(title) + ": " + notify.Plain(reason)
	if strings.HasPrefix(issueURL, "https://") {
		text += "\n" + notify.Link(issueURL, "Ver a issue")
	}
	s.Notify(ownerID, text)
}
