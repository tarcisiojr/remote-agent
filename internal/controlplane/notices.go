package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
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
	sent      map[string]bool // alertas já contados, enquanto estão de pé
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
			s.log.WarnContext(ctx, "aviso não entregue", "usuario", userID, "erro", err)
		}
	})
}

// NotifyAdmins avisa quem cuida dos webhooks da organização, sem os bloqueados.
func (s *Service) NotifyAdmins(ctx context.Context, text string) {
	people, err := s.store.ListUsers(ctx)
	if err != nil {
		s.log.ErrorContext(ctx, "a administração não foi avisada", "erro", err)
		return
	}
	for _, p := range people {
		if !p.Disabled && Can(p, ManageWebhooks, OrgWide) {
			s.Notify(p.ID, text)
		}
	}
}

// notifyNow avisa a pessoa e espera a entrega. Sem canal, não há o que entregar.
func (s *Service) notifyNow(ctx context.Context, userID, text string) error {
	s.notices.mu.Lock()
	to := s.notices.to
	s.notices.mu.Unlock()
	if to == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, noticeLimit)
	defer cancel()
	return to.Notify(ctx, userID, text)
}

// SessionURL é o endereço que abre a sessão na interface; vazio sem um
// endereço público. Só entra quem é dono da sandbox.
func (s *Service) SessionURL(sandboxID, session string) string {
	s.notices.mu.Lock()
	base := s.notices.publicURL
	s.notices.mu.Unlock()
	return SessionURL(base, sandboxID, session)
}

// alertNotice diz o que cada alerta pede da pessoa; os de fora (como "done",
// que acontece a cada resposta) não viram aviso.
var alertNotice = map[string]string{
	protocol.AlertApproval: "pede permissão para continuar",
	protocol.AlertQuestion: "tem uma pergunta",
	protocol.AlertPlan:     "espera você aprovar o plano",
	protocol.AlertError:    "parou com um erro",
}

// NotifyAlerts conta que uma sessão passou a precisar do dono: vira evento para
// os webhooks e aviso para ele. Cada alerta conta uma vez; a sessão que a pessoa
// já está olhando não vira aviso.
func (s *Service) NotifyAlerts(ctx context.Context) error {
	if s.rawLive == nil {
		return nil
	}
	live, err := s.rawLive.List(ctx) // a data de cada alerta o distingue: a corrigida mudaria a cada volta
	if err != nil {
		return err
	}
	var failed error
	standing, seen := map[string]bool{}, map[string]bool{}
	for _, l := range live {
		seen[l.ID] = true
		for _, session := range l.Sessions {
			key := alertKey(l.ID, session)
			if key == "" {
				continue
			}
			standing[key] = true
			if s.alertSent(key) {
				continue
			}
			// Sem marcar, a próxima passada tenta de novo.
			if err := s.newAlert(ctx, l.ID, session, key); err != nil {
				failed = err
				continue
			}
			s.markAlert(key)
		}
	}
	s.forgetAlerts(standing, seen)
	return failed
}

// alertKey identifica o alerta da sessão; vazia, ele não pede nada da pessoa. A
// chave muda a cada alerta, também do mesmo tipo.
func alertKey(sandboxID string, session protocol.SessionInfo) string {
	a := session.Alert
	if a == nil || alertNotice[a.Kind] == "" {
		return ""
	}
	return sandboxID + "|" + session.Name + "|" + a.Kind + "|" + strconv.FormatInt(a.At.UnixNano(), 10)
}

func (s *Service) alertSent(key string) bool {
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	return s.notices.sent[key]
}

func (s *Service) markAlert(key string) {
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	if s.notices.sent == nil {
		s.notices.sent = map[string]bool{}
	}
	s.notices.sent[key] = true
}

// eventMaxAge é até quando um alerta ainda vira evento: depois de um reinício,
// quem recebe não quer saber do que ficou de pé desde ontem.
const eventMaxAge = 24 * time.Hour

