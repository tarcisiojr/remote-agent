package controlplane

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"remote-agents/internal/ids"
)

// EventType é o nome de um evento da plataforma. Os nomes são parte do
// contrato com quem recebe os webhooks: não mudam depois de publicados.
type EventType string

// Eventos que um webhook pode receber.
const (
	EventTaskStarted      EventType = "task.started"
	EventTaskWaiting      EventType = "task.waiting"
	EventTaskCompleted    EventType = "task.completed"
	EventTaskFailed       EventType = "task.failed"
	EventTaskCanceled     EventType = "task.canceled"
	EventSandboxCreated   EventType = "sandbox.created"
	EventSandboxReady     EventType = "sandbox.ready"
	EventSandboxSuspended EventType = "sandbox.suspended"
	EventSandboxExpiring  EventType = "sandbox.expiring"
	EventSandboxDeleted   EventType = "sandbox.deleted"
	EventSandboxFailed    EventType = "sandbox.failed"
	EventSessionWaiting   EventType = "session.waiting"
	EventChangeOpened     EventType = "change.opened"
	// Os de blueprint são os da manutenção dele: uma versão testada passou a valer, ou não.
	EventBlueprintUpdated      EventType = "blueprint.updated"
	EventBlueprintUpdateFailed EventType = "blueprint.update_failed"
	// EventAuditRecorded leva cada registro da auditoria para fora. Só um webhook da
	// organização o recebe.
	EventAuditRecorded EventType = "audit.recorded"
	// EventPing é o teste pedido na tela; ninguém o escolhe.
	EventPing EventType = "ping"
)

// EventTypes são os eventos que se escolhem ao criar um webhook.
var EventTypes = []EventType{
	EventTaskStarted, EventTaskWaiting, EventTaskCompleted, EventTaskFailed, EventTaskCanceled,
	EventSandboxCreated, EventSandboxReady, EventSandboxSuspended, EventSandboxExpiring, EventSandboxDeleted, EventSandboxFailed,
	EventSessionWaiting, EventChangeOpened, EventBlueprintUpdated, EventBlueprintUpdateFailed,
}

// EventsFor são os eventos que um webhook daquele alcance pode escolher.
func EventsFor(scope WebhookScope) []EventType {
	if scope == WebhookOrganization {
		return append(slices.Clone(EventTypes), EventAuditRecorded)
	}
	return EventTypes
}

// EventVersion é a versão do formato dos corpos. Um campo novo não a muda; tirar
// um campo, ou mudar o que ele quer dizer, muda.
const EventVersion = 1

// WebhookEvent é o que um webhook recebe. Data é um dos tipos *EventData abaixo.
//
// Nenhum corpo leva saída de terminal, texto de sessão, instrução, segredo ou
// mensagem de erro: quem recebe está fora da plataforma.
type WebhookEvent struct {
	ID        string    `json:"id"`
	Type      EventType `json:"type"`
	Version   int       `json:"version"`
	Timestamp time.Time `json:"timestamp"`
	Data      any       `json:"data"`
}

// EventPerson é o dono do que mudou.
type EventPerson struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// EventTeam é o time do que mudou.
type EventTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// EventAbout diz de quem é o que mudou.
type EventAbout struct {
	Owner EventPerson `json:"owner"`
	Team  *EventTeam  `json:"team,omitempty"`
}

// EventTitle é um título, que só o dono do recurso lê: quem o escreve é o
// agente ou o evento de fora, e ele conta o que se passa na sessão.
type EventTitle struct {
	Title       string `json:"title,omitempty"`
	TitleHidden bool   `json:"titleHidden,omitempty"`
}

// EventSandbox é a sandbox de um evento.
type EventSandbox struct {
	ID    string       `json:"id"`
	State SandboxState `json:"state"`
	EventTitle
	Blueprint  string `json:"blueprint"`
	Repository string `json:"repository,omitempty"`
	// URL abre a sandbox na plataforma, para quem tem acesso a ela.
	URL string `json:"url,omitempty"`
}

// SandboxEventData é o corpo dos eventos sandbox.*. Em sandbox.deleted, o
// estado é o último que ela teve.
type SandboxEventData struct {
	Sandbox EventSandbox `json:"sandbox"`
	// DeleteAt é quando ela será apagada, em sandbox.expiring.
	DeleteAt *time.Time `json:"deleteAt,omitempty"`
	EventAbout
}

