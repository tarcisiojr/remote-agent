package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/adapter"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida de quem é o login de cada agente (ADR 0067). A pasta do login é a mesma em
// todas as sandboxes da pessoa: um agente enganado pode trocá-lo pelo de outra conta. Antes de
// uma sandbox ligar, a plataforma lê a conta por fora dela e, se não é uma que a pessoa já usou,
// pergunta. Token e senha nunca passam por aqui.

// AgentLogin é o que se sabe do login de um agente de uma pessoa.
type AgentLogin struct {
	Agent string
	AgentLoginData
	// Version impede que duas mudanças se percam: zero ainda não foi gravado.
	Version int
}

// AgentLoginData é a parte de AgentLogin que se guarda junta.
type AgentLoginData struct {
	// Accounts são as contas que a pessoa usa: a primeira que se viu e as que ela confirmou.
	// Vazia nelas é o login que não diz de quem é, que ela aceitou assim mesmo.
	Accounts []string `json:"accounts,omitempty"`
	// Found diz se havia um login na última leitura, e Current, de que conta.
	Found   bool   `json:"found,omitempty"`
	Current string `json:"current,omitempty"`
	// SeenAt é quando foi a última leitura.
	SeenAt time.Time `json:"seenAt,omitzero"`
	// Asked é a troca que espera a resposta da pessoa.
	Asked *AskedLogin `json:"asked,omitempty"`
}

// AskedLogin é uma troca de conta que a pessoa ainda não disse se foi ela que fez.
type AskedLogin struct {
	// From é a conta de antes, e To, a de agora; vazia, o login não diz de quem é.
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}

// AgentLoginStore guarda de que contas são os logins dos agentes.
type AgentLoginStore interface {
	// AgentLogins são os de uma pessoa, por agente.
	AgentLogins(ctx context.Context, userID string) ([]AgentLogin, error)
	// PutAgentLogin grava se ninguém mudou desde que foi lido; senão, ErrConflict.
	PutAgentLogin(ctx context.Context, userID string, l AgentLogin) error
}

// LoginChangedError impede uma sandbox de ligar: o login do agente é de outra conta, e a pessoa
// ainda não disse se foi ela. O texto não traz as contas, porque outras pessoas o leem.
type LoginChangedError struct{ Agent string }

func (e *LoginChangedError) Error() string {
	return "o login do " + e.Agent + " mudou de conta, e só o dono da sandbox pode dizer se foi ele, em Configurações, Login dos agentes. Até lá, nenhuma sandbox dele liga. Depois, tente de novo"
}

func (e *LoginChangedError) Unwrap() error { return ErrConflict }

// maxLoginRaces é quantas vezes se recomeça uma mudança que outra atropelou.
const maxLoginRaces = 10

