package automation

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"remote-agents/internal/adapter"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// CreateTriggerRequest é o pedido de um novo gatilho.
type CreateTriggerRequest struct {
	// Source é a ferramenta que envia os eventos; vazio é o servidor do repositório.
	Source  string `json:"source"`
	Name    string `json:"name"`
	RepoURL string `json:"repoUrl"`
	// ConnectionID é a conta de código com que o agente age; vazio, a
	// plataforma escolhe pelo endereço do repositório.
	ConnectionID string `json:"connectionId"`
	Label        string `json:"label"`
	Blueprint    string `json:"blueprint"`
	// Agent é o agente homologado das tarefas; vazio, o padrão da sandbox.
	Agent          string `json:"agent"`
	PermissionMode string `json:"permissionMode"`
	// AllowedUsers são os usuários do servidor que podem acionar além do dono.
	AllowedUsers []string `json:"allowedUsers"`
	// Instructions dizem ao agente o que fazer com os eventos.
	Instructions string `json:"instructions"`
	// Playbook entra no lugar de Instructions; ausente, valem elas.
	Playbook *PlaybookChoice `json:"playbook"`
	// Listen e Mention dizem o que aciona o agente; ver Trigger.
	Listen  string `json:"listen"`
	Mention string `json:"mention"`
	// TeamID é o time que vê o gatilho e as sandboxes dele; vazio, é pessoal.
	TeamID string `json:"teamId"`
	// Review liga o revisor de MRs e PRs; ausente, ele fica desligado.
	Review *cp.TriggerReview `json:"review"`
	// Fix liga a correção do CI dos MRs e PRs das tarefas; ausente, ela fica desligada.
	Fix *cp.TriggerFix `json:"fix"`
	// WaitDays é por quantos dias uma tarefa espera na fila (1 a 90); ausente, 35.
	WaitDays int `json:"waitDays"`
	// Prints deixa o agente publicar prints no MR das tarefas; ausente, ele não publica.
	Prints *cp.TriggerPrints `json:"prints"`
	// Variables são as variáveis do dono que as tarefas recebem; ausente, nenhuma. Um token
	// de API só cria assim.
	Variables *cp.VariableChoice `json:"variables"`
}

// maxTriggerInstructions limita as instruções: elas seguem no prompt da tarefa.
const maxTriggerInstructions = 3000

func cleanInstructions(text string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if utf8.RuneCountInString(text) > maxTriggerInstructions || strings.ContainsFunc(text, cp.HiddenRune) {
		return "", fmt.Errorf("%w: as instruções devem ter até %d caracteres, sem caracteres invisíveis", cp.ErrInvalidInput, maxTriggerInstructions)
	}
	return text, nil
}

// maxAllowedUsers limita quantas contas acionam um gatilho.
const maxAllowedUsers = 50