// EventTask é a tarefa autônoma de um evento.
type EventTask struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Source é o que a acionou: gitlab, github, schedule, grafana…
	Source string `json:"source"`
	EventTitle
	Project     string `json:"project"`
	IssueNumber int    `json:"issueNumber,omitempty"`
	IssueURL    string `json:"issueUrl,omitempty"`
	SandboxID   string `json:"sandboxId,omitempty"`
	// Session é o nome da sessão; só vai ao dono, como em EventSession.
	Session string `json:"session,omitempty"`
	URL     string `json:"url,omitempty"`
}

// TaskEventData é o corpo dos eventos task.*.
type TaskEventData struct {
	Task EventTask `json:"task"`
	// Reason é o que a tarefa espera, em task.waiting: o mesmo de
	// session.waiting; limit, uma vaga entre as sandboxes da pessoa; team_limit, uma
	// entre as ligadas do time; ou team_budget, a verba dele.
	Reason string `json:"reason,omitempty"`
	EventAbout
}

// EventSession é a sessão de um evento.
type EventSession struct {
	// Name é o nome da sessão, que como o título só o dono do recurso lê: quem o
	// escreve é a pessoa, ou o evento de fora.
	Name string `json:"name,omitempty"`
	EventTitle
	URL string `json:"url,omitempty"`
}

// SessionEventData é o corpo de session.waiting.
type SessionEventData struct {
	Session EventSession `json:"session"`
	// Reason é approval, question, plan ou error.
	Reason  string       `json:"reason"`
	Sandbox EventSandbox `json:"sandbox"`
	EventAbout
}

// EventChange é o MR ou PR de um evento.
type EventChange struct {
	Source string `json:"source"` // gitlab, github…
	Ref    string `json:"ref"`    // !3, #12
	EventTitle
	URL string `json:"url"`
}

// ChangeEventData é o corpo de change.opened.
type ChangeEventData struct {
	Change  EventChange  `json:"change"`
	Sandbox EventSandbox `json:"sandbox"`
	EventAbout
}

// EventBlueprint é o blueprint de um evento.
type EventBlueprint struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	// Step é onde parou, em blueprint.update_failed: build, scan, test ou save.
	Step string `json:"step,omitempty"`
}

// BlueprintEventData é o corpo dos eventos blueprint.*.
type BlueprintEventData struct {
	Blueprint EventBlueprint `json:"blueprint"`
	// Reason é o que motivou: edit, schedule, fix ou manual.
	Reason string `json:"reason"`
	EventAbout
}

// PingEventData é o corpo de ping.
type PingEventData struct {
	Webhook EventWebhook `json:"webhook"`
}

// EventWebhook é o webhook que pediu o teste.
type EventWebhook struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// EventBodies é o tipo de Data de cada evento, para a especificação da API.
func EventBodies() map[EventType]any {
	out := map[EventType]any{EventSessionWaiting: SessionEventData{}, EventChangeOpened: ChangeEventData{}, EventAuditRecorded: AuditEventData{}, EventPing: PingEventData{}}
	for _, typ := range EventTypes {
		switch kind, _, _ := strings.Cut(string(typ), "."); kind {
		case "sandbox":
			out[typ] = SandboxEventData{}
		case "task":
			out[typ] = TaskEventData{}
		case "blueprint":
			out[typ] = BlueprintEventData{}
		}
	}
	return out
}

// Fact é algo que aconteceu e pode virar evento. O store o descobre na mesma
// transação da mudança, e só monta os corpos se algum webhook o quer.
type Fact struct {
	Type    EventType
	OwnerID string
	TeamID  string
	Sandbox Sandbox
	Task    Task
	// Source é a origem da tarefa: o Provider do gatilho.
	Source  string
	Session EventSession
	Change  Link
	// Blueprint é o dos eventos blueprint.*.
	Blueprint EventBlueprint
	Reason    string
	// Audit é o registro de audit.recorded.
	Audit *AuditEntry
	// Key identifica o que se vê mais de uma vez, como um alerta de pé: o mesmo
	// fato dá sempre o mesmo evento. Vazio, cada fato é um evento.
	Key string
	// At é quando aconteceu; zero é agora.
	At time.Time
}

// SandboxFacts compara a sandbox antes e depois de uma mudança. before nil é a
// criação, e after nil, o fim. A reserva só passa a existir para as pessoas
// quando uma tarefa a pega.
func SandboxFacts(before, after *Sandbox) []Fact {
	seen := func(sb *Sandbox) bool { return sb != nil && sb.Pool == "" }
	fact := func(t EventType, sb *Sandbox) Fact {
		return Fact{Type: t, OwnerID: sb.OwnerID, TeamID: sb.TeamID, Sandbox: *sb}
	}
	var out []Fact
	if !seen(after) {
		if after == nil && seen(before) {
			out = append(out, fact(EventSandboxDeleted, before))
		}
		return out
	}
	if !seen(before) {
		out = append(out, fact(EventSandboxCreated, after))
	} else if before.State == after.State {
		return nil
	}
	switch after.State {
	case StateRunning:
		out = append(out, fact(EventSandboxReady, after))
	case StateSuspended:
		if seen(before) {
			out = append(out, fact(EventSandboxSuspended, after))
		}
	case StateFailed:
		out = append(out, fact(EventSandboxFailed, after))
	}
	return out
}