func (s *Service) newAlert(ctx context.Context, sandboxID string, session protocol.SessionInfo, key string) error {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if errors.Is(err, ErrNotFound) {
		return nil // apagada enquanto isso
	}
	if err != nil {
		return err
	}
	if s.now().Sub(session.Alert.At) < eventMaxAge {
		tasks, err := s.store.ListTasks(ctx, sb.OwnerID)
		if err != nil {
			return err
		}
		var task *Task
		if i := slices.IndexFunc(tasks, func(t Task) bool { return t.SandboxID == sb.ID && t.Session == session.Name }); i >= 0 {
			task = &tasks[i]
		}
		about := EventSession{Name: session.Name, EventTitle: EventTitle{Title: session.Title}}
		if err := s.store.EmitEvents(ctx, AlertFacts(sb, about, session.Alert.Kind, key, session.Alert.At, task)...); err != nil {
			return err
		}
	}
	s.notices.mu.Lock()
	since := s.notices.since
	s.notices.mu.Unlock()
	if session.Alert.At.After(since) && session.Attached == 0 {
		content, err := s.ChatContent(ctx, sb)
		if err != nil {
			return err
		}
		s.notifyAlert(sb, session, content)
	}
	return nil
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

// notifyAlert avisa o dono. Sem content, vai só o que o agente precisa e o link; ver
// Sharing.ChatContent.
func (s *Service) notifyAlert(sb Sandbox, session protocol.SessionInfo, content bool) {
	name := session.Name
	if content {
		name = cmp.Or(session.Title, name)
	}
	text := "*" + notify.Plain(ChatTitle(sb, content)+" · "+name) + "* " + alertNotice[session.Alert.Kind]
	if detail := notify.Plain(session.Alert.Text); content && detail != "" {
		text += ": " + detail
	}
	if link := s.SessionURL(sb.ID, session.Name); link != "" {
		text += "\n" + notify.Link(link, "Abrir a sessão")
	}
	s.Notify(sb.OwnerID, text)
}

// noticeContent é ChatContent para um aviso: sem saber a regra, vale a mais fechada.
func (s *Service) noticeContent(ctx context.Context, sb Sandbox) bool {
	content, err := s.ChatContent(ctx, sb)
	if err != nil {
		s.log.WarnContext(ctx, "a regra do conteúdo não foi lida; o aviso vai sem ele", "sandbox", sb.ID, "erro", err)
	}
	return err == nil && content
}

// noticeTitle é o nome da sandbox num aviso, como as regras deixam.
func (s *Service) noticeTitle(ctx context.Context, sb Sandbox) string {
	return notify.Plain(ChatTitle(sb, s.noticeContent(ctx, sb)))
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
			s.routineDone(ctx, RoutineAlerts, "verificação dos alertas falhou", s.NotifyAlerts(ctx))
		}
	}
}

// NotifyShare avisa quem recebeu um convite para acompanhar uma sessão.
func (s *Service) NotifyShare(ctx context.Context, guestID string, owner User, sb Sandbox, shareID string) {
	text := "*" + notify.Plain(cmp.Or(owner.Name, owner.Email)) + "* convidou você para acompanhar uma sessão: " + s.noticeTitle(ctx, sb)
	s.Notify(guestID, text+s.pageLink("compartilhada", shareID, "Acompanhar"))
}

// pageLink é a linha com o link de uma página da interface; vazia sem um endereço
// público.
func (s *Service) pageLink(page, id, label string) string {
	s.notices.mu.Lock()
	base := s.notices.publicURL
	s.notices.mu.Unlock()
	if !strings.HasPrefix(base, "http") {
		return ""
	}
	return "\n" + notify.Link(strings.TrimRight(base, "/")+"/#/"+page+"/"+url.PathEscape(id), label)
}