// changeAgentLogin lê, muda e grava o login do agente. Se outro o mudou no meio, começa de novo.
func (s *Service) changeAgentLogin(ctx context.Context, userID, agent string, change func(l *AgentLogin) error) error {
	var err error
	for range maxLoginRaces {
		var list []AgentLogin
		if list, err = s.store.AgentLogins(ctx, userID); err != nil {
			return err
		}
		l := AgentLogin{Agent: agent}
		if i := slices.IndexFunc(list, func(l AgentLogin) bool { return l.Agent == agent }); i >= 0 {
			l = list[i]
		}
		if err = change(&l); err != nil {
			return err
		}
		if err = s.store.PutAgentLogin(ctx, userID, l); !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return err
}

// see anota o que se leu e diz se a troca precisa de uma resposta. first é a primeira conta que
// se conhece, e asks, uma pergunta que ainda não tinha sido feita.
func (l *AgentLogin) see(found bool, account string, now time.Time) (first, asks bool) {
	before := l.Asked
	from := l.Current
	if before != nil {
		from = before.From
	} else if !l.Found && len(l.Accounts) > 0 {
		from = l.Accounts[len(l.Accounts)-1] // saiu, e entrou com outra
	}
	l.Found, l.Current, l.SeenAt, l.Asked = found, account, now, nil
	switch {
	case !found, slices.Contains(l.Accounts, account):
		return false, false
	case len(l.Accounts) == 0:
		if account != "" { // sem ela, não há com o que comparar depois
			l.Accounts = []string{account}
		}
		return account != "", false
	case before != nil && before.To == account:
		l.Asked = before
		return false, false
	}
	l.Asked = &AskedLogin{From: from, To: account, At: now}
	return false, true
}

// checkLogins confere de que contas são os logins que a sandbox vai receber. Quem os lê é um
// container da plataforma: o que uma sandbox dissesse poderia ser mentira. Devolve
// LoginChangedError enquanto a pessoa não responder.
func (s *Service) checkLogins(ctx context.Context, sb Sandbox) error {
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return err
	}
	if !policy.Sandbox.ConfirmLogin.Value {
		return nil
	}
	saved, err := s.prov.SavedLogins(ctx, s.cfg.SandboxImage, LoginVolume(sb.OwnerID))
	if err != nil {
		return fmt.Errorf("não deu para conferir de que conta é o login dos agentes, e por isso a sandbox não ligou: %w", err)
	}
	var refusal error
	for _, a := range adapter.All() {
		if a.LoginFile() == "" {
			continue
		}
		login := protocol.SavedLogin{}
		i := slices.IndexFunc(saved, func(l protocol.SavedLogin) bool { return l.Agent == a.ID() })
		if i >= 0 {
			login = saved[i]
		}
		var first, asks bool
		var now AgentLogin
		err := s.changeAgentLogin(ctx, sb.OwnerID, a.ID(), func(l *AgentLogin) error {
			first, asks = l.see(i >= 0, login.Account, s.now().UTC())
			now = *l
			return nil
		})
		if err != nil {
			return fmt.Errorf("guardando de que conta é o login do %s: %w", a.Name(), err)
		}
		if first {
			s.Audit(ctx, platformUser, "agent_login.first", sb.OwnerID, "agente="+a.ID()+" conta="+login.Account)
		}
		if asks {
			s.Audit(ctx, platformUser, "agent_login.changed", sb.OwnerID, "agente="+a.ID()+" de="+loginName(now.Asked.From)+" para="+loginName(now.Asked.To)+" sandbox="+sb.ID)
			s.Notify(sb.OwnerID, "*O login do "+notify.Plain(a.Name())+" mudou de conta* · Foi você? Nenhuma sandbox sua liga até você responder, em Configurações, Login dos agentes.")
		}
		if now.Asked != nil && refusal == nil {
			refusal = &LoginChangedError{Agent: a.Name()}
		}
	}
	return refusal
}

// loginName é a conta como a auditoria a mostra.
func loginName(account string) string {
	if account == "" {
		return "desconhecida"
	}
	return account
}

// AgentLoginState diz o que se sabe do login de um agente.
type AgentLoginState string

const (
	// AgentLoginApart é o do agente que não divide o login entre as sandboxes.
	AgentLoginApart AgentLoginState = "apart"
	// AgentLoginUnchecked é o do agente cadastrado que divide o login (StateEnv): nenhum
	// adaptador sabe ler de que conta ele é.
	AgentLoginUnchecked AgentLoginState = "unchecked"
	// AgentLoginNone é não haver login, ou nenhuma sandbox ter ligado desde que se confere.
	AgentLoginNone AgentLoginState = "none"
	// AgentLoginUnknown é o login que não diz de que conta é.
	AgentLoginUnknown AgentLoginState = "unknown"
	AgentLoginKnown   AgentLoginState = "known"
	// AgentLoginAsked espera a pessoa dizer se foi ela que trocou de conta.
	AgentLoginAsked AgentLoginState = "asked"
)

// AgentLoginView é o login de um agente como a pessoa o vê.
type AgentLoginView struct {
	Agent string          `json:"agent"`
	Name  string          `json:"name"`
	State AgentLoginState `json:"state"`
	// Account é a conta do login guardado; vazia, ele não diz qual é.
	Account string `json:"account"`
	// Previous é a conta de antes, com State "asked".
	Previous string `json:"previous,omitempty"`
	// AskedAt é quando a troca foi percebida, e SeenAt, a última leitura.
	AskedAt *time.Time `json:"askedAt,omitempty"`
	SeenAt  *time.Time `json:"seenAt,omitempty"`
	// Hint diz como ver, no agente, o id da conta.
	Hint string `json:"hint,omitempty"`
}

// AgentLoginList são os logins da pessoa. Confirm diz se a regra vale em alguma sandbox dela:
// na pessoal ou na de um dos times.
type AgentLoginList struct {
	Confirm Toggle           `json:"confirm"`
	Items   []AgentLoginView `json:"items"`
}

