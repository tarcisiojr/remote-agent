package controlplane

import (
	"context"
	"time"
)

// Este arquivo diz o que é a manutenção de um blueprint: o teste antes de publicar e a
// atualização automática. Quem a executa é o pacote blueprints. Ver ADR 0030.

// Upkeep é como um blueprint é mantido. O valor zero é o de quem nunca a ligou.
type Upkeep struct {
	BlueprintID string
	// Test abre uma sandbox de teste com cada versão nova: ela só vale se passar.
	Test bool
	// Refresh refaz a imagem em cada hora de Cron; exige Test.
	Refresh        bool
	Cron, TimeZone string
	NextRunAt      *time.Time
	// Workspace também leva o workspace salvo no blueprint ao código de agora.
	Workspace bool
	// OnFix também refaz a imagem quando surge a correção de uma falha dela.
	OnFix bool
	// ResponsibleID é a pessoa cujos limites e contas as atualizações usam. Approved é o
	// resumo dos arquivos (ImageSource) que ela aceitou rodar assim: mudados por outra
	// pessoa, esperam que ela confirme.
	ResponsibleID, Approved string
	// RepoURL é o repositório que o teste clona, com a conta ConnectionID da responsável.
	RepoURL, RepoBranch, ConnectionID string
	// PausedReason diz por que as atualizações pararam; vazio, não pararam.
	PausedReason string
	UpdatedAt    time.Time
}

// O que uma rodada faz e o que a motivou.
const (
	RunTest  = "test"  // testa uma versão
	RunImage = "image" // refaz a imagem e testa
	// RunWorkspace leva o workspace salvo ao código de agora, testa e o salva de novo; com
	// Dockerfile, refaz a imagem antes.
	RunWorkspace = "workspace"

	RunByEdit     = "edit"
	RunBySchedule = "schedule"
	RunByFix      = "fix"
	RunByHand     = "manual"
)

// Estados de uma rodada. Os quatro últimos são finais.
const (
	RunQueued   = "queued"
	RunBuilding = "building"
	RunScanning = "scanning"
	RunWaiting  = "waiting" // sem vaga para o teste, da responsável ou do time, ou sem a verba dele
	RunTesting  = "testing"
	RunSaving   = "saving" // passou no teste, e o workspace está sendo salvo
	RunDone     = "done"
	RunFailed   = "failed"
	RunCanceled = "canceled"
	RunSkipped  = "skipped"
)

// Etapas em que uma rodada falha.
const (
	StepBuild = "build"
	StepScan  = "scan"
	StepTest  = "test"
	StepSave  = "save"
)

// RunsKept é quantas rodadas terminadas de cada blueprint ficam guardadas.
const RunsKept = 20

