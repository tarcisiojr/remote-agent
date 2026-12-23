package controlplane

import (
	"context"
	"fmt"
	"time"

	"remote-agents/internal/controlplane/scm"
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
	// Audience é quem veria as imagens quando isto foi ligado, como a pessoa leu. Se o
	// projeto ficar mais aberto, nada sai, e a opção se desliga.
	Audience scm.Audience `json:"audience"`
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
	// SentAt é quando o comentário foi pedido ao servidor. Sem PublishedAt, não se sabe se
	// ele saiu. Sem os dois, é só uma reserva, que vence.
	SentAt      *time.Time `json:"-"`
	PublishedAt *time.Time `json:"-"`
	// Upload é o endereço da imagem enviada, com que se acha o comentário depois.
	Upload string `json:"-"`
}

var (
	// ErrPrintPosted é o print que já está no MR.
	ErrPrintPosted = fmt.Errorf("%w: este print já foi publicado neste MR ou PR", ErrConflict)
	// ErrPrintPending é o print a caminho do MR, ou que saiu sem o servidor confirmar.
	ErrPrintPending = fmt.Errorf("%w: ainda não se sabe se este print saiu; confira no MR ou PR, ou tente de novo em 10 minutos", ErrConflict)
	// ErrPrintPostLimit é o agente que já publicou tudo o que podia no MR.
	ErrPrintPostLimit = fmt.Errorf("%w: você já publicou o máximo de prints neste MR ou PR", ErrConflict)
)

// PrintPostStore guarda o que foi publicado. Some com a sandbox e a acompanha na troca
// (MoveWork).
type PrintPostStore interface {
	// SetTriggerPrints liga, muda ou, com nil, desliga a publicação pelo agente.
	SetTriggerPrints(ctx context.Context, id string, p *TriggerPrints) error
	// AddPrintPost reserva a publicação de um print que ainda existe, tirado depois de since,
	// ou devolve ErrNotFound. Uma reserva até stale venceu e some. Um envio até stale sem
	// confirmação é retomado: volta ele, com o Upload. Mais novo que isso, ErrPrintPending; já
	// confirmado, ErrPrintPosted. Se o agente já tem limit nesse MR, contando os sem
	// confirmação, ErrPrintPostLimit. limit só vale para o agente.
	AddPrintPost(ctx context.Context, p PrintPost, limit int, since, stale time.Time) (PrintPost, error)
	// SendPrintPost registra, antes do comentário, que ele pode sair a partir de agora.
	SendPrintPost(ctx context.Context, id, upload string, at time.Time) error
	FinishPrintPost(ctx context.Context, id string, at time.Time) error
	// DropPrintPost desfaz a reserva do que não saiu.
	DropPrintPost(ctx context.Context, id string) error
	// PrintPosts traz os que saíram, do mais novo para o mais antigo.
	PrintPosts(ctx context.Context, sandboxID string) ([]PrintPost, error)
}

// ReservePrintPost aplica as regras de AddPrintPost às publicações do MR, já sem as reservas
// vencidas. Os dois bancos a usam. resumed diz que out é uma delas, a retomar.
func ReservePrintPost(list []PrintPost, p PrintPost, limit int, stale time.Time) (out PrintPost, resumed bool, err error) {
	byAgent := 0
	out = p
	for _, o := range list {
		switch {
		case o.PrintID == p.PrintID && o.PublishedAt != nil:
			return PrintPost{}, false, ErrPrintPosted
		case o.PrintID == p.PrintID && (o.SentAt == nil || o.SentAt.After(stale)):
			return PrintPost{}, false, ErrPrintPending
		case o.PrintID == p.PrintID:
			out, resumed = o, true
			out.SentAt, out.ByAgent = &p.CreatedAt, p.ByAgent
		case o.ByAgent:
			byAgent++
		}
	}
	if p.ByAgent && byAgent >= limit {
		return PrintPost{}, false, ErrPrintPostLimit
	}
	return out, resumed, nil
}
