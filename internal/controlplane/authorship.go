package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// Este arquivo liga a autoria (pacote authorship) às sessões, à política e ao
// que sai com a conta da pessoa.

// SessionMark é a autoria do que sai de uma sessão.
type SessionMark struct {
	SandboxID string
	Session   string
	authorship.Mark
}

// AuthorshipStore guarda a autoria de cada sessão.
type AuthorshipStore interface {
	// PutSessionMark grava a de uma sessão que abriu, no lugar da de uma
	// anterior com o mesmo nome. ErrNotFound se a sandbox não existe.
	PutSessionMark(ctx context.Context, m SessionMark) error
	SessionMarks(ctx context.Context, sandboxIDs []string) ([]SessionMark, error)
}

const maxLabel = 64

// Authorship é o que a organização ou o time escolhe mostrar no git. Campo
// ausente herda: no time, da organização; na organização, o padrão, que é ligado.
type Authorship struct {
	// Commit põe linhas no fim da mensagem dos commits do agente.
	Commit *bool `json:"commit,omitempty"`
	// MergeRequest e Comment põem o rodapé no que o agente publica.
	MergeRequest *bool `json:"mergeRequest,omitempty"`
	Comment      *bool `json:"comment,omitempty"`
	// SessionLink põe o endereço da sessão no MR e nos avisos na issue. O
	// repositório pode ser público, e o endereço é o da plataforma.
	SessionLink *bool `json:"sessionLink,omitempty"`
	// Label é posta nos MRs do agente; vazia, nenhuma.
	Label *string `json:"label,omitempty"`
	// TeamsChange deixa cada time escolher as dele. Só vale na organização.
	TeamsChange bool `json:"teamsChange,omitempty"`
}

// Check confere a escolha.
func (a Authorship) Check() error {
	if a.Label == nil || *a.Label == "" {
		return nil
	}
	l := *a.Label
	// A vírgula separa labels na API do GitLab.
	if l != strings.TrimSpace(l) || utf8.RuneCountInString(l) > maxLabel || strings.ContainsRune(l, ',') || strings.ContainsFunc(l, func(r rune) bool { return r < ' ' || HiddenRune(r) }) {
		return fmt.Errorf("%w: a label tem até %d caracteres, sem vírgula nem espaço nas pontas", ErrInvalidInput, maxLabel)
	}
	return nil
}

