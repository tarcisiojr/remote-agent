package controlplane

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"remote-agents/internal/controlplane/provider"
)

// Este arquivo tem as regras sobre as falhas das imagens de blueprints e agentes. Quem
// as aplica é o pacote images.

// Severity é a partir de qual gravidade uma falha impede a imagem.
type Severity string

// Gravidades, da mais aberta à mais fechada.
const (
	SeverityNever    Severity = "never" // só avisa
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
)

var severities = []Severity{SeverityNever, SeverityCritical, SeverityHigh, SeverityMedium}

// rank ordena as gravidades. A que não se conhece vale como a mais fechada.
func (s Severity) rank() int {
	if i := slices.Index(severities, s); i >= 0 {
		return i
	}
	return len(severities) - 1
}

// Covers diz se a regra alcança uma falha da gravidade found, como o verificador a
// escreve ("CRITICAL").
func (s Severity) Covers(found string) bool {
	i := slices.Index(provider.Severities, found) // da maior para a menor
	return i >= 0 && i < s.rank()
}

// BlueprintRules é o que a organização ou o time escolhe sobre as imagens. Campo
// ausente herda: no time, da organização; na organização, o padrão. O time só aperta.
type BlueprintRules struct {
	// BlockFrom é a partir de qual gravidade uma falha com correção impede a imagem.
	BlockFrom *Severity `json:"blockFrom,omitempty"`
	// Unfixed conta também as falhas que ninguém corrigiu ainda.
	Unfixed *bool `json:"unfixed,omitempty"`
	// Unverified impede a imagem que não se conseguiu verificar.
	Unverified *bool `json:"unverified,omitempty"`
}

// defaultBlockFrom é o padrão de fábrica. A migração 0051 grava "never" nas
// instalações que já eram usadas: mudar aqui só afeta as novas.
const defaultBlockFrom = SeverityCritical

// Check confere os valores.
func (b BlueprintRules) Check() error {
	if b.BlockFrom != nil && !slices.Contains(severities, *b.BlockFrom) {
		return fmt.Errorf("%w: impedir imagens vale a partir de never, critical, high ou medium", ErrInvalidInput)
	}
	return nil
}

