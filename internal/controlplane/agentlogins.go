package controlplane

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"time"

	"remote-agents/internal/adapter"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/controlplane/provider"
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
	// Known diz que já houve uma conta, mesmo que a pessoa a tenha apagado: daí em diante, uma
	// que não está em Accounts sempre pergunta.
	Known bool `json:"known,omitempty"`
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
	// Fresh diz que não havia login antes, e From não é uma conta: a pessoa apagou o anterior.
	Fresh bool `json:"fresh,omitempty"`
	// Odd diz que há ali o que nenhum agente grava, como um link: só dá para apagar.
	Odd bool `json:"odd,omitempty"`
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

// sameAccount é adapter.Adapter.SameAccount.
type sameAccount func(known, seen string) (account string, same bool)

// see anota o que se leu, nil sem login, e diz se a troca precisa de uma resposta. first é a
// primeira conta que se conhece, e asks, uma pergunta que ainda não tinha sido feita.
func (l *AgentLogin) see(login *protocol.SavedLogin, same sameAccount, now time.Time) (first, asks bool) {
	before := l.Asked
	next := AskedLogin{From: l.Current, Fresh: !l.Found, At: now}
	switch {
	case before != nil:
		next.From, next.Fresh = before.From, before.Fresh
	case !l.Found && len(l.Accounts) > 0:
		next.From, next.Fresh = l.Accounts[len(l.Accounts)-1], false // saiu, e entrou com outra
	}
	l.Found, l.Current, l.SeenAt, l.Asked = login != nil, "", now, nil
	if login == nil {
		return false, false
	}
	l.Current, next.To, next.Odd = login.Account, login.Account, login.Odd
	switch {
	case login.Odd:
	case l.accepts(login.Account, same):
		return false, false
	case !l.Known && len(l.Accounts) == 0:
		if login.Account != "" { // sem ela, não há com o que comparar depois
			l.Accounts, l.Known = []string{login.Account}, true
		}
		return l.Known, false
	}
	if before != nil && before.To == next.To && before.Odd == next.Odd {
		l.Asked = before
		return false, false
	}
	l.Asked = &next
	return false, true
}

// accepts diz se a conta é uma das que a pessoa aceitou, e guarda a forma que diz mais dela: a
// que só diz a organização, depois de se saber a pessoa, deixaria passar outra pessoa.
func (l *AgentLogin) accepts(account string, same sameAccount) bool {
	if slices.Contains(l.Accounts, account) {
		return true
	}
	for i, known := range l.Accounts {
		if full, ok := same(known, account); ok {
			l.Accounts = slices.Clone(l.Accounts)
			l.Accounts[i] = full
			return true
		}
	}
	return false
}

// checkLogins confere de que contas são os logins que a sandbox vai receber. Devolve
// LoginChangedError enquanto a pessoa não responder.
func (s *Service) checkLogins(ctx context.Context, sb Sandbox) error {
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return err
	}
	if !policy.Sandbox.ConfirmLogin.Value {
		return nil
	}
	asked, err := s.readLogins(ctx, sb.OwnerID, " sandbox="+sb.ID, func(a adapter.Adapter) {
		s.Notify(sb.OwnerID, "*O login do "+notify.Plain(a.Name())+" mudou de conta* · Foi você? Nenhuma sandbox sua liga até você responder, em Configurações, Login dos agentes.")
	})
	if err != nil {
		return fmt.Errorf("não deu para conferir de que conta é o login dos agentes, e por isso a sandbox não ligou: %w", err)
	}
	if asked != nil {
		return &LoginChangedError{Agent: asked.Name()}
	}
	return nil
}