// handoffTitle é o nome do trabalho oferecido, que nasceu do título da sandbox: vazio se a
// regra o segura, ou se não dá mais para conferi-la.
func (s *Service) handoffTitle(ctx context.Context, h Handoff) string {
	sb, err := s.store.GetSandbox(ctx, h.SandboxID)
	if err != nil {
		return ""
	}
	if content, err := s.ChatContent(ctx, sb); err != nil || !content && !sb.TitleByUser {
		return ""
	}
	return ": " + notify.Plain(h.Title)
}

// NotifyHandoff avisa a quem o trabalho foi oferecido. O resumo não vai: ele é para
// ler onde se decide.
func (s *Service) NotifyHandoff(ctx context.Context, h Handoff, owner User) {
	text := "*" + notify.Plain(cmp.Or(owner.Name, owner.Email)) + "* quer passar um trabalho para você" + s.handoffTitle(ctx, h)
	s.Notify(h.UserID, text+s.pageLink("recebida", h.ID, "Ver a oferta"))
}

// NotifyHandoffAnswer conta a quem ofereceu o que houve: answer completa a frase que
// começa com o nome da pessoa.
func (s *Service) NotifyHandoffAnswer(ctx context.Context, h Handoff, guest User, answer string) {
	s.Notify(h.OwnerID, "*"+notify.Plain(cmp.Or(guest.Name, guest.Email))+"* "+answer+s.handoffTitle(ctx, h))
}

// NotifySuggestion avisa o dono de que há uma sugestão numa sessão dele. O texto não
// vai: ele é para ler onde se decide.
func (s *Service) NotifySuggestion(ctx context.Context, guest User, sb Sandbox, session string) {
	text := "*" + notify.Plain(cmp.Or(guest.Name, guest.Email)) + "* sugeriu algo para o agente em " + s.noticeTitle(ctx, sb) + ". Nada chega a ele sem você aceitar."
	if link := s.SessionURL(sb.ID, session); link != "" {
		text += "\n" + notify.Link(link, "Abrir a sessão")
	}
	s.Notify(sb.OwnerID, text)
}

