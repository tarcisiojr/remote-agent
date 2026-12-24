package controlplane

import (
	"context"
	"fmt"
	"time"
)

// Este arquivo tem as regras e os tipos da gravação de sessões. O pacote recordings grava,
// guarda e mostra.

// Limites do que a organização pode escolher para as gravações.
const (
	maxRecordingDays    = 365
	maxRecordingMB      = 100
	minRecordingPerson  = 10
	maxRecordingPerson  = 2000
	defaultRecordDays   = 30
	defaultRecordMB     = 20
	defaultRecordPerson = 200
)

// RecordingRules é o que a organização ou o time escolhe sobre gravar sessões. Campo
// ausente herda: no time, da organização; na organização, o padrão.
type RecordingRules struct {
	// Enabled deixa cada pessoa gravar as próprias sessões. Cada gravação ainda precisa ser
	// ligada por ela.
	Enabled *bool `json:"enabled,omitempty"`
	// KeepDays é por quanto tempo uma gravação fica guardada, a contar do começo dela.
	KeepDays *int64 `json:"keepDays,omitempty"`
	// SessionMB é o maior tamanho de uma gravação.
	SessionMB *int64 `json:"sessionMB,omitempty"`
	// PersonMB é quanto cada pessoa pode ter guardado, somando as gravações.
	PersonMB *int64 `json:"personMB,omitempty"`
}

// Check confere os valores.
func (r RecordingRules) Check() error {
	for _, limit := range []struct {
		value    *int64
		min, max int64
		what     string
	}{
		{r.KeepDays, 1, maxRecordingDays, "o prazo das gravações, em dias,"},
		{r.SessionMB, 1, maxRecordingMB, "o tamanho de uma gravação, em MB,"},
		{r.PersonMB, minRecordingPerson, maxRecordingPerson, "o espaço de cada pessoa para gravações, em MB,"},
	} {
		if limit.value != nil && (*limit.value < limit.min || *limit.value > limit.max) {
			return fmt.Errorf("%w: %s vai de %d a %d", ErrInvalidInput, limit.what, limit.min, limit.max)
		}
	}
	return nil
}

// RecordingPolicy é o que vale para gravar, com a origem de cada valor.
type RecordingPolicy struct {
	Enabled   Toggle  `json:"enabled"`
	KeepDays  Setting `json:"keepDays"`
	SessionMB Setting `json:"sessionMB"`
	PersonMB  Setting `json:"personMB"`
}

// EffectiveRecording junta a organização e os times. Vem desligada: a tela de uma sessão
// tem a conversa e pode ter segredos. O time desliga e diminui; o que ampliaria é ignorado.
func EffectiveRecording(org RecordingRules, teams ...RecordingRules) RecordingPolicy {
	limit := func(standard int64, org *int64) Setting {
		value, origin := effective(standard, org, nil)
		return Setting{value, origin}
	}
	enabled, origin := effective(false, org.Enabled, nil)
	p := RecordingPolicy{
		Enabled: Toggle{enabled, origin}, KeepDays: limit(defaultRecordDays, org.KeepDays),
		SessionMB: limit(defaultRecordMB, org.SessionMB), PersonMB: limit(defaultRecordPerson, org.PersonMB),
	}
	for _, team := range teams {
		p.Enabled, p.KeepDays = onlyOff(p.Enabled, team.Enabled), atMost(p.KeepDays, team.KeepDays)
		p.SessionMB, p.PersonMB = atMost(p.SessionMB, team.SessionMB), atMost(p.PersonMB, team.PersonMB)
	}
	return p
}

// Keep é o prazo de uma gravação.
func (p RecordingPolicy) Keep() time.Duration {
	return time.Duration(p.KeepDays.Value) * 24 * time.Hour
}

// RecordingEnd é por que uma gravação parou.
type RecordingEnd string

// Motivos.
const (
	// RecordingStopped é o dono parando a gravação.
	RecordingStopped RecordingEnd = "stopped"
	// RecordingSessionEnded é a sessão que acabou.
	RecordingSessionEnded RecordingEnd = "session_ended"
	// RecordingSessionFull, RecordingPersonFull e RecordingPlatformFull são os limites de
	// tamanho: o da gravação, o da pessoa e o da instalação.
	RecordingSessionFull  RecordingEnd = "session_full"
	RecordingPersonFull   RecordingEnd = "person_full"
	RecordingPlatformFull RecordingEnd = "platform_full"
	// RecordingNotAllowed é a regra, o acesso ou o time que mudou.
	RecordingNotAllowed RecordingEnd = "not_allowed"
	// RecordingTooManySecrets são os valores das variáveis que não cabem na procura: sem ela,
	// não se grava.
	RecordingTooManySecrets RecordingEnd = "too_many_secrets"
	// RecordingLost é a tela que não voltou, ou a plataforma sem poder conferir a regra ou
	// os segredos.
	RecordingLost RecordingEnd = "lost"
)

// RecordingIDPrefix começa o id de toda gravação.
const RecordingIDPrefix = "rec"