// readLogins lê os logins da pessoa e anota o que mudou. Quem os lê é um container da
// plataforma: o que uma sandbox dissesse poderia ser mentira. asked é o primeiro agente que
// espera uma resposta, se houver; tell roda em cada pergunta nova, e where vai para a auditoria.
func (s *Service) readLogins(ctx context.Context, ownerID, where string, tell func(a adapter.Adapter)) (asked adapter.Adapter, err error) {
	saved, err := s.prov.SavedLogins(ctx, s.cfg.SandboxImage, LoginVolume(ownerID))
	if err != nil {
		return nil, err
	}
	for _, a := range adapter.All() {
		if a.LoginFile() == "" {
			continue
		}
		var login *protocol.SavedLogin
		if i := slices.IndexFunc(saved, func(l protocol.SavedLogin) bool { return l.Agent == a.ID() }); i >= 0 {
			login = &saved[i]
		}
		var first, asks bool
		var now AgentLogin
		err := s.changeAgentLogin(ctx, ownerID, a.ID(), func(l *AgentLogin) error {
			first, asks = l.see(login, a.SameAccount, s.now().UTC())
			now = *l
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("guardando de que conta é o login do %s: %w", a.Name(), err)
		}
		if first {
			s.Audit(ctx, platformUser, "agent_login.first", ownerID, "agente="+a.ID()+" conta="+now.Current)
		}
		if asks {
			s.Audit(ctx, platformUser, "agent_login.changed", ownerID, "agente="+a.ID()+" de="+now.Asked.before()+" para="+loginName(now.Asked.To)+where)
			tell(a)
		}
		if now.Asked != nil && asked == nil {
			asked = a
		}
	}
	return asked, nil
}

// before é a conta de antes como a auditoria a mostra.
func (a AskedLogin) before() string {
	if a.Fresh {
		return "nenhuma"
	}
	return loginName(a.From)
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
	// Fresh diz que não havia login antes: a pessoa apagou o anterior.
	Fresh bool `json:"fresh,omitempty"`
	// Odd diz que no lugar do login há o que nenhum agente grava: só dá para apagar.
	Odd bool `json:"odd,omitempty"`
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
		v.State, v.Previous, v.AskedAt, v.Fresh, v.Odd = AgentLoginAsked, l.Asked.From, &l.Asked.At, l.Asked.Fresh, l.Asked.Odd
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
		if l.Asked.Odd {
			return fmt.Errorf("%w: o que há no lugar do login não é um login, e só dá para apagá-lo", ErrConflict)
		}
		from = l.Asked.before()
		l.Accounts, l.Asked, l.Known = append(l.Accounts, account), nil, true
		return nil
	})
	if err == nil {
		s.Audit(ctx, user, "agent_login.confirm", user.ID, "agente="+a.ID()+" de="+from+" para="+loginName(account))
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
	err = s.prov.EraseLogin(ctx, s.cfg.SandboxImage, LoginVolume(user.ID), protocol.SavedLogin{Agent: a.ID(), Account: account})
	if errors.Is(err, provider.ErrOtherLogin) {
		// Uma sandbox o trocou depois da última leitura: a tela passa a mostrar a conta de agora.
		if _, err := s.readLogins(ctx, user.ID, "", func(adapter.Adapter) {}); err != nil {
			return fmt.Errorf("o login mudou, e não deu para ler de que conta é: %w", err)
		}
		return errLoginMoved
	}
	if errors.Is(err, provider.ErrLoginNotOwned) {
		// Só acontece onde a limpeza não roda como root, e o Docker da sandbox gravou ali.
		return fmt.Errorf("%w: a pasta %s do seu login tem arquivos de outro usuário do sistema, e a plataforma não consegue apagá-la. Apague-a como root por uma sandbox ligada ou peça a um administrador, no volume %s", ErrConflict, path.Dir(a.LoginFile()), LoginVolume(user.ID))
	}
	if err != nil {
		return fmt.Errorf("apagando o login do %s: %w", a.Name(), err)
	}
	s.Audit(ctx, user, "agent_login.erase", user.ID, "agente="+a.ID()+" conta="+loginName(account))
	return s.changeAgentLogin(ctx, user.ID, a.ID(), func(l *AgentLogin) error {
		l.Accounts = slices.DeleteFunc(l.Accounts, func(known string) bool {
			_, same := a.SameAccount(known, account)
			return same
		})
		l.Found, l.Current, l.Asked, l.Known = false, "", nil, true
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
