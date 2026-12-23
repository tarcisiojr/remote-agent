package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
)

type progressInput struct {
	Text string `json:"text" jsonschema:"o que foi feito ou o passo atual, numa linha (ex.: Testes de integração passando; falta a documentação)"`
}

type askInput struct {
	Question string   `json:"question" jsonschema:"a decisão que a pessoa precisa tomar, com o contexto para decidir sem abrir o código"`
	Options  []string `json:"options,omitempty" jsonschema:"respostas possíveis, se houver; a pessoa pode responder outra coisa"`
}

type askOutput struct {
	Status string `json:"status"`
	// Issue é a issue em que a pergunta também foi publicada.
	Issue string `json:"issue,omitempty"`
	Next  string `json:"next"`
}

type secretInput struct {
	Name   string `json:"name" jsonschema:"nome da variável de ambiente, em MAIÚSCULAS (ex.: STRIPE_TEST_KEY)"`
	Reason string `json:"reason" jsonschema:"para que serve e onde a pessoa a encontra, numa linha"`
}

// secretFile é onde o agentd grava as variáveis salvas com a sandbox ligada.
const secretFile = "~/.remote-agents/env"

// askNext diz ao agente o que fazer depois de perguntar.
const askNext = "Termine a sua vez agora, sem seguir por conta própria no que depende da resposta. " +
	"A resposta chega como a próxima mensagem desta sessão."

// addHumanTools contam à pessoa o andamento e pedem a ela o que o agente não decide sozinho.
func (s *Server) addHumanTools(srv *mcp.Server, sandboxID, session string) {
	s.addSecretTool(srv, sandboxID, session)
	additive, closed := false, false
	mcp.AddTool(srv, &mcp.Tool{
		Name: "report_progress",
		Description: "Registra o andamento do trabalho na atividade desta sandbox, que a pessoa acompanha na plataforma. " +
			"Use nos marcos (plano pronto, testes passando, MR aberto), não a cada passo.",
		Annotations: &mcp.ToolAnnotations{Title: "Contar o andamento", DestructiveHint: &additive, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in progressInput) (*mcp.CallToolResult, linkOutput, error) {
		if err := s.svc.AgentProgress(ctx, sandboxID, in.Text); err != nil {
			return nil, linkOutput{}, s.agentError(ctx, sandboxID, err)
		}
		return nil, linkOutput{Status: "ok"}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "ask_human",
		Description: "Pede uma decisão à pessoa dona desta sandbox, que recebe o aviso na plataforma. " +
			"Se a sandbox nasceu de uma issue, a pergunta também vai para lá. " +
			"Use quando seguir sem a resposta arriscaria trabalho jogado fora; depois de perguntar, termine a sua vez.",
		Annotations: &mcp.ToolAnnotations{Title: "Perguntar à pessoa", DestructiveHint: &additive},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in askInput) (*mcp.CallToolResult, askOutput, error) {
		q, err := s.svc.AgentAsk(ctx, sandboxID, cp.Question{Text: in.Question, Options: in.Options})
		if err != nil {
			return nil, askOutput{}, s.agentError(ctx, sandboxID, err)
		}
		s.svc.NoteSessionLater(ctx, sandboxID, session, q.Text, "")
		out := askOutput{Status: "enviada", Next: askNext}
		if s.automation == nil {
			return nil, out, nil
		}
		task, err := s.automation.AskIssue(ctx, sandboxID, session, q.Markdown())
		switch {
		case err == nil:
			out.Issue = cmp.Or(task.IssueURL, fmt.Sprintf("%s#%d", task.Project, task.IssueIID))
		case !errors.Is(err, cp.ErrNotFound): // ErrNotFound: a sandbox não nasceu de uma issue
			// A pergunta já chegou à plataforma; a issue é um canal a mais.
			s.log.WarnContext(ctx, "pergunta do agente fora da issue", "sandbox", sandboxID, "erro", err)
		}
		return nil, out, nil
	})
}

// addSecretTool deixa o agente pedir uma credencial sem que o valor passe pela conversa.
func (s *Server) addSecretTool(srv *mcp.Server, sandboxID, session string) {
	additive := false
	mcp.AddTool(srv, &mcp.Tool{
		Name: "request_secret",
		Description: "Pede à pessoa uma variável de ambiente que falta (chave de API, senha de teste). " +
			"Ela salva o valor na plataforma, que o entrega a esta sandbox em " + secretFile + ": o valor nunca passa por esta conversa. " +
			"Não peça valores no chat nem por ask_human, e não imprima o valor depois de carregá-lo.",
		Annotations: &mcp.ToolAnnotations{Title: "Pedir uma variável", DestructiveHint: &additive},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in secretInput) (*mcp.CallToolResult, askOutput, error) {
		req, err := s.svc.AgentRequestSecret(ctx, sandboxID, strings.TrimSpace(in.Name), in.Reason)
		if err != nil {
			return nil, askOutput{}, s.agentError(ctx, sandboxID, err)
		}
		load := "set -a; . " + secretFile + "; set +a"
		if req.Delivered {
			return nil, askOutput{Status: "entregue", Next: "A pessoa já tinha a variável. Carregue no shell antes de usar: " + load}, nil
		}
		if req.Off {
			return nil, askOutput{Status: "recusada", Next: "As regras de segurança não deixam esta tarefa receber as variáveis da pessoa, e " + req.Name + " não chegou por outro caminho. Siga sem ela ou, se não der, diga o que falta e termine a sua vez."}, nil
		}
		s.svc.NoteSessionLater(ctx, sandboxID, session, cp.SecretNote(req.Name, req.Reason), req.Name)
		out := askOutput{Status: "pedida", Next: "Termine a sua vez agora. Quando a pessoa salvar a variável, uma mensagem nesta sessão avisa, com o comando para carregá-la."}
		how := "Salve o valor na plataforma, em Configurações > Variáveis."
		if req.Held {
			out.Next = "Esta tarefa só recebe as variáveis que a pessoa liberou, e " + req.Name + " não chegou. Ela foi avisada. Termine a sua vez agora. Quando ela liberar a variável, uma mensagem nesta sessão avisa, com o comando para carregá-la."
			how = "Esta tarefa só recebe as variáveis que o dono do gatilho libera: ele decide na plataforma, em Variáveis, no menu da sandbox."
		}
		if s.automation == nil {
			return nil, out, nil
		}
		text := fmt.Sprintf("O agente precisa da variável `%s`: %s\n\n%s Não escreva o valor aqui.", req.Name, req.Reason, how)
		if task, err := s.automation.CommentIssue(ctx, sandboxID, session, text); err == nil {
			out.Issue = cmp.Or(task.IssueURL, fmt.Sprintf("%s#%d", task.Project, task.IssueIID))
		} else if !errors.Is(err, cp.ErrNotFound) {
			s.log.WarnContext(ctx, "pedido de variável fora da issue", "sandbox", sandboxID, "erro", err)
		}
		return nil, out, nil
	})
}
