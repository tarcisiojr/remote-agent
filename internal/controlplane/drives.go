package controlplane

import (
	"context"
	"time"
)

// Este arquivo diz o que é conduzir a sessão de outra pessoa: um controle curto, que
// o dono dá a quem já a acompanha. O pacote sharing o dá e o tira.

// SessionDrive é o controle que uma pessoa tem, ou teve, sobre a sessão de outra.
type SessionDrive struct {
	ID        string
	SandboxID string
	Session   string
	// ShareID é o convite de que ele depende.
	ShareID   string
	UserID    string
	CreatedAt time.Time
	ExpiresAt time.Time
	// TypedAt é a primeira tecla.
	TypedAt *time.Time
	EndedAt *time.Time
	// Reason é por que acabou, como a auditoria o guarda.
	Reason string
}

// DriveFilter escolhe controles em vigor; campo vazio não filtra.
type DriveFilter struct {
	ID        string
	SandboxID string
	ShareID   string
}

// DriveStore guarda quem conduz e quem já conduziu.
type DriveStore interface {
	// PutSessionDrive dá o controle ou, se ele já é do mesmo convite, troca o prazo e
	// mantém o id. ErrConflict se outra pessoa conduz a sandbox, e ErrNotFound se ela
	// não existe.
	PutSessionDrive(ctx context.Context, d SessionDrive) (SessionDrive, error)
	// SessionDrives traz os que ainda não acabaram, do mais antigo para o mais novo. O
	// prazo é de quem lê conferir.
	SessionDrives(ctx context.Context, f DriveFilter) ([]SessionDrive, error)
	// MarkDriveTyped anota a primeira tecla. ErrNotFound se o controle já acabou.
	MarkDriveTyped(ctx context.Context, id string, at time.Time) error
	// EndSessionDrives encerra e devolve os que o filtro escolhe; vazio, todos.
	EndSessionDrives(ctx context.Context, f DriveFilter, at time.Time, reason string) ([]SessionDrive, error)
	// SandboxDrivers são as pessoas que já digitaram na sandbox sem ser o dono, na
	// ordem em que começaram.
	SandboxDrivers(ctx context.Context, sandboxID string) ([]User, error)
	// CopySandboxDrivers leva quem digitou em from para to, que continua o trabalho dela.
	// Só o registro: os controles chegam encerrados. Repetir não duplica.
	CopySandboxDrivers(ctx context.Context, from, to string, at time.Time) error
}

// Prazos do controle, em segundos.
const (
	MinDriveSeconds     = 5 * 60
	MaxDriveSeconds     = 3600
	defaultDriveSeconds = 30 * 60
)

// Por quanto tempo o dono pode ficar sem usar a plataforma com outra pessoa no controle, em
// segundos. O uso chega uma vez por minuto, e a tela pergunta no último: menos que o mínimo
// perguntaria a quem está usando.
const (
	MinDriveIdleSeconds     = 3 * 60
	MaxDriveIdleSeconds     = 15 * 60
	defaultDriveIdleSeconds = 5 * 60
)