// Toggle é uma opção em vigor e de onde ela veio.
type Toggle struct {
	Value  bool         `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// Choice é um texto em vigor e de onde ele veio.
type Choice struct {
	Value  string       `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// AuthorshipPolicy é a autoria em vigor, com a origem de cada valor.
type AuthorshipPolicy struct {
	Commit       Toggle `json:"commit"`
	MergeRequest Toggle `json:"mergeRequest"`
	Comment      Toggle `json:"comment"`
	SessionLink  Toggle `json:"sessionLink"`
	Label        Choice `json:"label"`
	// TeamsChange diz se a organização deixa os times mudarem.
	TeamsChange bool `json:"teamsChange"`
}

// EffectiveAuthorship junta a organização e o time, se ela o deixa mudar. team
// nil é um recurso pessoal.
func EffectiveAuthorship(org Authorship, team *Authorship) AuthorshipPolicy {
	if team == nil || !org.TeamsChange {
		team = &Authorship{}
	}
	toggle := func(org, team *bool) Toggle {
		value, origin := effective(true, org, team)
		return Toggle{value, origin}
	}
	label, origin := effective("", org.Label, team.Label)
	return AuthorshipPolicy{
		Commit: toggle(org.Commit, team.Commit), MergeRequest: toggle(org.MergeRequest, team.MergeRequest),
		Comment: toggle(org.Comment, team.Comment), SessionLink: toggle(org.SessionLink, team.SessionLink),
		Label: Choice{label, origin}, TeamsChange: org.TeamsChange,
	}
}

// Compose monta o texto publicado: com o rodapé, se a opção (MergeRequest ou
// Comment) estiver ligada, e com o link da sessão, se a política o deixar sair.
func (p AuthorshipPolicy) Compose(part Toggle, mark authorship.Mark, text, link string) string {
	footer := ""
	if part.Value {
		footer = mark.Footer()
	}
	if !p.SessionLink.Value {
		link = ""
	}
	return authorship.Compose(text, footer, link)
}

// AuthorshipFor é a autoria em vigor nos recursos do time. Se não der para ler
// a política, o trabalho segue marcado e sem mostrar o endereço da plataforma.
func (s *Service) AuthorshipFor(ctx context.Context, teamID string) AuthorshipPolicy {
	p, err := s.PolicyFor(ctx, teamID)
	if err != nil {
		s.log.WarnContext(ctx, "sem a política de autoria; usando a marca padrão", "erro", err)
		p.Authorship = EffectiveAuthorship(Authorship{SessionLink: new(false)}, nil)
	}
	return p.Authorship
}

// SessionRequest é uma sessão a abrir.
type SessionRequest struct {
	Name   string // vazio, o agentd escolhe
	Launch AgentLaunch
	// Mark é a autoria; o nome do agente é sempre o de Launch.
	Mark authorship.Mark
}

// OpenSession abre a sessão com a marca dos commits e guarda a autoria dela.
// Toda sessão aberta pela plataforma passa por aqui.
func (s *Service) OpenSession(ctx context.Context, sessions SessionCommands, sb Sandbox, req SessionRequest) (string, error) {
	mark := req.Mark
	mark.Agent = req.Launch.agent.Name
	trailers := s.trailers(ctx, sb, mark)
	name, err := sessions.CreateSession(ctx, sb.ID, req.Name, req.Launch, trailers)
	if err != nil {
		return "", err
	}
	// Quem acompanhava outra com este nome não foi convidado para esta.
	s.endSessions(ctx, sb.ID, name)
	// A sessão já está aberta: sem o registro, SessionMark deduz a autoria.
	if err := s.store.PutSessionMark(ctx, SessionMark{SandboxID: sb.ID, Session: name, Mark: mark}); err != nil {
		s.log.WarnContext(ctx, "não foi possível guardar a autoria da sessão", "sandbox", sb.ID, "sessao", name, "erro", err)
	}
	return name, nil
}

// trailers são as linhas dos commits de uma sessão da sandbox: como a política
// pede e, com a conta do time, sempre.
func (s *Service) trailers(ctx context.Context, sb Sandbox, mark authorship.Mark) []string {
	if s.OfTeam(ctx, sb.ConnectionID) {
		return s.TeamMark(ctx, mark, User{}).Trailers()
	}
	if s.AuthorshipFor(ctx, sb.TeamID).Commit.Value {
		return mark.Trailers()
	}
	return nil
}

// OfTeam diz se a conta é de um time. Sem conseguir saber, vale a regra mais
// restrita, que é a dela.
func (s *Service) OfTeam(ctx context.Context, connectionID string) bool {
	if connectionID == "" { // a do time fica gravada desde a criação
		return false
	}
	c, err := s.store.GetConnection(ctx, connectionID)
	return err != nil && !errors.Is(err, ErrNotFound) || c.TeamID != ""
}

// TeamMark é a marca do que sai com a conta de um time, em que o autor no
// servidor é o robô: a pedido de quem está na sessão (user) ou, no trabalho de
// uma tarefa, de quem a acionou por último.
func (s *Service) TeamMark(ctx context.Context, mark authorship.Mark, user User) authorship.Mark {
	if mark.Mode != authorship.Autonomous {
		return mark.ForTeamAccount(user.Name)
	}
	by, err := s.store.TaskRequester(ctx, mark.TaskID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.log.WarnContext(ctx, "sem o nome de quem acionou a tarefa", "tarefa", mark.TaskID, "erro", err)
	}
	return mark.ForTeamAccount(by)
}

// TaskMark é a autoria do agente numa tarefa: ele age sozinho, com a
// autorização do dono do gatilho.
func (s *Service) TaskMark(ctx context.Context, t Trigger, task Task, owner User) authorship.Mark {
	trigger := authorship.ByIssue
	switch {
	case t.IsSchedule():
		trigger = authorship.BySchedule
	case t.IsTool():
		trigger = authorship.ByEvent
	}
	mark := authorship.Mark{Mode: authorship.Autonomous, Trigger: trigger, TaskID: task.ID, AuthorizedBy: owner.Name}
	if agents, err := s.Agents(ctx); err == nil {
		if i := slices.IndexFunc(agents, func(a Agent) bool { return a.ID == t.Agent || t.Agent == "" && a.Default }); i >= 0 {
			mark.Agent = agents[i].Name
		}
	}
	return mark
}

// PartMark é a autoria do agente numa parte de uma tarefa dividida, que a dona confirmou.
func (s *Service) PartMark(ref PartRef, owner User) authorship.Mark {
	return authorship.Mark{Mode: authorship.Autonomous, Trigger: authorship.BySplit, TaskID: ref.Task(), AuthorizedBy: owner.Name}
}

// SandboxTask é a tarefa que abriu a sandbox; vazio, foi a pessoa. É o que o
// servidor sabe sozinho, seja qual for a sessão que a sandbox diga ter usado.
func (s *Service) SandboxTask(ctx context.Context, sandboxID string) (string, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	return sb.OriginTask, err
}

// SessionMark é a autoria do que a sessão publica. Quem diz a sessão é a sandbox;
// a tarefa de origem vem sempre do servidor. Sem registro (a sessão que o agentd
// reabre, as anteriores a esta versão ou um agente que não diz a dele), vale a
// origem da sandbox: a de uma tarefa é autônoma.
func (s *Service) SessionMark(ctx context.Context, sb Sandbox, session string) authorship.Mark {
	return s.openedMark(ctx, sb, session).Driven(s.DriverNames(ctx, sb.ID))
}

// DriverNames são os nomes de quem já conduziu a sandbox sem ser o dono.
func (s *Service) DriverNames(ctx context.Context, sandboxID string) []string {
	names := []string{}
	for _, u := range s.drivers(ctx, sandboxID) {
		names = append(names, u.Name)
	}
	return names
}

// Lent diz se alguém além do dono conduz ou já conduziu a sandbox: o agente pode estar fazendo
// o que essa pessoa pediu. Na dúvida, sim.
func (s *Service) Lent(ctx context.Context, sb Sandbox) bool {
	drivers, err := s.store.SandboxDrivers(ctx, sb.ID)
	if err != nil || slices.ContainsFunc(drivers, func(u User) bool { return u.ID != sb.OwnerID }) {
		return true
	}
	// O controle já dado conta antes da primeira tecla, que o Relay leva um instante para contar.
	open, err := s.store.SessionDrives(ctx, DriveFilter{SandboxID: sb.ID})
	return err != nil || slices.ContainsFunc(open, func(d SessionDrive) bool { return d.UserID != sb.OwnerID })
}

// Unattended diz se quem chama trabalha sem ninguém por perto. A origem da sandbox o
// servidor sabe; a sessão é ela quem diz. Uma sessão que não se reconhece conta como de
// tarefa se alguma já rodou ali, e na dúvida também.
func (s *Service) Unattended(ctx context.Context, sb Sandbox, session string) bool {
	if sb.OriginTask != "" || sb.Pool != "" {
		return true
	}
	marks, err := s.store.SessionMarks(ctx, []string{sb.ID})
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível ler a autoria da sessão", "sandbox", sb.ID, "erro", err)
		return true
	}
	autonomous := func(m SessionMark) bool { return m.Mode == authorship.Autonomous }
	if i := slices.IndexFunc(marks, func(m SessionMark) bool { return m.Session == session }); i >= 0 {
		return autonomous(marks[i])
	}
	return slices.ContainsFunc(marks, autonomous)
}