// SeveritySetting é a gravidade em vigor e de onde veio.
type SeveritySetting struct {
	Value  Severity     `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// BlueprintPolicy é o que vale para as imagens, com a origem de cada valor.
type BlueprintPolicy struct {
	BlockFrom  SeveritySetting `json:"blockFrom"`
	Unfixed    Toggle          `json:"unfixed"`
	Unverified Toggle          `json:"unverified"`
}

// Blocks diz se alguma imagem pode ser impedida.
func (p BlueprintPolicy) Blocks() bool {
	return p.BlockFrom.Value != SeverityNever || p.Unverified.Value
}

// withoutImageBlocks são as mesmas regras, sem impedir imagem nenhuma pelas falhas.
func (r Rules) withoutImageBlocks() Rules {
	r.Blueprints = BlueprintPolicy{BlockFrom: SeveritySetting{Value: SeverityNever}}
	return r
}

// EffectiveBlueprints junta a organização e o time. team nil é um recurso pessoal.
func EffectiveBlueprints(org BlueprintRules, team *BlueprintRules) BlueprintPolicy {
	if team == nil {
		team = &BlueprintRules{}
	}
	from, origin := effective(defaultBlockFrom, org.BlockFrom, nil)
	from, origin = stricter(from, origin, team.BlockFrom)
	rule := func(org, team *bool) Toggle {
		value, origin := effective(false, org, nil)
		return onlyOn(Toggle{value, origin}, team)
	}
	return BlueprintPolicy{
		BlockFrom: SeveritySetting{from, origin}, Unfixed: rule(org.Unfixed, team.Unfixed), Unverified: rule(org.Unverified, team.Unverified),
	}
}

// Situações da verificação de uma imagem. Só ScanDone tem o que dizer das falhas.
const (
	ScanPending    = "pending"
	ScanDone       = "scanned"
	ScanUnverified = "unverified"
)

// Motivos de uma imagem não ter sido verificada.
const (
	ScanNoScanner   = "no_scanner"
	ScanNoDB        = "no_db"
	ScanOldDB       = "old_db"
	ScanOld         = "old_scan"
	ScanTimeout     = "timeout"
	ScanFailed      = "failed"
	ScanUnsupported = "unsupported"
	ScanExternal    = "external"
	ScanMissing     = "missing"
	ScanWaiting     = "waiting"
	ScanNothing     = "nothing"
)

// ScanReasons é o texto de cada motivo.
var ScanReasons = map[string]string{
	ScanNoScanner:   "esta instalação não tem um verificador de imagens",
	ScanNoDB:        "a base de falhas ainda não foi baixada",
	ScanOldDB:       "a base de falhas tem mais de 7 dias",
	ScanOld:         "a última verificação que terminou tem mais de 21 dias",
	ScanTimeout:     "a verificação passou do tempo",
	ScanFailed:      "a verificação falhou",
	ScanUnsupported: "verificar imagens exige o Docker 28 ou mais novo",
	ScanExternal:    "a imagem não foi construída nesta instalação",
	ScanMissing:     "a imagem não está mais nesta instalação",
	ScanWaiting:     "a verificação ainda não terminou",
	ScanNothing:     "ela não traz nenhum pacote que o verificador reconheça, e por isso não há o que procurar na base de falhas",
}

// SandboxBase é o nome, em ImageScan.Base, da imagem de que os blueprints partem.
const SandboxBase = "base"

// ImageScan é o que a verificação achou num conteúdo, que várias versões podem usar.
type ImageScan struct {
	Digest string `json:"-"`
	Image  string `json:"image"`
	// Base diz que é uma imagem da plataforma: SandboxBase, ou o id do agente.
	Base   string `json:"-"`
	Status string `json:"status"`
	// Reason é por que ela não foi verificada ou, com ScanDone, por que a tentativa
	// seguinte falhou: o resultado anterior continua valendo por um tempo.
	Reason string `json:"reason,omitempty"`
	// Findings são todas as falhas, das mais graves para as menos.
	Findings    []ImageFinding `json:"-"`
	DBAt        time.Time      `json:"dbAt,omitzero"`
	ScannedAt   time.Time      `json:"scannedAt,omitzero"`
	AttemptedAt time.Time      `json:"attemptedAt,omitzero"`
	// RequestedAt é desde quando alguém a pediu de novo.
	RequestedAt *time.Time `json:"-"`
}

// ImageFinding é uma falha da imagem.
type ImageFinding struct {
	provider.Vulnerability
	// Since é desde quando ela aparece, se não estava na primeira verificação: a falha
	// publicada depois não impede de um dia para o outro.
	Since *time.Time `json:"since,omitempty"`
}

// Alcances de uma exceção.
const (
	ExceptionOrganization = "organization"
	ExceptionBlueprint    = "blueprint"
	ExceptionAgent        = "agent"
)

// Tipos de exceção.
const (
	ExceptionVulnerability = "vulnerability"
	ExceptionUnverified    = "unverified"
)

// Prazos de uma exceção.
const (
	MaxExceptionDays     = 90
	ExceptionNoticeAhead = 7 * 24 * time.Hour
)

// ImageException deixa usar uma imagem apesar de uma falha, até uma data.
type ImageException struct {
	ID    string `json:"id"`
	Scope string `json:"scope"`
	// TargetID é o blueprint ou o agente; vazio na da organização.
	TargetID string `json:"targetId,omitempty"`
	Kind     string `json:"kind"`
	VulnID   string `json:"vulnId,omitempty"`
	Package  string `json:"package,omitempty"`
	Reason   string `json:"reason"`
	Author   string `json:"author"`
	// AuthorID é quem recebe o aviso de que ela está para vencer.
	AuthorID  string     `json:"-"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	RevokedBy string     `json:"revokedBy,omitempty"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	// Noticed diz que o autor já foi avisado do vencimento, e Closed, que ele passou.
	Noticed bool `json:"-"`
	Closed  bool `json:"-"`
}

// Active diz se a exceção vale agora.
func (e ImageException) Active(now time.Time) bool {
	return e.RevokedAt == nil && now.Before(e.ExpiresAt)
}

const (
	minExceptionReason = 10
	maxExceptionReason = 500
)

// Check confere uma exceção nova. Não há uma que aceite tudo: ela é de uma falha num
// pacote, ou de um blueprint ou agente que não se consegue verificar.
func (e ImageException) Check(now time.Time) error {
	invalid := func(text string) error { return fmt.Errorf("%w: %s", ErrInvalidInput, text) }
	if !slices.Contains([]string{ExceptionOrganization, ExceptionBlueprint, ExceptionAgent}, e.Scope) || (e.Scope == ExceptionOrganization) != (e.TargetID == "") {
		return invalid("a exceção vale para um blueprint, um agente ou a organização inteira")
	}
	switch e.Kind {
	case ExceptionVulnerability:
		if e.VulnID == "" || e.Package == "" || len(e.VulnID) > 100 || len(e.Package) > 300 || strings.ContainsFunc(e.VulnID+e.Package, HiddenRune) {
			return invalid("diga a falha e o pacote")
		}
	case ExceptionUnverified:
		if e.Scope == ExceptionOrganization {
			return invalid("para aceitar imagens não verificadas em toda a organização, mude a regra")
		}
		if e.VulnID != "" || e.Package != "" {
			return invalid("a exceção de imagem não verificada não tem falha nem pacote")
		}
	default:
		return invalid("a exceção é de uma falha ou de uma imagem não verificada")
	}
	if n := utf8.RuneCountInString(e.Reason); n < minExceptionReason || n > maxExceptionReason || strings.ContainsFunc(e.Reason, func(r rune) bool { return r != '\n' && HiddenRune(r) }) {
		return invalid(fmt.Sprintf("explique o motivo, com %d a %d caracteres", minExceptionReason, maxExceptionReason))
	}
	if !e.ExpiresAt.After(now) || e.ExpiresAt.After(now.AddDate(0, 0, MaxExceptionDays).Add(time.Hour)) {
		return invalid(fmt.Sprintf("a exceção vence em até %d dias", MaxExceptionDays))
	}
	return nil
}

// SeverityCounts conta falhas por gravidade.
type SeverityCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"` // baixas e sem classificação
	// Fixable são as que têm correção.
	Fixable int `json:"fixable"`
}

