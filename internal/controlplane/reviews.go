package controlplane

import (
	"context"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// Este arquivo tem os tipos do revisor de código: um agente lê um MR ou PR numa
// sandbox que não publica nada, e a plataforma comenta por ele. A regra é de
// automation. Ver ADR 0035.

// TriggerReview liga o revisor num gatilho de repositório.
type TriggerReview struct {
	// EveryPush revisa de novo a cada push; sem ele, só ao abrir, ao sair de rascunho e
	// a pedido.
	EveryPush bool `json:"everyPush"`
}

// Estados de uma revisão.
const (
	ReviewWaiting    = "waiting"    // espera uma vaga ou a vez
	ReviewStarting   = "starting"   // abrindo a sandbox
	ReviewRunning    = "running"    // o agente está lendo
	ReviewPublishing = "publishing" // a plataforma está comentando
	ReviewDone       = "done"
	ReviewFailed     = "failed"
)

// Gravidades de um comentário, da maior para a menor.
const (
	FindingCritical = "critical"
	FindingHigh     = "high"
	FindingMedium   = "medium"
	FindingLow      = "low"
)

// FindingSeverities são as gravidades, da maior para a menor.
var FindingSeverities = []string{FindingCritical, FindingHigh, FindingMedium, FindingLow}

// Finding é um comentário do revisor numa linha que a mudança acrescentou.
type Finding struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Text     string `json:"text"`
	// Previous é o número do comentário de uma revisão anterior que continua valendo; 0,
	// é novo.
	Previous int `json:"previous,omitempty"`
}

// ReviewResult é o que o agente entregou, já conferido.
type ReviewResult struct {
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

// Text junta tudo o que o agente escreveu.
func (r ReviewResult) Text() string {
	text := r.Summary
	for _, f := range r.Findings {
		text += "\n" + f.Text
	}
	return text
}

// PostedComment é um comentário do revisor que está no MR.
type PostedComment struct {
	Finding
	// Number identifica o comentário para o agente nas próximas revisões.
	Number int `json:"number"`
	// Code é a linha comentada: reconhece o comentário quando ela muda de lugar.
	Code string `json:"code"`
	// ID e Thread são do servidor; vazios, ele só está no resumo.
	ID     string `json:"id,omitempty"`
	Thread string `json:"thread,omitempty"`
	// Head é a última revisão em que ele valia.
	Head string `json:"head"`
}

// Review é a revisão de um MR ou PR. Há uma por MR do repositório, e não por gatilho
// ou por push: é ela que impede duas revisões da mesma ponta.
type Review struct {
	ID string
	// Repo e IID são o MR; Repo é o servidor e o caminho, em minúsculas.
	Repo      string
	IID       int
	TriggerID string
	State     string
	// Head é a ponta em revisão, e Reviewed, a última cuja revisão foi publicada. Head
	// fica vazio num pedido cuja ponta ainda não foi lida e no que acabou sem revisar.
	Head, Reviewed string
	SandboxID      string
	// Deadline é até quando o agente pode entregar.
	Deadline             *time.Time
	CreatedAt, UpdatedAt time.Time
	// Version muda a cada gravação; ver ReviewStore.PutReview.
	Version int
	ReviewData
}

// ReviewData é a parte da revisão que o banco não consulta.
type ReviewData struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	// RequestedBy é quem pediu, no servidor de código; vazio, foi automática.
	RequestedBy string `json:"requestedBy,omitempty"`
	// Next é a ponta a revisar depois desta. NextBy é quem fez outro pedido enquanto isso;
	// sem Next, ele quer a ponta que houver.
	Next   string `json:"next,omitempty"`
	NextBy string `json:"nextBy,omitempty"`
	// Detail explica o estado: por que espera ou por que falhou.
	Detail string `json:"detail,omitempty"`
	// Tries conta as tentativas no estado atual.
	Tries int `json:"tries,omitempty"`
	// RetryAt é quando tentar de novo; vazio, já.
	RetryAt *time.Time `json:"retryAt,omitempty"`
	// NoBudget diz que ela espera a verba do time: só sai da fila sabendo que há.
	NoBudget bool `json:"noBudget,omitempty"`
	// Waits é o motivo da espera na fila, desde WaitSince; vazio, ela ainda não esperou.
	Waits     string    `json:"waits,omitempty"`
	WaitSince time.Time `json:"waitSince,omitzero"`
	// Unready conta as esperas pelo diff que o servidor ainda calcula.
	Unready int `json:"unready,omitempty"`
	// StartBy é até quando o agente precisa ler a mudança; vazio, já leu.
	StartBy *time.Time `json:"startBy,omitempty"`
	// Starts são os inícios da última hora, para o limite do gatilho.
	Starts []time.Time `json:"starts,omitempty"`
	// Change e Files são o que o agente lê; saem quando a revisão termina.
	Change *scm.Change    `json:"change,omitempty"`
	Files  []scm.FileDiff `json:"files,omitempty"`
	Result *ReviewResult  `json:"result,omitempty"`
	// Account é a conta que publicou Note e Comments: outra pode não poder editá-los.
	Account string `json:"account,omitempty"`
	// Note é o comentário do resumo, que cada revisão reescreve.
	Note     string          `json:"note,omitempty"`
	Comments []PostedComment `json:"comments,omitempty"`
	// Numbers é o último número dado a um comentário.
	Numbers int `json:"numbers,omitempty"`
}

// Open diz se a revisão ainda não terminou.
func (r Review) Open() bool { return r.State != ReviewDone && r.State != ReviewFailed }

// WaitFor registra o motivo da espera na fila; vazio, ela acabou.
func (r *ReviewData) WaitFor(reason string, now time.Time) {
	waitFor(&r.Waits, &r.WaitSince, reason, now)
}

// ReviewStore guarda o revisor dos gatilhos e as revisões.
type ReviewStore interface {
	// SetTriggerReview liga, muda ou, com nil, desliga o revisor.
	SetTriggerReview(ctx context.Context, id string, r *TriggerReview) error
	// PutReview grava a revisão e devolve a versão nova. Com Version zero, é uma nova.
	// Devolve ErrConflict se já há uma do mesmo MR, ou se ela mudou desde que foi lida, e
	// ErrNotFound se ela ou o gatilho não existe mais.
	PutReview(ctx context.Context, r Review) (int, error)
	// FindReview acha a revisão de um MR.
	FindReview(ctx context.Context, repo string, iid int) (Review, error)
	GetReview(ctx context.Context, id string) (Review, error)
	// OpenReviews traz as que não terminaram, da mais antiga para a mais nova.
	OpenReviews(ctx context.Context) ([]Review, error)
	// TriggerReviews traz as de um gatilho mudadas depois de since, da mais nova para a
	// mais antiga.
	TriggerReviews(ctx context.Context, triggerID string, since time.Time, limit int) ([]Review, error)
}
