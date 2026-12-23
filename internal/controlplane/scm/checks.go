package scm

import (
	"context"
	"errors"
)

// Este arquivo tem o que a plataforma lê do CI de um MR ou PR que ela abriu.

// ErrLogTooLarge indica um log cujo fim não se alcançou.
var ErrLogTooLarge = errors.New("o log é grande demais para ler")

// CheckEvent é um pipeline que terminou. Só diz onde olhar: quem decide lê o estado na
// API, porque o evento pode ser antigo ou de outro commit.
type CheckEvent struct {
	Project string
	Branch  string
}

// Estados do CI de um commit.
const (
	ChecksNone    = "none"    // nada rodou ainda
	ChecksRunning = "running" // falta algum pipeline terminar
	ChecksPassed  = "passed"
	ChecksFailed  = "failed"  // algum job falhou por causa do código
	ChecksAborted = "aborted" // falhou, mas não por causa do código
)

// FailedJob é um job que falhou por causa do código.
type FailedJob struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Step é o passo que falhou, nos servidores que o dizem.
	Step string `json:"step,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Checks é o estado do CI no commit da ponta de uma mudança.
type Checks struct {
	State string
	Jobs  []FailedJob
	// Reason diz, com ChecksAborted, o que o servidor contou.
	Reason string
}

// ChecksClient lê o CI. Nada aqui o executa, repete nem cancela.
type ChecksClient interface {
	// GetChecks lê o estado do CI no commit da ponta da mudança.
	GetChecks(ctx context.Context, base, token, project string, change Change) (Checks, error)
	// JobLog devolve até limit bytes do fim do log de um job. O log é texto de terceiros.
	JobLog(ctx context.Context, base, token, project, job string, limit int) ([]byte, error)
	// PipelineVersion identifica a definição do pipeline no commit: muda se um arquivo
	// dela mudar.
	PipelineVersion(ctx context.Context, base, token, project, commit string) (string, error)
}