// Recording é a gravação de uma sessão. O conteúdo fica à parte, em pedaços cifrados.
type Recording struct {
	ID      string
	OwnerID string
	// SandboxID, SandboxTitle e Session dizem de onde ela veio. Ela dura mais que a sandbox.
	SandboxID, SandboxTitle, Session string
	// Teams são os times que mandam na sandbox (Sandbox.ShareTeams).
	Teams []string
	// SessionCreatedAt diz qual das sessões com este nome é a gravada.
	SessionCreatedAt time.Time
	StartedAt        time.Time
	// KeepUntil é o prazo que valia no começo. A regra de agora pode encurtá-lo, e nunca
	// esticá-lo.
	KeepUntil time.Time
	// EndedAt é nulo enquanto grava.
	EndedAt *time.Time
	End     RecordingEnd
	// Bytes é o tamanho do conteúdo aberto, e DurationMS, o tempo do último evento.
	Bytes, DurationMS int64
	// Chunks é quantos pedaços ela tem.
	Chunks int
	// Key é a chave do conteúdo, cifrada com a da plataforma.
	Key []byte
}

// Resource descreve a gravação para a autorização. Ela é só do dono: nem o time da sandbox
// nem quem administra a alcança.
func (r Recording) Resource() Resource { return Resource{OwnerID: r.OwnerID} }

// RecordingFilter escolhe gravações; o campo vazio não filtra.
type RecordingFilter struct {
	ID, OwnerID, SandboxID, Session string
	// Open são só as que estão gravando.
	Open bool
}

// Matches diz se a gravação passa no filtro.
func (f RecordingFilter) Matches(r Recording) bool {
	return (f.ID == "" || f.ID == r.ID) && (f.OwnerID == "" || f.OwnerID == r.OwnerID) && (f.SandboxID == "" || f.SandboxID == r.SandboxID) &&
		(f.Session == "" || f.Session == r.Session) && (!f.Open || r.EndedAt == nil)
}

// RecordingStore guarda as gravações. Elas somem com a conta da pessoa, e não com a sandbox.
type RecordingStore interface {
	// CreateRecording começa uma gravação; ErrConflict se a sessão já tem uma aberta.
	CreateRecording(ctx context.Context, r Recording) error
	// AppendRecording guarda o próximo pedaço, com o tamanho dele aberto e o tempo do último
	// evento. ErrConflict se a gravação já parou, foi apagada ou se seq não é o próximo.
	AppendRecording(ctx context.Context, id string, seq int, data []byte, bytes, durationMS int64) error
	// EndRecording para a gravação; false diz que ela já tinha parado ou não existe.
	EndRecording(ctx context.Context, id string, at time.Time, why RecordingEnd) (bool, error)
	// Recordings traz as gravações, da mais nova para a mais antiga.
	Recordings(ctx context.Context, f RecordingFilter) ([]Recording, error)
	// RecordingChunk traz um pedaço; ErrNotFound se ele não existe.
	RecordingChunk(ctx context.Context, id string, seq int) ([]byte, error)
	// RecordingBytes soma o tamanho das gravações da pessoa e o de todas.
	RecordingBytes(ctx context.Context, ownerID string) (person, all int64, err error)
	// DeleteRecording apaga a gravação e o conteúdo; false diz que ela não existe.
	DeleteRecording(ctx context.Context, id string) (bool, error)
}

// UseRecordings diz às gravações, antes de uma sandbox receber valores, que não os gravem.
// Chame antes de começar a atender.
func (s *Service) UseRecordings(learn func(sandboxID string, values []string)) { s.valuesSent = learn }

// sending avisa que a sandbox vai receber estes valores.
func (s *Service) sending(sandboxID string, values ...string) {
	if s.valuesSent != nil {
		s.valuesSent(sandboxID, worthHiding(values))
	}
}

// minHidden é o menor valor que se apaga de uma gravação. Um menor, como "true" ou "8080",
// apagaria também o que não é ele.
const minHidden = 6

func worthHiding(values []string) []string {
	out := []string{}
	for _, value := range values {
		if len(value) >= minHidden {
			out = append(out, value)
		}
	}
	return out
}

// KnownSecrets são os valores que a tela da sandbox pode mostrar e não se gravam: o que ela
// recebe agora, todas as variáveis da pessoa e, das dos times dela, as que parecem segredo.
func (s *Service) KnownSecrets(ctx context.Context, sandboxID string) ([]string, error) {
	if s.secrets == nil {
		return []string{}, nil
	}
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err != nil {
		return nil, err
	}
	given, err := s.resolveVariables(ctx, sb, owner)
	if err != nil {
		return nil, err
	}
	values := []string{}
	for _, item := range given.Items {
		values = append(values, item.value)
	}
	err = s.savedValues(ctx, owner.ID, func(name, value string, team bool) bool {
		if !team || secretVariable(name, value) {
			values = append(values, value)
		}
		return true
	})
	return worthHiding(values), err
}