// BlueprintRun é uma rodada da manutenção. Um blueprint tem no máximo uma em curso.
type BlueprintRun struct {
	ID          string `json:"id"`
	BlueprintID string `json:"-"`
	Kind        string `json:"kind"`
	Reason      string `json:"reason"`
	// FixDigest é a imagem cuja falha a motivou.
	FixDigest string `json:"-"`
	State     string `json:"state"`
	// StateAt é desde quando ela está em State.
	StateAt time.Time `json:"-"`
	Version int       `json:"version"`
	// ResponsibleID é quem empresta a vaga e a conta à sandbox de teste.
	ResponsibleID string `json:"-"`
	// RepoURL, RepoBranch e ConnectionID são o que o teste lê e com que conta. Ficam como
	// estavam quando a rodada nasceu: mudar a manutenção depois não muda o que ela lê.
	RepoURL, RepoBranch, ConnectionID string `json:"-"`

	SandboxID string `json:"-"`
	// Attempts são as sandboxes de teste que caíram antes de responder.
	Attempts int    `json:"-"`
	Commit   string `json:"commit,omitempty"`
	// Error é por que ela falhou ou foi pulada ou, enquanto espera, o que o teste espera.
	Error string `json:"error,omitempty"`
	// Log é o fim da saída, que só quem edita o blueprint lê.
	Log        string     `json:"log,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Step é a etapa em que a rodada está, para dizer onde ela falhou.
func (r BlueprintRun) Step() string {
	switch r.State {
	case RunQueued, RunBuilding:
		return StepBuild
	case RunScanning:
		return StepScan
	case RunSaving:
		return StepSave
	}
	return StepTest
}

// RunEnd é o que acontece com a versão quando a rodada dela termina.
type RunEnd struct {
	// Version é a situação nova da versão que ainda não terminou; vazio, ela fica como está.
	Version string
	// Note vai para o fim da saída da construção.
	Note string
	// Approved é o resumo dos arquivos que a rodada pôs para valer, se foi a responsável
	// pela manutenção que os salvou: ela já aceita rodá-los.
	Approved string
	// Workspace é o volume que passa a ser o workspace do blueprint, junto da versão. O
	// anterior vira sobra. Só vale se a rodada ainda está em RunSaving.
	Workspace string
	Facts     []Fact
}

// UpkeepStore guarda a manutenção dos blueprints e as rodadas dela.
type UpkeepStore interface {
	// Upkeep devolve a manutenção do blueprint; só com o id, se ninguém a configurou.
	Upkeep(ctx context.Context, blueprintID string) (Upkeep, error)
	ListUpkeep(ctx context.Context) ([]Upkeep, error)
	SaveUpkeep(ctx context.Context, u Upkeep) error
	// AdvanceUpkeep troca a próxima data, se ela ainda é from e nada a pausou, e diz se trocou.
	// from nil é a que não tinha data.
	AdvanceUpkeep(ctx context.Context, blueprintID string, from *time.Time, next time.Time) (bool, error)
	// PauseUpkeep para as atualizações e diz se elas ainda não estavam paradas.
	PauseUpkeep(ctx context.Context, blueprintID, reason string) (bool, error)

	// StartRun abre a rodada e, com v, cria a versão dela: as duas ou nenhuma.
	// ErrConflict se o blueprint já tem uma em curso, ou se o número já existe.
	StartRun(ctx context.Context, run BlueprintRun, v *BlueprintVersion) error
	// MoveRun grava o andamento da rodada, se ela ainda está em from, e diz se gravou. O
	// commit e a saída vazios ficam como estavam.
	MoveRun(ctx context.Context, run BlueprintRun, from string) (bool, error)
	// FinishRun encerra a rodada junto da versão dela, e diz se ela ainda estava em curso.
	// Com end.Workspace, também diz que não se a versão ou o blueprint não existem mais.
	FinishRun(ctx context.Context, run BlueprintRun, end RunEnd) (bool, error)
	ActiveRuns(ctx context.Context) ([]BlueprintRun, error)
	// ListRuns traz as rodadas do blueprint, da mais nova para a mais antiga, sem a saída.
	ListRuns(ctx context.Context, blueprintID string) ([]BlueprintRun, error)
	GetRun(ctx context.Context, blueprintID, id string) (BlueprintRun, error)
	// UntestedVersions são as que esperam um teste sem nenhuma rodada em curso.
	UntestedVersions(ctx context.Context) ([]BlueprintVersion, error)
	// RejectedBlueprints são os ids daqueles cuja versão mais nova foi recusada: o teste falhou ou foi cancelado.
	RejectedBlueprints(ctx context.Context) ([]string, error)

	// AddOldWorkspace anota um volume a apagar, antes de ele existir. FinishRun tira da lista o
	// que passa a valer.
	AddOldWorkspace(ctx context.Context, volume string, since time.Time) error
	// OldWorkspaces são os anotados antes de before que nenhum blueprint usa.
	OldWorkspaces(ctx context.Context, before time.Time) ([]string, error)
	DropOldWorkspace(ctx context.Context, volume string) error
}
