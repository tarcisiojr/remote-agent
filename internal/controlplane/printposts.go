package controlplane

import (
	"context"
	"fmt"
	"time"
)

// Os limites do que o agente publica sozinho em cada MR ou PR.
const (
	MaxPrintPosts     = 10
	DefaultPrintPosts = 3
)

// TriggerPrints deixa o agente publicar prints no MR das tarefas de um gatilho.
type TriggerPrints struct {
	// Max é quantos ele publica em cada MR.
	Max int `json:"max"`
}

// PrintPost é um print publicado num MR ou PR.
type PrintPost struct {
	ID        string `json:"-"`
	SandboxID string `json:"-"`
	PrintID   string `json:"-"`
	// Ref é como o servidor chama o MR: "!12".
	Ref string `json:"ref"`
	URL string `json:"url"`
	// ByAgent diz que o agente o publicou sozinho.
	ByAgent   bool      `json:"byAgent"`
	CreatedAt time.Time `json:"createdAt"`
	// PublishedAt vazio é um envio em curso, ou que parou no meio.
	PublishedAt *time.Time `json:"-"`
}

var (
	// ErrPrintPosted é o print que já está no MR, ou a caminho dele.
	ErrPrintPosted = fmt.Errorf("%w: este print já foi publicado neste MR ou PR", ErrConflict)
	// ErrPrintPostLimit é o agente que já publicou tudo o que podia no MR.
	ErrPrintPostLimit = fmt.Errorf("%w: você já publicou o máximo de prints neste MR ou PR", ErrConflict)
)

// PrintPostStore guarda o que foi publicado. Some com a sandbox e a acompanha na troca
// (MovePrints).
type PrintPostStore interface {
	// SetTriggerPrints liga, muda ou, com nil, desliga a publicação pelo agente.
	SetTriggerPrints(ctx context.Context, id string, p *TriggerPrints) error
	// AddPrintPost reserva a publicação. Devolve ErrPrintPosted se o print já está nesse MR
	// ou começou a ir depois de stale, ErrPrintPostLimit se o agente já reservou limit nele
	// e ErrNotFound se a sandbox não existe. limit só vale para o agente.
	AddPrintPost(ctx context.Context, p PrintPost, limit int, stale time.Time) error
	FinishPrintPost(ctx context.Context, id string, at time.Time) error
	// DropPrintPost desfaz a reserva do que não saiu.
	DropPrintPost(ctx context.Context, id string) error
	// PrintPosts traz os que saíram, do mais novo para o mais antigo.
	PrintPosts(ctx context.Context, sandboxID string) ([]PrintPost, error)
}