// ExpiringFacts é a data de exclusão que a sandbox acabou de ganhar, ou que mudou.
func ExpiringFacts(before Retention, after Sandbox) []Fact {
	if after.DeleteAt == nil || before.DeleteAt != nil && before.DeleteAt.Equal(*after.DeleteAt) {
		return nil
	}
	return []Fact{{Type: EventSandboxExpiring, OwnerID: after.OwnerID, TeamID: after.TeamID, Sandbox: after}}
}

// O que uma tarefa na fila espera.
const (
	ReasonLimit      = "limit"       // uma vaga entre as sandboxes da pessoa
	ReasonTeamLimit  = "team_limit"  // uma vaga entre as ligadas do time
	ReasonTeamBudget = "team_budget" // a verba do time
)

// O que mais segura quem está na fila. Só a lista da fila os mostra: a espera começou por um
// dos de cima, e é ele que vai no evento.
const (
	ReasonCheck    = "check"    // o servidor de código não respondeu à conferência
	ReasonRestored = "restored" // veio de um backup, e uma pessoa precisa confirmar
	ReasonOther    = "other"    // o que só o detalhe diz
)

// SlotFacts é a tarefa que entrou na fila por falta de lugar; sem reason, o da pessoa.
func SlotFacts(t Task, reason string) []Fact {
	return []Fact{{Type: EventTaskWaiting, OwnerID: t.OwnerID, Task: t, Reason: cmp.Or(reason, ReasonLimit)}}
}

// taskEvent é o evento de a tarefa chegar a cada estado.
var taskEvent = map[string]EventType{TaskRunning: EventTaskStarted, TaskDone: EventTaskCompleted, TaskFailed: EventTaskFailed, TaskCanceled: EventTaskCanceled}

// TaskFacts compara o estado da tarefa antes e depois; antes é vazio na criação.
func TaskFacts(before string, t Task) []Fact {
	typ, ok := taskEvent[t.State]
	if !ok || before == t.State {
		return nil
	}
	return []Fact{{Type: typ, OwnerID: t.OwnerID, Task: t}}
}

// ChangeFacts é o MR ou PR que a sandbox acabou de abrir. O que o agente só
// liga ao trabalho não diz em que estado está, e não conta.
func ChangeFacts(sb Sandbox, l Link) []Fact {
	if l.Kind != LinkChange || l.State != LinkOpen {
		return nil
	}
	return []Fact{{Type: EventChangeOpened, OwnerID: sb.OwnerID, TeamID: sb.TeamID, Sandbox: sb, Change: l}}
}

// EventBody são as duas formas do corpo de um evento.
type EventBody struct {
	ID   string
	At   time.Time
	Full []byte
	// Hidden não tem os títulos nem o nome da sessão: é o que vai a quem não é o dono do recurso.
	Hidden []byte
}

// For é o corpo que o webhook recebe. Os de time e da organização vão para
// lugares que outras pessoas leem, então não levam título nem sessão, mesmo se o recurso for
// de quem criou o webhook.
func (b EventBody) For(scope WebhookScope) []byte {
	if scope == WebhookPersonal {
		return b.Full
	}
	return b.Hidden
}

// Body monta os corpos do evento. publicURL é o endereço da interface.
func (f Fact) Body(publicURL string, owner EventPerson, team *EventTeam) EventBody {
	out := EventBody{ID: ids.New("evt-"), At: f.At.UTC()}
	if f.At.IsZero() {
		out.At = time.Now().UTC()
	}
	if f.Key != "" {
		sum := sha256.Sum256([]byte(string(f.Type) + "|" + f.Key))
		out.ID = "evt-" + hex.EncodeToString(sum[:13])
	}
	about := EventAbout{Owner: owner, Team: team}
	body := func(titles bool) []byte {
		event := WebhookEvent{ID: out.ID, Type: f.Type, Version: EventVersion, Timestamp: out.At, Data: f.data(publicURL, about, titles)}
		raw, _ := json.Marshal(event) // só textos, números e datas: não falha
		return raw
	}
	out.Full, out.Hidden = body(true), body(false)
	return out
}

