package controlplane

import (
	"context"
	"errors"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// SessionURL é o endereço que abre a sandbox na interface. Só entra quem é dono
// dela. Sem um endereço público, devolve vazio.
func SessionURL(publicURL, sandboxID string) string {
	if !strings.HasPrefix(publicURL, "http") || sandboxID == "" {
		return ""
	}
	return strings.TrimRight(publicURL, "/") + "/#/sandbox/" + sandboxID
}

// SessionLink é o mesmo endereço, em Markdown, para issues e MRs; pode ser vazio.
func SessionLink(publicURL, sandboxID string) string {
	link := SessionURL(publicURL, sandboxID)
	if link == "" {
		return ""
	}
	return "[Acompanhar a sessão do agente](" + link + ") (pede o login de quem é dono dela)"
}

// announce conta na issue que o trabalho começou e onde acompanhar. É um aviso:
// não conseguir publicá-lo não para a tarefa.
func (a *Automation) announce(ctx context.Context, t Trigger, task Task, sandboxID string) {
	link := SessionLink(a.PublicURL, sandboxID)
	if link == "" || task.IssueIID == 0 || a.clients[t.Provider] == nil {
		return
	}
	cred, _, ok, err := a.accounts.Account(ctx, t.Provider, task.OwnerID)
	if err != nil || !ok {
		a.log.Warn("sem conta para avisar o início na issue", "tarefa", task.ID, "erro", err)
		return
	}
	text := signed("Comecei a trabalhar nesta issue.\n\n" + link)
	err = a.clients[t.Provider].CommentIssue(ctx, cred.BaseURL, cred.Token, task.Project, task.IssueIID, text)
	a.commentFailed(ctx, t, err)
}

// commentFailed registra por que um comentário não saiu. A falta de permissão
// aparece no gatilho: só a pessoa pode resolver.
func (a *Automation) commentFailed(ctx context.Context, t Trigger, err error) {
	if err == nil {
		return
	}
	a.log.Warn("não foi possível comentar", "gatilho", t.ID, "erro", err)
	if errors.Is(err, scm.ErrUnauthorized) {
		a.RecordEvent(ctx, t.ID, "atenção: o seu token não deixa o agente comentar; inclua a permissão Issues (leitura e escrita) e conecte de novo em Configurações. Motivo: "+err.Error())
	}
}