// AgentLogins mostra à pessoa de que conta é o login de cada agente dela.
func (s *Service) AgentLogins(ctx context.Context, user User) (AgentLoginList, error) {
	if err := Authorize(user, ManageAgentLogins, Resource{OwnerID: user.ID}); err != nil {
		return AgentLoginList{}, err
	}
	policy, err := s.PolicyFor(ctx, "")
	if err != nil {
		return AgentLoginList{}, err
	}
	confirm := policy.Sandbox.ConfirmLogin
	for _, m := range user.Teams {
		if confirm.Value {
			break
		}
		if policy, err = s.PolicyFor(ctx, m.TeamID); err != nil {
			return AgentLoginList{}, err
		}
		confirm = policy.Sandbox.ConfirmLogin
	}
	list, err := s.store.AgentLogins(ctx, user.ID)
	if err != nil {
		return AgentLoginList{}, err
	}
	out := AgentLoginList{Confirm: confirm, Items: []AgentLoginView{}}
	for _, a := range adapter.All() {
		v := AgentLoginView{Agent: a.ID(), Name: a.Name(), State: AgentLoginNone, Hint: a.AccountHint()}
		if a.LoginFile() == "" {
			v.State = AgentLoginApart
		} else if i := slices.IndexFunc(list, func(l AgentLogin) bool { return l.Agent == a.ID() }); i >= 0 {
			v.fill(list[i])
		}
		out.Items = append(out.Items, v)
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return AgentLoginList{}, err
	}
	for _, a := range agents {
		if a.Enabled && a.Custom && a.LoginOf == "" && a.StateEnv != "" {
			out.Items = append(out.Items, AgentLoginView{Agent: a.ID, Name: a.Name, State: AgentLoginUnchecked})
		}
	}
	return out, nil
}

func (v *AgentLoginView) fill(l AgentLogin) {
	v.SeenAt, v.Account = &l.SeenAt, l.Current
	switch {
	case l.Asked != nil:
		v.State, v.Previous, v.AskedAt = AgentLoginAsked, l.Asked.From, &l.Asked.At
	case !l.Found:
		v.State = AgentLoginNone
	case l.Current == "":
		v.State = AgentLoginUnknown
	default:
		v.State = AgentLoginKnown
	}
}

// errLoginMoved é a resposta a uma conta que não é mais a do login guardado.
var errLoginMoved = fmt.Errorf("%w: o login mudou de novo; confira a conta que aparece agora", ErrConflict)

// ConfirmAgentLogin é a pessoa dizendo que foi ela que trocou de conta. account é a que ela viu.
func (s *Service) ConfirmAgentLogin(ctx context.Context, user User, agent, account string) error {
	a, err := sharedLogin(user, agent)
	if err != nil {
		return err
	}
	var from string
	err = s.changeAgentLogin(ctx, user.ID, a.ID(), func(l *AgentLogin) error {
		if l.Asked == nil || l.Asked.To != account {
			return errLoginMoved
		}
		from = l.Asked.From
		l.Accounts, l.Asked = append(l.Accounts, account), nil
		return nil
	})
	if err == nil {
		s.Audit(ctx, user, "agent_login.confirm", user.ID, "agente="+a.ID()+" de="+loginName(from)+" para="+loginName(account))
	}
	return err
}

// EraseAgentLogin apaga o login guardado, a pedido da pessoa, e deixa de confiar na conta dele.
// account é a que ela viu. As outras contas dela continuam valendo.
func (s *Service) EraseAgentLogin(ctx context.Context, user User, agent, account string) error {
	a, err := sharedLogin(user, agent)
	if err != nil {
		return err
	}
	seen := func(l *AgentLogin) error {
		if !l.Found || l.Current != account {
			return errLoginMoved
		}
		return nil
	}
	// Antes de apagar: a pessoa decidiu sobre a conta que viu.
	list, err := s.store.AgentLogins(ctx, user.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(l AgentLogin) bool { return l.Agent == a.ID() })
	if i < 0 {
		return errLoginMoved
	}
	if err := seen(&list[i]); err != nil {
		return err
	}
	if err := s.prov.EraseLogin(ctx, s.cfg.SandboxImage, LoginVolume(user.ID), a.LoginFile()); err != nil {
		return fmt.Errorf("apagando o login do %s: %w", a.Name(), err)
	}
	s.Audit(ctx, user, "agent_login.erase", user.ID, "agente="+a.ID()+" conta="+loginName(account))
	return s.changeAgentLogin(ctx, user.ID, a.ID(), func(l *AgentLogin) error {
		l.Accounts = slices.DeleteFunc(l.Accounts, func(known string) bool { return known == account })
		l.Found, l.Current, l.Asked = false, "", nil
		return nil
	})
}

// sharedLogin confere se a pessoa pode decidir e se o agente divide o login entre as sandboxes.
func sharedLogin(user User, agent string) (adapter.Adapter, error) {
	if err := Authorize(user, ManageAgentLogins, Resource{OwnerID: user.ID}); err != nil {
		return nil, err
	}
	a, _ := adapter.ByID(agent)
	if a.LoginFile() == "" {
		return nil, ErrNotFound
	}
	return a, nil
}
