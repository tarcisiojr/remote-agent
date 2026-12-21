package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"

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

// askNext diz ao agente o que fazer depois de perguntar.
const askNext = "Termine a sua vez agora, sem seguir por conta própria no que depende da resposta. " +
	"A resposta chega como a próxima mensagem desta sessão."

// addHumanTools contam à pessoa o andamento e pedem a ela o que o agente não decide sozinho.
func (s *Server) addHumanTools(srv *mcp.Server, sandboxID string) {
	additive, closed := false, false
	mcp.AddTool(srv, &mcp.Tool{
		Name: "report_progress",
		Description: "Registra o andamento do trabalho na atividade desta sandbox, que a pessoa acompanha na plataforma. " +
			"Use nos marcos (plano pronto, testes passando, MR aberto), não a cada passo.",
		Annotations: &mcp.ToolAnnotations{Title: "Contar o andamento", DestructiveHint: &additive, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in progressInput) (*mcp.CallToolResult, linkOutput, error) {
		if err := s.svc.AgentProgress(ctx, sandboxID, in.Text); err != nil {
			return nil, linkOutput{}, s.agentError(sandboxID, err)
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
			return nil, askOutput{}, s.agentError(sandboxID, err)
		}
		out := askOutput{Status: "enviada", Next: askNext}
		if s.automation == nil {
			return nil, out, nil
		}
		task, err := s.automation.CommentIssue(ctx, sandboxID, q.Markdown())
		switch {
		case err == nil:
			out.Issue = cmp.Or(task.IssueURL, fmt.Sprintf("%s#%d", task.Project, task.IssueIID))
		case !errors.Is(err, cp.ErrNotFound): // ErrNotFound: a sandbox não nasceu de uma issue
			// A pergunta já chegou à plataforma; a issue é um canal a mais.
			s.log.Warn("pergunta do agente fora da issue", "sandbox", sandboxID, "erro", err)
		}
		return nil, out, nil
	})
}
