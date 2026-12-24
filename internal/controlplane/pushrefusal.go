package controlplane

import (
	"context"
	"fmt"
	"strings"

	"remote-agents/internal/controlplane/gitpush"
)

// PushRefusal é por que um push não segue ao servidor de código.
type PushRefusal struct {
	// Why é o que o git mostra a quem fez o push; vazio, o push segue.
	Why string
	// Note vai na auditoria, se há o que acrescentar.
	Note string
}

// RefusePush confere o push com as regras do time e da organização, antes de a
// credencial sair. unread é o que impediu de lê-lo até o fim. Onde há o que
// proteger, o que não se consegue conferir é recusado.
func (s *Service) RefusePush(ctx context.Context, access GitAccess, push gitpush.Push, unread error) PushRefusal {
	if part, ok := PartOf(access.Task); ok {
		if refusal := part.refusePush(push, unread); refusal.Why != "" {
			return refusal
		}
	}
	policy, err := s.PolicyFor(ctx, access.TeamID)
	if err != nil {
		s.log.WarnContext(ctx, "push recusado: não foi possível ler as regras", "sandbox", access.SandboxID, "erro", err)
		return PushRefusal{Why: "a plataforma não conseguiu ler as regras deste push; tente de novo"}
	}
	git := policy.Git
	// Sem saber a origem, vale a regra mais restrita.
	origin, err := s.SandboxTask(ctx, access.SandboxID)
	task := origin != "" || err != nil

	// Um MR aberto por uma opção não diria a pedido de quem foi: a conta do time é
	// a mesma para todos, e ali elas nunca passam.
	teamAccount := access.Connection.TeamID != ""
	if teamAccount || git.RefusesOptions(task) {
		where := "nesta sandbox"
		switch {
		case teamAccount:
			where = "com a conta do time"
		case task:
			where = "numa tarefa"
		}
		if unread != nil {
			return PushRefusal{Why: where + ", a plataforma precisa ler o push inteiro: envie menos branches e opções de cada vez, sem assinatura"}
		}
		if refused := push.Unsafe(); len(refused) > 0 {
			return PushRefusal{Why: fmt.Sprintf("%s, o push não aceita a opção %s (só ci.skip, sem valor); para abrir o MR, use a ferramenta open_merge_request", where, refused[0])}
		}
	}
	if !git.Guards(task) {
		return PushRefusal{}
	}
	updates, asks := branchUpdates(push)
	main := ""
	if asks && git.GuardsDefault(task) {
		if main, err = s.defaultBranch(ctx, access); err != nil {
			s.log.WarnContext(ctx, "push recusado: branch padrão desconhecido", "sandbox", access.SandboxID, "erro", err)
			return PushRefusal{
				Why:  "a plataforma não conseguiu confirmar no servidor de código qual é o branch padrão, que é protegido; tente de novo e, se continuar, confira em Configurações se o token da conta permite a leitura do projeto",
				Note: ": branch padrão desconhecido",
			}
		}
	}
	branch, from, refused := git.Refused(updates, main, task)
	if !refused {
		return PushRefusal{}
	}
	return PushRefusal{
		Why:  fmt.Sprintf("%s não deixa publicar direto em %s; envie para outro branch e abra o MR com open_merge_request", from.who(), branch),
		Note: ": branch protegido " + branch,
	}
}

// refusePush recusa o push de uma parte que mexe em outra coisa que não o branch dela. É
// uma regra fixa: sem ela, uma parte mudaria o que a etapa final junta em nome de outra.
func (r PartRef) refusePush(push gitpush.Push, unread error) PushRefusal {
	if unread != nil {
		return PushRefusal{Why: "numa parte de uma tarefa dividida, a plataforma precisa ler o push inteiro: envie só o seu branch"}
	}
	for _, u := range push.Updates {
		if !r.Writes(u.Ref) {
			return PushRefusal{Why: "esta parte de uma tarefa dividida só publica no branch dela, " + r.Branch(), Note: ": fora do branch da parte"}
		}
	}
	return PushRefusal{}
}

// who é o nível, como sujeito de uma frase.
func (o PolicyOrigin) who() string {
	switch o {
	case FromTeam:
		return "o time"
	case FromOrganization:
		return "a organização"
	default:
		return "a plataforma"
	}
}

// branchUpdates são as mudanças do push; asks diz se alguma mexe num branch que
// já existe, o que pede saber qual é o padrão. Apagar também traz zeros no lugar
// do commit novo, e com zeros nos dois o git apaga sem conferir nada: só é criação
// o que tem um commit novo.
func branchUpdates(push gitpush.Push) (updates []BranchUpdate, asks bool) {
	for _, u := range push.Updates {
		creates := zeros(u.Old) && !zeros(u.New)
		asks = asks || !creates && strings.HasPrefix(u.Ref, branchRef)
		updates = append(updates, BranchUpdate{Ref: u.Ref, Creates: creates})
	}
	return updates, asks
}

func zeros(id string) bool { return strings.Trim(id, "0") == "" }

// defaultBranch pergunta ao servidor de código, com a conta da sandbox.
func (s *Service) defaultBranch(ctx context.Context, access GitAccess) (string, error) {
	p, project, err := s.gitProject(access)
	if err != nil {
		return "", err
	}
	return s.branches.Get(ctx, p.Client, access.BaseURL, access.Token, project)
}