// drivers são as pessoas que conduziram a sandbox sem ser o dono. Quem conduz uma sessão
// alcança as outras, e o agente segue fazendo o que ela pediu: vale para a sandbox
// inteira, e não acaba com o controle.
func (s *Service) drivers(ctx context.Context, sandboxID string) []User {
	drivers, err := s.store.SandboxDrivers(ctx, sandboxID)
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível saber quem conduziu a sandbox", "sandbox", sandboxID, "erro", err)
	}
	return drivers
}

// openedMark é a autoria pelo modo como a sessão abriu.
func (s *Service) openedMark(ctx context.Context, sb Sandbox, session string) authorship.Mark {
	marks := s.sessionMarks(ctx, sb.ID)
	i := slices.IndexFunc(marks, func(m SessionMark) bool { return m.Session == session })
	if i < 0 {
		return s.originMark(ctx, sb, marks)
	}
	mark := marks[i].Mark
	if mark.TaskID == "" {
		mark.TaskID = sb.OriginTask
	}
	return mark
}

func (s *Service) sessionMarks(ctx context.Context, sandboxID string) []SessionMark {
	marks, err := s.store.SessionMarks(ctx, []string{sandboxID})
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível ler a autoria da sessão", "sandbox", sandboxID, "erro", err)
	}
	return marks
}

