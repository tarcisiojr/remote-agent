package controlplane

import (
	"context"
	"time"
)

// Modos da limpeza das imagens sem uso.
const (
	CleanupOff = "off"
	// CleanupReport só lista; CleanupDelete apaga o que está na lista há CleanupWait.
	CleanupReport = "report"
	CleanupDelete = "delete"
)

// CleanupWait é quanto uma imagem fica na lista, sem uso, antes de a limpeza apagá-la:
// dá tempo de ler o relatório e de um build ou uma instalação terminarem.
const CleanupWait = 7 * 24 * time.Hour

// ImageCleanup é como a limpeza das imagens está configurada e onde ela parou.
type ImageCleanup struct {
	Mode string
	// LastRunAt é a última lista que deu certo; LastError, por que a tentativa depois
	// dela falhou.
	LastRunAt *time.Time
	LastError string
	// CompactHour é a hora do dia, em TimeZone, em que o registry pode parar para
	// recuperar o disco; nil, só quando alguém pede. CompactAt é esse pedido.
	CompactHour *int
	TimeZone    string
	CompactAt   *time.Time
	// StoppedAt diz que nós paramos o registry, e que é preciso religá-lo.
	StoppedAt    *time.Time
	CompactedAt  *time.Time
	CompactError string
	// CompactDoubt diz por que não se sabe se a última recuperação deu certo.
	CompactDoubt string
	// CompactTries são as paradas seguidas do registry sem o disco voltar.
	CompactTries int
	// Pending diz que há imagens apagadas que ainda ocupam o disco, PendingBytes, quanto
	// se sabe delas, e Probe, uma parte que precisa sumir na recuperação.
	Pending      bool
	PendingBytes int64
	Probe        string
}

// ImageLeftover é uma imagem construída aqui que nada usa mais.
type ImageLeftover struct {
	Ref    string
	Digest string
	// Bytes é o que apagá-la libera: as partes que nenhuma imagem em uso tem.
	Bytes int64
	// Layer é uma dessas partes.
	Layer string
	// FirstSeen é desde quando ela aparece em todas as listas.
	FirstSeen, LastSeen time.Time
}

// ImageCleanupStore guarda a configuração da limpeza das imagens e a última lista.
type ImageCleanupStore interface {
	ImageCleanup(ctx context.Context) (ImageCleanup, error)
	// UpdateImageCleanup aplica change sobre o que está gravado, sem que outra mudança
	// entre no meio, e devolve o resultado. Um erro de change não grava nada. Ela pode
	// ser chamada mais de uma vez.
	UpdateImageCleanup(ctx context.Context, change func(*ImageCleanup) error) (ImageCleanup, error)
	// ImageLeftovers são as da última lista, por nome.
	ImageLeftovers(ctx context.Context) ([]ImageLeftover, error)
	// SyncImageLeftovers põe a lista nova no lugar da anterior. A imagem que já estava
	// nela, com o mesmo conteúdo, conserva FirstSeen.
	SyncImageLeftovers(ctx context.Context, found []ImageLeftover, at time.Time) error
	DeleteImageLeftover(ctx context.Context, ref string) error
}