// Add soma uma falha.
func (c *SeverityCounts) Add(v provider.Vulnerability) {
	switch v.Severity {
	case "CRITICAL":
		c.Critical++
	case "HIGH":
		c.High++
	case "MEDIUM":
		c.Medium++
	default:
		c.Low++
	}
	if v.Fixed != "" {
		c.Fixable++
	}
}

// ImageView é o que se sabe de uma imagem, com as regras de um time.
type ImageView struct {
	Digest string `json:"digest,omitempty"`
	// SignedAt é quando a instalação a assinou; nulo, se a assinatura não vale, e
	// SignatureError diz por quê.
	SignedAt       *time.Time `json:"signedAt,omitempty"`
	SignatureError string     `json:"signatureError,omitempty"`
	// SignatureNote é por que não há assinatura a conferir; a imagem não é recusada por isso.
	SignatureNote string `json:"signatureNote,omitempty"`
	// Adopted diz que ela foi assinada ao atualizar a plataforma, e não ao construir.
	Adopted bool `json:"adopted,omitempty"`
	// Platform marca a imagem da própria plataforma, que não é impedida.
	Platform bool `json:"platform,omitempty"`

	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"` // o texto de por que não foi verificada
	DBAt      *time.Time `json:"dbAt,omitempty"`
	ScannedAt *time.Time `json:"scannedAt,omitempty"`
	// Own são as falhas da imagem; Base, as que já vêm da base da plataforma; e
	// Excepted, as próprias que têm uma exceção em vigor.
	Own      SeverityCounts `json:"own"`
	Base     SeverityCounts `json:"base"`
	Excepted SeverityCounts `json:"excepted"`
	// Blocking são as que impedem agora, e BlockedReason, a recusa inteira.
	Blocking      int    `json:"blocking"`
	BlockedReason string `json:"blockedReason,omitempty"`
	// BlocksAt é quando uma falha nova passa a impedir.
	BlocksAt *time.Time `json:"blocksAt,omitempty"`
}

// Grupos em que uma falha aparece.
const (
	FindingOwn      = "own"
	FindingBase     = "base"
	FindingExcepted = "excepted"
)

// FindingView é uma falha na tela.
type FindingView struct {
	ImageFinding
	// Key é única na lista: a mesma falha pode estar em vários pacotes.
	Key      string     `json:"key"`
	Group    string     `json:"group"`
	Blocking bool       `json:"blocking"`
	BlocksAt *time.Time `json:"blocksAt,omitempty"`
}