func (s *Service) originMark(ctx context.Context, sb Sandbox, marks []SessionMark) authorship.Mark {
	mark := authorship.Mark{Mode: authorship.Assisted}
	if launch, err := s.AgentCommand(ctx, sb); err == nil {
		mark.Agent = launch.agent.Name
	}
	if sb.OriginTask == "" {
		return mark
	}
	// A sessão da própria tarefa sabe o que a acionou e quem autorizou.
	if j := slices.IndexFunc(marks, func(m SessionMark) bool { return m.TaskID == sb.OriginTask }); j >= 0 {
		return marks[j].Mark
	}
	mark.Mode, mark.TaskID = authorship.Autonomous, sb.OriginTask
	if owner, err := s.store.GetUser(ctx, sb.OwnerID); err == nil {
		mark.AuthorizedBy = owner.Name
	}
	return mark
}

// AuthorDetail é a autoria como a auditoria a guarda: primeiro a origem da
// sandbox, que o servidor sabe; depois a sessão, que é a sandbox quem informa.
func (s *Service) AuthorDetail(ctx context.Context, sandboxID, session string) string {
	out := "origem=pessoa"
	task, err := s.SandboxTask(ctx, sandboxID)
	switch {
	case err != nil:
		s.log.WarnContext(ctx, "não foi possível ler a tarefa da sandbox", "sandbox", sandboxID, "erro", err)
		out = "origem=desconhecida"
	case task != "":
		out = "origem=tarefa tarefa=" + task
	}
	for _, u := range s.drivers(ctx, sandboxID) {
		out += " conduzida_por=" + u.Email
	}
	if !protocol.ValidID(session) {
		return out + " sessão não informada"
	}
	out += " sessão=" + session
	marks := s.sessionMarks(ctx, sandboxID)
	i := slices.IndexFunc(marks, func(m SessionMark) bool { return m.Session == session })
	if i < 0 {
		return out + " sem registro"
	}
	return out + " modo=" + string(marks[i].Mode) + " agente=" + marks[i].Agent
}

// defaultTrailers marca os commits das sessões que o agentd abre sozinho.
func (s *Service) defaultTrailers(ctx context.Context, sb Sandbox) []string {
	return s.trailers(ctx, sb, s.originMark(ctx, sb, s.sessionMarks(ctx, sb.ID)))
}

// annotated põe em cada sessão o que só o control plane sabe: o modo, quantas sugestões
// esperam o dono e se ela está sendo gravada. O que veio da sandbox não vale.
func (s *Service) annotated(ctx context.Context, sbs []Sandbox) func(sandboxID string, sessions []protocol.SessionInfo) []protocol.SessionInfo {
	ids := make([]string, len(sbs))
	for i, sb := range sbs {
		ids[i] = sb.ID
	}
	marks, err := s.store.SessionMarks(ctx, ids)
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível ler a autoria das sessões", "erro", err)
	}
	modes := map[[2]string]string{}
	for _, m := range marks {
		modes[[2]string{m.SandboxID, m.Session}] = string(m.Mode)
	}
	suggestions, err := s.store.PendingSuggestions(ctx, ids, s.now())
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível contar as sugestões das sessões", "erro", err)
	}
	recording := map[[2]string]bool{}
	open, err := s.store.Recordings(ctx, RecordingFilter{Open: true})
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível saber quais sessões estão sendo gravadas", "erro", err)
	}
	for _, r := range open {
		recording[[2]string{r.SandboxID, r.Session}] = true
	}
	return func(sandboxID string, sessions []protocol.SessionInfo) []protocol.SessionInfo {
		out := slices.Clone(sessions)
		for i := range out {
			key := [2]string{sandboxID, out[i].Name}
			out[i].Mode, out[i].Suggestions, out[i].Recording = modes[key], suggestions[key], recording[key]
		}
		return out
	}
}