// usernamePattern aceita os usuários do GitLab e do GitHub, inclusive "app[bot]".
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,254}(\[bot\])?$`)

// cleanUsers confere a lista e tira o "@" inicial e as repetições.
func cleanUsers(users []string) ([]string, error) {
	out := []string{}
	for _, u := range users {
		u = strings.TrimPrefix(strings.TrimSpace(u), "@")
		if !usernamePattern.MatchString(u) {
			return nil, fmt.Errorf("%w: %q não é um usuário válido", cp.ErrInvalidInput, u)
		}
		if !containsFold(out, u) {
			out = append(out, u)
		}
	}
	if len(out) > maxAllowedUsers {
		return nil, fmt.Errorf("%w: até %d pessoas por gatilho", cp.ErrInvalidInput, maxAllowedUsers)
	}
	return out, nil
}

func containsFold(users []string, name string) bool {
	return slices.ContainsFunc(users, func(u string) bool { return strings.EqualFold(u, name) })
}

var labelPattern = regexp.MustCompile(`^[\p{L}\p{N} ._:/-]{1,64}$`)

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// hookSecret deriva o segredo do webhook da chave do servidor. Conferir a
// assinatura do GitHub exige o segredo, e assim ele não fica no banco.
func (a *Service) hookSecret(triggerID string) string { return a.hookSecrets(triggerID)[0] }

// hookSecrets são os segredos aceitos: o da chave atual e, enquanto dura a troca
// dela, o da anterior, que continua configurado no servidor de código.
func (a *Service) hookSecrets(triggerID string) []string {
	var out []string
	for _, key := range a.keys.All() {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("webhook:" + triggerID))
		out = append(out, hex.EncodeToString(mac.Sum(nil)))
	}
	return out
}

// providerOf diz de qual servidor é o repositório: o da conta escolhida, que
// também reconhece um servidor próprio. Sem conta e na dúvida, vale o primeiro
// do registro.
func (a *Service) providerOf(c cp.Connection, repoURL string) (string, error) {
	if c.Provider != "" {
		return c.Provider, nil
	}
	for _, p := range a.scm {
		if p.Hosts(repoURL) {
			return p.ID, nil
		}
	}
	if len(a.scm) == 0 {
		return "", fmt.Errorf("%w: a instalação não tem servidores de código", cp.ErrInvalidInput)
	}
	return a.scm[0].ID, nil
}

// CreateTrigger registra o gatilho e devolve o segredo do webhook (mostrado uma vez só).
func (a *Service) CreateTrigger(ctx context.Context, user cp.User, req CreateTriggerRequest) (cp.Trigger, string, error) {
	if err := cp.CheckUse(user, req.TeamID); err != nil {
		return cp.Trigger{}, "", err
	}
	if req.Label == "" {
		req.Label = "agent"
	}
	if req.PermissionMode == "" {
		req.PermissionMode = adapter.ModeAutonomous
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Source != "" {
		instructions := req.Instructions
		if req.Playbook != nil { // o texto dele é conferido mais abaixo
			instructions = req.Playbook.ID
		}
		if err := checkTool(req.Source, req.Name, instructions); err != nil {
			return cp.Trigger{}, "", err
		}
		req.Label, req.AllowedUsers, req.Listen = "", nil, ""
	} else {
		req.Name = ""
	}
	if req.Source == "" && (req.RepoURL == "" || !labelPattern.MatchString(req.Label)) || !adapter.ValidPermissionMode(req.PermissionMode) {
		return cp.Trigger{}, "", fmt.Errorf("%w: informe o repositório, uma label válida e um modo de permissão aceito", cp.ErrInvalidInput)
	}
	if err := cp.ValidateRepoURL(req.RepoURL); err != nil {
		return cp.Trigger{}, "", err
	}
	if err := a.blueprints.Check(ctx, user, req.Blueprint); err != nil {
		return cp.Trigger{}, "", err
	}
	if err := a.svc.CheckTaskAgent(ctx, req.Agent); err != nil {
		return cp.Trigger{}, "", err
	}
	users, err := cleanUsers(req.AllowedUsers)
	if err != nil {
		return cp.Trigger{}, "", err
	}
	instructions, err := cleanInstructions(req.Instructions)
	if err != nil {
		return cp.Trigger{}, "", err
	}
	listen, mention, err := cleanListen(req.Listen, req.Mention)
	if err != nil {
		return cp.Trigger{}, "", err
	}
	conn, err := cp.BindConnection(ctx, a.accounts, cp.RepoUse{OwnerID: user.ID, TeamID: req.TeamID, ConnectionID: req.ConnectionID, RepoURL: req.RepoURL, New: true, Unattended: true, ByToken: user.Token != nil})
	if err != nil {
		return cp.Trigger{}, "", err
	}
	provider := req.Source
	if provider == "" {
		if provider, err = a.providerOf(conn, req.RepoURL); err != nil {
			return cp.Trigger{}, "", err
		}
	}
	id := ids.New("trg-")
	secret := a.hookSecret(id)
	t := cp.Trigger{
		ID: id, Provider: provider, Name: req.Name, OwnerID: user.ID, TeamID: req.TeamID, RepoURL: req.RepoURL, ConnectionID: conn.ID, Label: req.Label,
		Blueprint: req.Blueprint, Agent: req.Agent, PermissionMode: req.PermissionMode, SecretHash: hashSecret(secret), AllowedUsers: users,
		Instructions: instructions, Listen: listen, Mention: mention, Review: req.Review, Fix: req.Fix, Prints: req.Prints, WaitDays: cp.WaitDaysOr(req.WaitDays),
	}
	if err := checkWaitDays(t.WaitDays); err != nil {
		return cp.Trigger{}, "", err
	}
	if req.Playbook != nil {
		if instructions != "" {
			return cp.Trigger{}, "", errPlaybookOrText
		}
		if err := a.choosePlaybook(ctx, user, &t, *req.Playbook, t.TeamID); err != nil {
			return cp.Trigger{}, "", err
		}
	}
	if t.Review != nil {
		if err := a.checkReview(ctx, t); err != nil {
			return cp.Trigger{}, "", err
		}
	}
	if t.Fix != nil {
		if err := a.checkFixRules(ctx, t, t.Fix); err != nil {
			return cp.Trigger{}, "", err
		}
	}
	if t.Prints != nil {
		if err := a.checkPrints(ctx, t, t.Prints); err != nil {
			return cp.Trigger{}, "", err
		}
	}
	if t.OwnVariables, err = a.chooseVariables(ctx, user, cp.Trigger{OwnerID: user.ID, TeamID: req.TeamID}, req.Variables); err != nil {
		return cp.Trigger{}, "", err
	}
	if err := a.checkCommanders(ctx, t, conn); err != nil {
		return cp.Trigger{}, "", err
	}
	if err := a.store.CreateTrigger(ctx, t); err != nil {
		return cp.Trigger{}, "", err
	}
	a.svc.Audit(ctx, user, "trigger.create", t.ID, strings.TrimSpace(req.Name+" "+req.RepoURL)+createdWith(t.Playbook)+cp.TeamAccountNote(conn))
	created, err := a.store.GetTrigger(ctx, t.ID)
	return created, secret, err
}

var errPlaybookOrText = fmt.Errorf("%w: envie um playbook ou as instruções, e não os dois", cp.ErrInvalidInput)

// TriggerPatch traz só o que muda em um gatilho; nil mantém o valor atual.
type TriggerPatch struct {
	// AllowedUsers é quem, além do dono, aciona o gatilho.
	AllowedUsers *[]string `json:"allowedUsers"`
	Instructions *string   `json:"instructions"`
	// Playbook troca o playbook, a versão ou os valores. Enviar Instructions volta às
	// instruções soltas.
	Playbook *PlaybookChoice `json:"playbook"`
	Listen   *string         `json:"listen"`
	Mention  *string         `json:"mention"`
	// Agent troca o agente das próximas tarefas; "" volta ao padrão.
	Agent *string `json:"agent"`
	// Warm é quantas sandboxes de reserva o gatilho mantém prontas (0 a 2).
	Warm *int `json:"warm"`
	// ConnectionID troca a conta de código do gatilho e das sandboxes dele.
	ConnectionID *string `json:"connectionId"`
	// Review liga ou muda o revisor de MRs e PRs.
	Review *cp.TriggerReview `json:"review"`
	// ReviewOff desliga o revisor.
	ReviewOff bool `json:"reviewOff"`
	// Fix liga ou muda a correção do CI.
	Fix *cp.TriggerFix `json:"fix"`
	// FixOff desliga a correção.
	FixOff bool `json:"fixOff"`
	// WaitDays muda por quantos dias uma tarefa espera na fila (1 a 90). Vale também para as
	// que já esperam.
	WaitDays *int `json:"waitDays"`
	// Prints liga ou muda a publicação de prints pelo agente.
	Prints *cp.TriggerPrints `json:"prints"`
	// PrintsOff a desliga.
	PrintsOff bool `json:"printsOff"`
	// Variables troca as variáveis do dono que as tarefas recebem. Só ele a envia, e não por
	// um token de API. Fechar vale também para as sandboxes que já existem.
	Variables *cp.VariableChoice `json:"variables"`
}

// chooseVariables confere a escolha para o gatilho t; ausente, fica a que ele tem.
func (a *Service) chooseVariables(ctx context.Context, user cp.User, t cp.Trigger, choice *cp.VariableChoice) (cp.VariableChoice, error) {
	if choice == nil {
		if t.ID == "" {
			return cp.VariableChoice{Mode: cp.VariablesNone}, nil
		}
		return t.OwnVariables, nil // com a marca de que ninguém a reviu, se houver
	}
	next, err := choice.Clean()
	if err != nil {
		return cp.VariableChoice{}, err
	}
	return next, a.svc.CheckTaskVariables(ctx, user, t, next)
}

// UpdateTrigger muda um gatilho. O agente age em nome do dono: só ele diz quem
// mais o comanda (AllowedUsers) e com que conta (ConnectionID), nem um maintainer nem um administrador.
// Confere tudo antes de gravar.
func (a *Service) UpdateTrigger(ctx context.Context, user cp.User, id string, p TriggerPatch) (cp.Trigger, error) {
	t, err := a.trigger(ctx, user, cp.EditTrigger, id)
	if err != nil {
		return cp.Trigger{}, err
	}
	if err := a.checkToken(ctx, user, t); err != nil {
		return cp.Trigger{}, err
	}
	old := t
	if p.AllowedUsers != nil {
		if err := cp.Authorize(user, cp.LendTrigger, t.Resource()); err != nil {
			return cp.Trigger{}, err
		}
		if t.AllowedUsers, err = cleanUsers(*p.AllowedUsers); err != nil {
			return cp.Trigger{}, err
		}
	}
	if p.Instructions != nil {
		if t.Instructions, err = cleanInstructions(*p.Instructions); err != nil {
			return cp.Trigger{}, err
		}
		if p.Playbook != nil {
			return cp.Trigger{}, errPlaybookOrText
		}
		t.Playbook = nil
	}
	if p.Playbook != nil {
		if err := a.choosePlaybook(ctx, user, &t, *p.Playbook, t.TeamID); err != nil {
			return cp.Trigger{}, err
		}
	}
	conn, err := a.newAccount(ctx, user, t, p.ConnectionID)
	if err != nil {
		return cp.Trigger{}, err
	}
	if err := a.keepsCommanders(ctx, t, p, conn); err != nil {
		return cp.Trigger{}, err
	}
	listens := p.Listen != nil || p.Mention != nil
	if listens {
		if t, err = setListen(t, p); err != nil {
			return cp.Trigger{}, err
		}
	}
	if p.Agent != nil {
		if err := a.svc.CheckTaskAgent(ctx, *p.Agent); err != nil {
			return cp.Trigger{}, err
		}
		t.Agent = *p.Agent
	}
	if p.Review != nil {
		if p.ReviewOff {
			return cp.Trigger{}, fmt.Errorf("%w: envie review ou reviewOff, e não os dois", cp.ErrInvalidInput)
		}
		if err := a.checkReview(ctx, t); err != nil {
			return cp.Trigger{}, err
		}
	}
	if p.Fix != nil {
		if p.FixOff {
			return cp.Trigger{}, fmt.Errorf("%w: envie fix ou fixOff, e não os dois", cp.ErrInvalidInput)
		}
		if err := a.checkFixRules(ctx, t, p.Fix); err != nil {
			return cp.Trigger{}, err
		}
	}
	if p.Prints != nil {
		if p.PrintsOff {
			return cp.Trigger{}, fmt.Errorf("%w: envie prints ou printsOff, e não os dois", cp.ErrInvalidInput)
		}
		uses := t
		if p.ConnectionID != nil {
			uses.ConnectionID = conn.ID
		}
		if err := a.checkPrints(ctx, uses, p.Prints); err != nil {
			return cp.Trigger{}, err
		}
	}
	own, err := a.chooseVariables(ctx, user, t, p.Variables)
	if err != nil {
		return cp.Trigger{}, err
	}
	if p.Warm != nil && (*p.Warm < 0 || *p.Warm > cp.MaxWarm) {
		return cp.Trigger{}, fmt.Errorf("%w: as reservas vão de 0 a %d", cp.ErrInvalidInput, cp.MaxWarm)
	}
	// Antes do resto: se algo adiante falhar, o que fechou já está fechado.
	if t.OwnVariables.Changes(own) {
		if err := a.store.SetTriggerVariables(ctx, id, own); err != nil {
			return cp.Trigger{}, err
		}
		t.OwnVariables = own
		a.svc.Audit(ctx, user, "trigger.variables", id, own.Summary())
		a.svc.RefreshOwnVariables(t.OwnerID)
	}
	if p.WaitDays != nil {
		if err := checkWaitDays(*p.WaitDays); err != nil {
			return cp.Trigger{}, err
		}
		if err := a.store.SetTriggerWaitDays(ctx, id, *p.WaitDays); err != nil {
			return cp.Trigger{}, err
		}
		t.WaitDays = *p.WaitDays
		a.svc.Audit(ctx, user, "trigger.wait_days", id, strconv.Itoa(t.WaitDays))
	}
	if p.Warm != nil {
		if err := a.store.SetTriggerWarm(ctx, id, *p.Warm); err != nil {
			return cp.Trigger{}, err
		}
		t.Warm = *p.Warm
		a.svc.Audit(ctx, user, "trigger.warm", id, strconv.Itoa(t.Warm))
	}
	if p.ConnectionID != nil && conn.ID != t.ConnectionID {
		if err := a.store.SetTriggerConnection(ctx, id, t.ConnectionID, conn.ID); err != nil {
			return cp.Trigger{}, err
		}
		t.ConnectionID = conn.ID
		a.svc.Audit(ctx, user, "trigger.connection", id, conn.Name+" ("+conn.ID+")"+cp.TeamAccountNote(conn))
	}
	if p.AllowedUsers != nil {
		if err := a.store.SetTriggerUsers(ctx, id, t.AllowedUsers); err != nil {
			return cp.Trigger{}, err
		}
		a.svc.Audit(ctx, user, "trigger.users", id, strings.Join(t.AllowedUsers, " "))
	}
	if p.Instructions != nil || p.Playbook != nil {
		err := a.store.SetTriggerInstructions(ctx, old, t.Instructions, t.Playbook)
		if errors.Is(err, cp.ErrConflict) {
			err = fmt.Errorf("%w: o playbook deste gatilho mudou enquanto você editava; abra de novo", cp.ErrConflict)
		}
		if err != nil {
			return cp.Trigger{}, err
		}
		a.svc.Audit(ctx, user, "trigger.instructions", id, playbookNote(t.Playbook))
	}
	if listens {
		if err := a.store.SetTriggerListen(ctx, id, t.Listen, t.Mention); err != nil {
			return cp.Trigger{}, err
		}
		a.svc.Audit(ctx, user, "trigger.listen", id, strings.TrimSpace(t.Listen+" "+t.Mention))
	}
	if p.Agent != nil {
		if err := a.store.SetTriggerAgent(ctx, id, t.Agent); err != nil {
			return cp.Trigger{}, err
		}
		a.svc.Audit(ctx, user, "trigger.agent", id, t.Agent)
	}
	if p.Review != nil || p.ReviewOff {
		if err := a.store.SetTriggerReview(ctx, id, p.Review); err != nil {
			return cp.Trigger{}, err
		}
		t.Review = p.Review
		detail := "desligado"
		if t.Review != nil {
			detail = fmt.Sprintf("ligado, a cada push: %t", t.Review.EveryPush)
		}
		a.svc.Audit(ctx, user, "trigger.review", id, detail)
	}
	if p.Fix != nil || p.FixOff {
		if err := a.store.SetTriggerFix(ctx, id, p.Fix); err != nil {
			return cp.Trigger{}, err
		}
		t.Fix = p.Fix
		detail := "desligada"
		if t.Fix != nil {
			detail = "ligada, " + attempts(t.Fix.Attempts) + " por MR"
		}
		a.svc.Audit(ctx, user, "trigger.fix", id, detail)
	}
	if p.Prints != nil || p.PrintsOff {
		if err := a.store.SetTriggerPrints(ctx, id, p.Prints); err != nil {
			return cp.Trigger{}, err
		}
		t.Prints = p.Prints
		detail := "o agente não publica prints"
		if t.Prints != nil {
			detail = fmt.Sprintf("o agente publica até %d prints por MR, visíveis para %s", t.Prints.Max, t.Prints.Audience.Who())
		}
		a.svc.Audit(ctx, user, "trigger.prints", id, detail)
	}
	return t, nil
}

func checkWaitDays(days int) error {
	if days < 1 || days > cp.MaxWaitDays {
		return fmt.Errorf("%w: o prazo na fila vai de 1 a %d dias", cp.ErrInvalidInput, cp.MaxWaitDays)
	}
	return nil
}

// errTeamAccountByToken recusa a um token de API mudar o que age com a conta do time.
var errTeamAccountByToken = fmt.Errorf("%w: este gatilho ou agendamento age com a conta de código do time, e só pode ser alterado pela interface; o token pode apagá-lo e, se é um agendamento, pausá-lo ou executá-lo como está", cp.ErrTokenForbidden)

// checkToken recusa a alteração, por um token de API, de um gatilho que age com a
// conta de um time: mudar onde ou o que ele faz seria usá-la.
func (a *Service) checkToken(ctx context.Context, user cp.User, t cp.Trigger) error {
	if user.Token == nil || t.ConnectionID == "" {
		return nil
	}
	c, err := a.store.GetConnection(ctx, t.ConnectionID)
	switch {
	case errors.Is(err, cp.ErrNotFound): // apagada, não serve a ninguém
		return nil
	case err != nil:
		return err
	case c.TeamID != "":
		return errTeamAccountByToken
	}
	return nil
}

// accountNote diz, na auditoria, se a conta é de um time.
func (a *Service) accountNote(ctx context.Context, connectionID string) string {
	c, err := a.store.GetConnection(ctx, connectionID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		a.log.WarnContext(ctx, "não foi possível dizer na auditoria de quem é a conta", "conta", connectionID, "erro", err)
	}
	return cp.TeamAccountNote(c)
}

// checkCommanders recusa o gatilho com a conta c, de um time, que ninguém comandaria.
func (a *Service) checkCommanders(ctx context.Context, t cp.Trigger, c cp.Connection) error {
	who, err := a.accounts.Commanders(ctx, t, c)
	if err != nil {
		return err
	}
	return cp.CheckCommanders(t, c, who)
}

// keepsCommanders confere se, com a conta (conn) ou a lista de liberados nova, o
// gatilho ainda tem quem o comande.
func (a *Service) keepsCommanders(ctx context.Context, t cp.Trigger, p TriggerPatch, conn cp.Connection) error {
	if p.ConnectionID == nil && p.AllowedUsers == nil {
		return nil
	}
	if p.ConnectionID == nil {
		var err error
		if conn, err = a.store.GetConnection(ctx, t.ConnectionID); errors.Is(err, cp.ErrNotFound) {
			return nil // sem conta, ou com uma apagada: a escolha dela é que confere
		} else if err != nil {
			return err
		}
	}
	return a.checkCommanders(ctx, t, conn)
}

// newAccount confere a conta que a pessoa escolheu para o gatilho; nil não a
// troca. Ela é do dono ou do time dele, e só ele a escolhe.
func (a *Service) newAccount(ctx context.Context, user cp.User, t cp.Trigger, id *string) (cp.Connection, error) {
	if id == nil {
		return cp.Connection{}, nil
	}
	if err := cp.Authorize(user, cp.ChooseTriggerAccount, t.Resource()); err != nil {
		return cp.Connection{}, err
	}
	if *id == "" || t.RepoURL == "" {
		return cp.Connection{}, fmt.Errorf("%w: escolha uma conta para um gatilho com repositório", cp.ErrInvalidInput)
	}
	c, err := a.accounts.Connection(ctx, cp.RepoUse{OwnerID: t.OwnerID, TeamID: t.TeamID, ConnectionID: *id, RepoURL: t.RepoURL, Unattended: true})
	if err != nil {
		return cp.Connection{}, err
	}
	return c, cp.CheckTriggerServer(a.scm, t.Provider, c)
}

// trigger devolve o gatilho se a pessoa puder fazer a ação nele.
func (a *Service) trigger(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Trigger, error) {
	t, err := a.store.GetTrigger(ctx, id)
	if err != nil {
		return cp.Trigger{}, err
	}
	if err := cp.Authorize(user, action, t.Resource()); err != nil {
		return cp.Trigger{}, err
	}
	return t, nil
}

// DeleteTrigger remove um gatilho.
func (a *Service) DeleteTrigger(ctx context.Context, user cp.User, id string) error {
	t, err := a.trigger(ctx, user, cp.DeleteTrigger, id)
	if err != nil {
		return err
	}
	if err := a.store.DeleteTrigger(ctx, id); err != nil {
		return err
	}
	action := "trigger.delete"
	if t.IsSchedule() {
		action = "schedule.delete"
	}
	a.svc.Audit(ctx, user, action, id, t.Name)
	return nil
}

// States diz, na ordem de list, com que conta cada gatilho ou agendamento age,
// quem o comanda e, se ele está parado, por quê.
func (a *Service) States(ctx context.Context, list ...cp.Trigger) ([]cp.TriggerState, error) {
	return a.accounts.TriggerStates(ctx, list)
}

// ListTriggers devolve os gatilhos da pessoa e os dos times dela.
func (a *Service) ListTriggers(ctx context.Context, user cp.User) ([]cp.Trigger, error) {
	all, err := a.store.ListTriggers(ctx, cp.ReachOf(user, cp.ViewTrigger))
	return slices.DeleteFunc(all, cp.Trigger.IsSchedule), err
}
