package automation

import (
	"context"
	"errors"
	"strings"

	cp "remote-agents/internal/controlplane"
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
func (a *Service) announce(ctx context.Context, t cp.Trigger, task cp.Task) {
	link := SessionLink(a.PublicURL, task.SandboxID)
	if link == "" || task.IssueIID == 0 || a.client(t) == nil {
		return
	}
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		a.log.Warn("sem conta para avisar o início na issue", "tarefa", task.ID, "erro", err)
		return
	}
	text := a.signed(ctx, t, account, a.noticeMark(ctx, t, task), "Comecei a trabalhar nesta issue.", link)
	err = a.client(t).CommentIssue(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID, text)
	a.commentFailed(ctx, t, account, err)
}

// commentFailed registra por que um comentário não saiu. A falta de permissão
// aparece no gatilho: só quem cuida da conta pode resolver.
func (a *Service) commentFailed(ctx context.Context, t cp.Trigger, account cp.GitAccount, err error) {
	if err == nil {
		return
	}
	a.log.Warn("não foi possível comentar", "gatilho", t.ID, "erro", err)
	if stopped := accountStopped(err); stopped != nil {
		a.RecordEvent(ctx, t.ID, "atenção: "+stopped.Error())
		return
	}
	if errors.Is(err, scm.ErrUnauthorized) {
		fix := "o seu token não deixa o agente comentar; inclua " + needIssues + " e conecte de novo em Configurações"
		if account.Auth == cp.AuthOAuth {
			err = errors.New("o servidor recusou o acesso") // o texto comum fala de token
			fix = "a conta conectada não deixa o agente comentar; no GitHub, quem administra precisa dar ao App " + needIssues + " e instalá-lo no repositório; no GitLab, você precisa desse acesso no projeto"
		}
		if account.TeamID != "" {
			fix = "o token da conta do time não deixa o agente comentar; quem cuida do time pode incluir " + needIssues + " e trocá-lo em Times"
		}
		if account.Auth == cp.AuthInstallation {
			why := "o servidor recusou o acesso"
			if refused, ok := errors.AsType[*scm.HTTPError](err); ok {
				why += " (" + refused.Message + ")"
			}
			err = errors.New(why)
			fix = "a conta do time, por um GitHub App, não deixa o agente comentar; quem administra o App pode dar a ele " + needIssues
		}
		a.RecordEvent(ctx, t.ID, "atenção: "+fix+". Motivo: "+err.Error())
	}
}