func (f Fact) data(publicURL string, about EventAbout, titles bool) any {
	title := func(text string) EventTitle {
		if titles {
			return EventTitle{Title: text}
		}
		return EventTitle{TitleHidden: text != ""}
	}
	session := func(name string) string {
		if titles {
			return name
		}
		return ""
	}
	sandbox := EventSandbox{
		ID: f.Sandbox.ID, State: f.Sandbox.State, EventTitle: title(f.Sandbox.Title), Blueprint: f.Sandbox.Blueprint,
		Repository: outsideURL(f.Sandbox.RepoURL), URL: SessionURL(publicURL, f.Sandbox.ID, ""),
	}
	switch f.Type {
	case EventAuditRecorded:
		return AuditEventData{Entry: f.Audit.Outside()}
	case EventBlueprintUpdated, EventBlueprintUpdateFailed:
		return BlueprintEventData{EventAbout: about, Blueprint: f.Blueprint, Reason: f.Reason}
	case EventTaskStarted, EventTaskWaiting, EventTaskCompleted, EventTaskFailed, EventTaskCanceled:
		return TaskEventData{EventAbout: about, Reason: f.Reason, Task: EventTask{
			ID: f.Task.ID, State: f.Task.State, Source: f.Source, EventTitle: title(f.Task.Title), Project: f.Task.Project,
			IssueNumber: f.Task.IssueIID, IssueURL: outsideURL(f.Task.IssueURL), SandboxID: f.Task.SandboxID, Session: session(f.Task.Session),
			URL: SessionURL(publicURL, f.Task.SandboxID, session(f.Task.Session)),
		}}
	case EventSessionWaiting:
		return SessionEventData{EventAbout: about, Reason: f.Reason, Sandbox: sandbox, Session: EventSession{
			Name: session(f.Session.Name), EventTitle: title(f.Session.Title), URL: SessionURL(publicURL, f.Sandbox.ID, session(f.Session.Name)),
		}}
	case EventChangeOpened:
		return ChangeEventData{EventAbout: about, Sandbox: sandbox, Change: EventChange{
			Source: f.Change.Source, Ref: f.Change.Ref, EventTitle: title(f.Change.Title), URL: outsideURL(f.Change.URL),
		}}
	}
	data := SandboxEventData{EventAbout: about, Sandbox: sandbox}
	if f.Type == EventSandboxExpiring {
		data.DeleteAt = f.Sandbox.DeleteAt
	}
	return data
}

// outsideURL deixa passar só um endereço da web sem credencial: ele vai para
// fora da plataforma.
func outsideURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	return raw
}

// SessionURL é o endereço que abre a sessão na interface; vazio sem um endereço
// público. Só entra quem tem acesso à sandbox.
func SessionURL(publicURL, sandboxID, session string) string {
	if !strings.HasPrefix(publicURL, "http") || sandboxID == "" {
		return ""
	}
	link := strings.TrimRight(publicURL, "/") + "/#/sandbox/" + url.PathEscape(sandboxID)
	if session != "" {
		link += "/" + url.PathEscape(session)
	}
	return link
}

// AlertFacts são os eventos de uma sessão que passou a esperar a pessoa. task é
// a tarefa que roda nela, se houver.
func AlertFacts(sb Sandbox, session EventSession, reason, key string, at time.Time, task *Task) []Fact {
	fact := Fact{Type: EventSessionWaiting, OwnerID: sb.OwnerID, TeamID: sb.TeamID, Sandbox: sb, Session: session, Reason: reason, Key: key, At: at}
	if task == nil {
		return []Fact{fact}
	}
	waiting := fact
	waiting.Type, waiting.TeamID, waiting.Task = EventTaskWaiting, "", *task
	return []Fact{fact, waiting}
}

// IsTask diz se o fato é de uma tarefa: o time e a origem dela vêm do gatilho.
func (f Fact) IsTask() bool { return f.Task.ID != "" }

// SandboxID é a sandbox do fato; vazio se a tarefa ainda não tem uma.
func (f Fact) SandboxID() string { return cmp.Or(f.Sandbox.ID, f.Task.SandboxID) }

// TriggerID é o gatilho da tarefa do fato; vazio nos outros.
func (f Fact) TriggerID() string { return f.Task.TriggerID }

// validEvents confere os eventos escolhidos e os devolve sem repetir, na ordem
// de sempre; nil se algum não existe ou não é daquele alcance.
func validEvents(scope WebhookScope, chosen []EventType) []EventType {
	known := EventsFor(scope)
	for _, e := range chosen {
		if !slices.Contains(known, e) {
			return nil
		}
	}
	return slices.DeleteFunc(slices.Clone(known), func(e EventType) bool { return !slices.Contains(chosen, e) })
}