// AuditPush registra o push que a sandbox, ou o editor no navegador dela, pediu; o servidor
// git ainda pode recusá-lo.
func (s *Service) AuditPush(ctx context.Context, access GitAccess, session, what string) {
	actor, author := access.Owner, ""
	if e := access.Editor; e.ID != "" {
		// Nada do agente: quem envia pelo editor é a pessoa que o abriu. A tarefa é a da sandbox.
		actor, author = e.OpenedBy, "pelo editor no navegador editor="+e.ID+" aberto_por="+e.OpenedBy.Email
		if access.Task != "" {
			author += " sandbox_da_tarefa=" + access.Task
		}
	} else {
		author = s.AuthorDetail(ctx, access.SandboxID, session)
	}
	s.Audit(ctx, actor, "git.push", access.SandboxID, access.RepoURL+" "+what+" "+author+TeamAccountNote(access.Connection))
}

// AgentMergeRequest é o MR ou PR que o agente pede para abrir.
type AgentMergeRequest struct {
	scm.MergeRequest
	Session string // a que pediu; vazia se o agente não se identifica
	Link    string // da sessão, em Markdown; sai se a política deixar
}

// OpenAgentMergeRequest abre o MR do agente, com o rodapé que a política pede.
// warning conta o que não deu certo num MR que abriu.
func (s *Service) OpenAgentMergeRequest(ctx context.Context, owner User, sb Sandbox, req AgentMergeRequest) (mr scm.CreatedMR, warning string, err error) {
	if err := s.checkPartChange(ctx, sb, req.SourceBranch, req.TargetBranch); err != nil {
		return scm.CreatedMR{}, "", err
	}
	return s.openAgentChange(ctx, owner, sb, req, "")
}

// OpenPartMergeRequest abre o MR do trabalho de uma parte, que a pessoa pediu na interface.
// O texto é do agente, e não dela: valem as mesmas regras do MR que o agente abre.
func (s *Service) OpenPartMergeRequest(ctx context.Context, user User, sb Sandbox, req AgentMergeRequest) error {
	_, _, err := s.openAgentChange(ctx, user, sb, req, user.Name)
	return err
}

// openAgentChange abre o MR com o texto de um agente. asked é quem mandou publicar; vazio,
// foi o próprio agente.
func (s *Service) openAgentChange(ctx context.Context, owner User, sb Sandbox, req AgentMergeRequest, asked string) (mr scm.CreatedMR, warning string, err error) {
	mark, policy := s.SessionMark(ctx, sb, req.Session), s.AuthorshipFor(ctx, sb.TeamID)
	req.ByAgent = true
	note := " " + s.AuthorDetail(ctx, sb.ID, req.Session)
	if asked != "" {
		note += " aberto a pedido da pessoa"
	}
	opened, err := s.openMergeRequest(ctx, owner, sb, req.MergeRequest, note, func(c Connection) string {
		if c.TeamID != "" { // no servidor, tudo aparece como o robô: o rodapé não é opcional
			policy.MergeRequest.Value = true
			mark = s.TeamMark(ctx, mark, owner)
		}
		if asked != "" {
			mark = mark.AskedBy(asked)
		}
		return policy.Compose(policy.MergeRequest, mark, req.Description, req.Link)
	})
	if err != nil {
		return scm.CreatedMR{}, "", err
	}
	if label := policy.Label.Value; label != "" {
		if err := opened.provider.Client.LabelMergeRequest(ctx, opened.account.BaseURL, opened.account.Token, opened.project, opened.IID, label); err != nil {
			s.log.WarnContext(ctx, "o MR saiu sem a label", "sandbox", sb.ID, "label", label, "erro", err)
			warning = fmt.Sprintf("O servidor recusou a label %q; o resto deu certo. Não tente pô-la de outro jeito.", label)
		}
	}
	return opened.CreatedMR, warning, nil
}