// NotifyChange avisa o dono que o agente abriu um MR ou PR. O título do MR é o agente que
// escreve: sem a regra do conteúdo, vai só o link.
func (s *Service) NotifyChange(ctx context.Context, sb Sandbox, title, link string) {
	content := s.noticeContent(ctx, sb)
	what := "um pedido de mudança"
	if content {
		what = notify.Plain(title)
	}
	text := "*" + notify.Plain(ChatTitle(sb, content)) + "* abriu para revisão: " + what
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

// NotifyFixStopped avisa o dono que a plataforma parou de corrigir o CI de uma tarefa.
// changeURL leva ao MR ou PR.
func (s *Service) NotifyFixStopped(ownerID, title, reason, changeURL string) {
	text := "*O CI de uma tarefa precisa de você* · " + notify.Plain(title) + ": " + notify.Plain(reason)
	if strings.HasPrefix(changeURL, "https://") {
		text += "\n" + notify.Link(changeURL, "Ver no servidor de código")
	}
	s.Notify(ownerID, text)
}

// NotifyTriggerStopped avisa o dono que o gatilho ou agendamento dele parou de
// trabalhar, e por quê.
func (s *Service) NotifyTriggerStopped(t Trigger, reason string) {
	what := "Gatilho parado"
	if t.IsSchedule() {
		what = "Tarefa agendada parada"
	}
	s.Notify(t.OwnerID, "*"+what+"* · "+notify.Plain(cmp.Or(t.Name, RepoName(t.RepoURL)))+": "+notify.Plain(reason))
}

// NotifyPrintsStopped avisa o dono que o agente deixou de publicar prints nas tarefas do gatilho.
func (s *Service) NotifyPrintsStopped(t Trigger, reason string) {
	s.Notify(t.OwnerID, "*O agente não publica mais prints* · "+notify.Plain(cmp.Or(t.Name, RepoName(t.RepoURL)))+": "+notify.Plain(reason)+". Para voltar, ligue a opção de novo no gatilho.")
}

// NotifyBlueprint conta a uma pessoa o que houve na manutenção de um blueprint. A saída do
// teste não vai: quem edita a lê na tela.
func (s *Service) NotifyBlueprint(userID, name, what string) {
	s.Notify(userID, "*Manutenção do blueprint* · "+notify.Plain(name)+": "+notify.Plain(what))
}

// notifyMoveLost conta ao dono o que ele tinha escolhido e a troca de sandbox não
// levou.
func (s *Service) notifyMoveLost(ctx context.Context, old, moved Sandbox, now time.Time) {
	var lost []string
	if old.Size != "" && moved.Size == "" {
		lost = append(lost, "o tamanho "+notify.Plain(old.Size)+": ela usa os recursos do blueprint novo")
	}
	if old.KeepOnUntil != nil && old.KeepOnUntil.After(now) && moved.KeepOnUntil == nil {
		lost = append(lost, "o pedido de mantê-la ligada, que a política não permite mais")
	}
	if len(lost) > 0 {
		s.Notify(old.OwnerID, s.retentionText(ctx, moved, "mudou para uma sandbox com mais recursos e perdeu "+strings.Join(lost, "; e ")))
	}
}

// NotifyMoveStuck avisa o dono que a troca falhou e que a sandbox anterior ficou
// suspensa por falta de vaga.
func (s *Service) NotifyMoveStuck(ctx context.Context, old Sandbox, noRoom error) {
	why := "o time está no limite de sandboxes ligadas. Espere uma vaga"
	if full, ok := errors.AsType[*RunningLimitError](noRoom); ok {
		why = fmt.Sprintf("você já tem %s, que é o limite. Suspenda uma", OnCount(full.Limit))
	}
	s.Notify(old.OwnerID, s.retentionText(ctx, old, "ficou suspensa: a troca por uma com mais recursos falhou, e "+why+" e retome esta para o agente continuar"))
}

// NotifyMoveRefused avisa o dono que a troca nem começou e que o agente, que a pediu e parou à
// espera dela, não ficou sabendo.
func (s *Service) NotifyMoveRefused(ctx context.Context, sb Sandbox, reason error) {
	s.Notify(sb.OwnerID, s.retentionText(ctx, sb, "tem um agente parado: a troca por uma com mais recursos não começou ("+notify.Plain(reason.Error())+"), e não deu para avisá-lo. Diga a ele para continuar"))
}

// NotifyQueueWaiting avisa o dono que as tarefas da fila de um quadro esperam uma
// vaga. title é a primeira delas.
func (s *Service) NotifyQueueWaiting(ownerID, title, reason string) {
	s.Notify(ownerID, "*Fila do quadro em espera* · "+notify.Plain(title)+": "+notify.Plain(reason)+". As tarefas começam sozinhas, na ordem dos cartões.")
}

// NotifyTaskHeld avisa o dono que uma tarefa espera pelo time dela; detail diz o quê.
func (s *Service) NotifyTaskHeld(ownerID, title, detail string) {
	s.Notify(ownerID, "*Tarefa autônoma em espera* · "+notify.Plain(title)+": "+notify.Plain(detail)+". Ela começa sozinha.")
}

// NotifyTaskCanceled avisa o dono que uma tarefa saiu da fila sem começar, com o motivo.
func (s *Service) NotifyTaskCanceled(ownerID, title, reason, issueURL string) {
	text := "*Tarefa autônoma fora da fila* · " + notify.Plain(title) + ": " + notify.Plain(reason)
	if strings.HasPrefix(issueURL, "https://") {
		text += "\n" + notify.Link(issueURL, "Ver a issue")
	}
	s.Notify(ownerID, text)
}

// NotifyTaskWaiting avisa o dono que uma tarefa espera uma sandbox dele parar.
func (s *Service) NotifyTaskWaiting(ownerID, title string, limit int) {
	s.Notify(ownerID, fmt.Sprintf("*Tarefa autônoma em espera* · %s: você já tem %s, que é o limite. Ela começa sozinha quando uma for suspensa.", notify.Plain(title), OnCount(limit)))
}
