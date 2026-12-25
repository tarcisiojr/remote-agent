// Package images decide se uma imagem de blueprint ou de agente pode ser usada: ela
// é a que esta instalação construiu e assinou, e o que a verificação achou nela está
// dentro das regras da organização e do time (ADR 0026).
package images

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/imagesign"
	"remote-agents/internal/controlplane/provider"
)

// Store é o que a conferência das imagens guarda e consulta.
type Store interface {
	cp.ImageCleanupStore
	AgentLeftovers(ctx context.Context) ([]string, error)

	ListBlueprints(ctx context.Context) ([]cp.Blueprint, error)
	ImageVersions(ctx context.Context) ([]cp.BlueprintVersion, error)
	SetBlueprintProof(ctx context.Context, blueprintID string, version int, p cp.ImageProof) error
	CustomAgents(ctx context.Context) ([]cp.Agent, error)
	ListUsers(ctx context.Context) ([]cp.User, error)
	ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error)
	SetAgentProof(ctx context.Context, id, image string, p cp.ImageProof) error

	SetVersionStatus(ctx context.Context, blueprintID string, version int, from, to string) (bool, error)
	ImageScans(ctx context.Context) ([]cp.ImageScan, error)
	ImageFindings(ctx context.Context, digest string) ([]cp.ImageFinding, error)
	SaveImageScan(ctx context.Context, scan cp.ImageScan) error
	RequestImageScan(ctx context.Context, digest string, at time.Time) error
	DeleteImageScan(ctx context.Context, digest string) error
	CreateImageException(ctx context.Context, e cp.ImageException) error
	ImageExceptions(ctx context.Context) ([]cp.ImageException, error)
	RevokeImageException(ctx context.Context, id, by string, at time.Time) error
	MarkImageException(ctx context.Context, id string, closed bool) (bool, error)
}

// Library são os blueprints em vigor.
type Library interface {
	All(ctx context.Context) ([]cp.Blueprint, error)
	ByID(ctx context.Context, id string) (cp.Blueprint, error)
	ForUser(ctx context.Context, user cp.User) ([]cp.Blueprint, error)
}

// Policies são as regras em vigor, de cada time.
type Policies interface {
	Policies(ctx context.Context) (cp.Policies, error)
	// RulesUnder são as regras de cada time se as da organização fossem org.
	RulesUnder(ctx context.Context, org cp.TeamPolicy) (func(teamID string) cp.Rules, error)
}

// Deps são as dependências do serviço.
type Deps struct {
	Store    Store
	Library  Library
	Policies Policies
	// Keys é o cofre; nil não assina nada, e vale só o digest.
	Keys     KeyStore
	Provider provider.Provider
	Audit    cp.Auditor
	Meter    Meter
	Log      *slog.Logger
	// SandboxImage é a imagem base da plataforma.
	SandboxImage string
	// AgentImages são as imagens que vêm com a instalação para montar nas sandboxes: a
	// de cada agente, pelo id dele, e a do navegador (cp.Config.PlatformImages).
	AgentImages map[string]string
	// Notify avisa uma pessoa; nil não avisa.
	Notify func(userID, text string)
}

// Meter recebe as medidas. Nenhuma leva o nome de uma imagem.
type Meter interface {
	// Routine recebe o fim de uma rodada de Watch.
	Routine(name string, err error)
	// SignatureRefused conta cada imagem recusada pela assinatura.
	SignatureRefused()
	// ImageScanned conta cada verificação: cp.ScanDone ou cp.ScanUnverified.
	ImageScanned(result string, took time.Duration)
	// ScanDB diz de quando é a base de falhas.
	ScanDB(at time.Time)
	// ImagesRemoved conta as imagens que a limpeza apagou, e ImageLeftovers diz quantas
	// estão sem uso e quanto ocupam.
	ImagesRemoved(count int)
	ImageLeftovers(count int, bytes int64)
	// RegistryStopped diz se o registry está parado para recuperar o disco.
	RegistryStopped(stopped bool)
}

type noMeter struct{}

func (noMeter) Routine(string, error)              {}
func (noMeter) SignatureRefused()                  {}
func (noMeter) ImageScanned(string, time.Duration) {}
func (noMeter) ScanDB(time.Time)                   {}
func (noMeter) ImagesRemoved(int)                  {}
func (noMeter) ImageLeftovers(int, int64)          {}
func (noMeter) RegistryStopped(bool)               {}

// Service assina, confere e verifica as imagens.
type Service struct {
	Deps
	keys *keys
	now  func() time.Time

	scanning  sync.Mutex // uma verificação por vez
	found     findings
	refusedMu sync.Mutex
	refused   map[string]string // a última recusa de cada imagem, já na auditoria
	dbMu      sync.Mutex
	db        scanDB
	woken     chan struct{} // há o que verificar

	cleaning   sync.Mutex    // uma lista, limpeza ou parada do registry por vez
	cleanWoken chan struct{} // o modo mudou, ou alguém pediu o disco de volta
	tried      time.Time     // a última lista tentada
	stopTried  time.Time     // a última parada do registry tentada na hora marcada
	leaving    leaving
}

var _ cp.ImageGuard = (*Service)(nil)

// New cria o serviço.
func New(d Deps) *Service {
	if d.Meter == nil {
		d.Meter = noMeter{}
	}
	s := &Service{Deps: d, now: time.Now, woken: make(chan struct{}, 1), cleanWoken: make(chan struct{}, 1)}
	if d.Keys != nil {
		s.keys = &keys{store: d.Keys, now: func() time.Time { return s.now() }}
	}
	return s
}

// UseClock troca o relógio, para os testes.
func (s *Service) UseClock(now func() time.Time) { s.now = now }

// platform assina na auditoria o que ninguém pediu.
var platform = cp.User{ID: "platform", Name: "Plataforma", Role: cp.RoleAdmin}

// rules são as regras em vigor, por time.
func (s *Service) rules(ctx context.Context) (func(teamID string) cp.Rules, error) {
	policies, err := s.Policies.Policies(ctx)
	if err != nil {
		return nil, err
	}
	return func(teamID string) cp.Rules { return policies(teamID).Rules }, nil
}

func (s *Service) builder() (provider.ImageBuilder, bool) {
	b, ok := s.Provider.(provider.ImageBuilder)
	return b, ok && b.CanBuild()
}

func (s *Service) trusted(use cp.ImageUse) bool {
	return use.Platform || use.Image == "" || use.Image == s.SandboxImage
}

// Resolve implementa cp.ImageGuard.
func (s *Service) Resolve(ctx context.Context, use cp.ImageUse, rules cp.Rules) (string, error) {
	if s.trusted(use) {
		return use.Image, nil
	}
	proof, err := s.verified(ctx, use)
	if err != nil {
		return "", err
	}
	use.Proof = proof
	if err := s.allowed(ctx, use, rules); err != nil {
		return "", err
	}
	if proof.Digest == "" {
		return use.Image, nil
	}
	return s.locate(ctx, use, proof.Digest)
}

// locate confere que o conteúdo ainda está na instalação e devolve como usá-lo. O
// servidor do registry é o de agora: as imagens copiadas para outro conservam o
// digest.
func (s *Service) locate(ctx context.Context, use cp.ImageUse, digest string) (string, error) {
	builder, ok := s.builder()
	if !ok {
		return "", cp.NewImageError(cp.ImageMissing, use, "")
	}
	ref := builder.ImageRef(builder.ImageName(cp.ImageRepo(use.Image)), digest)
	if s.leaving.has(digest) { // está sendo apagada: o ambiente nasceria sem ela
		return "", cp.NewImageError(cp.ImageMissing, use, "")
	}
	_, err := builder.ResolveImage(ctx, ref)
	if errors.Is(err, provider.ErrNotFound) {
		return "", cp.NewImageError(cp.ImageMissing, use, "")
	}
	if err != nil {
		// O provider vai buscá-la pelo mesmo digest: se ela não estiver lá, ele diz.
		s.Log.WarnContext(ctx, "não foi possível conferir se a imagem está na instalação", "imagem", ref, "erro", err)
	}
	return ref, nil
}

// verified devolve a prova da imagem, depois de conferir a assinatura.
func (s *Service) verified(ctx context.Context, use cp.ImageUse) (cp.ImageProof, error) {
	if s.keys == nil {
		return use.Proof, nil
	}
	ring, err := s.keys.get(ctx)
	if err != nil {
		return cp.ImageProof{}, err
	}
	if use.Proof.Signature == nil && use.Proof.Adoptable && !ring.adopted {
		return s.adopt(ctx, ring, use)
	}
	problem := s.mismatch(ring, use)
	news := s.sawRefusal(use, problem)
	if problem != "" {
		s.Meter.SignatureRefused()
		if news {
			s.Log.ErrorContext(ctx, "assinatura de imagem recusada", "tipo", use.Kind, "id", use.ID, "versao", use.Version, "motivo", problem)
			s.Audit.Audit(ctx, platform, "image.signature_failed", use.ID, fmt.Sprintf("versão %d: %s", use.Version, problem))
		}
		return cp.ImageProof{}, cp.NewImageError(cp.ImageSignature, use, problem)
	}
	return use.Proof, nil
}

// sawRefusal guarda a recusa da imagem, ou que ela confere, e diz se isso é novidade:
// as rotinas a conferem a cada volta, e a auditoria só quer a mudança.
func (s *Service) sawRefusal(use cp.ImageUse, problem string) bool {
	key := fmt.Sprintf("%s/%s:%d", use.Kind, use.ID, use.Version)
	s.refusedMu.Lock()
	defer s.refusedMu.Unlock()
	if s.refused[key] == problem {
		return false
	}
	if s.refused == nil {
		s.refused = map[string]string{}
	}
	s.refused[key] = problem
	return true
}

// statement é o que a assinatura de use precisa dizer.
func statement(use cp.ImageUse) imagesign.Statement {
	kind, repo := use.Kind, cp.ImageRepo(use.Image)
	if use.Proof.Digest == "" {
		kind, repo = imagesign.KindExternal, use.Image
	}
	return imagesign.Statement{Kind: kind, ID: use.ID, Version: use.Version, Repo: repo, Digest: use.Proof.Digest, Source: use.Source}
}

// mismatch diz por que a assinatura não serve; vazio, se ela confere.
func (s *Service) mismatch(ring keyring, use cp.ImageUse) string {
	signed := use.Proof.Signature
	if signed == nil {
		return "ela não foi assinada por esta instalação"
	}
	if !imagesign.Verify(*signed, ring.verifiers(s.now())...) {
		return "a chave não é a desta instalação, ou os dados mudaram depois de assinados"
	}
	want, got := statement(use), signed.Statement
	want.V, want.Adopted, want.SignedAt = got.V, got.Adopted, got.SignedAt
	if want != got {
		return "ela foi assinada para outra imagem ou outra versão"
	}
	return ""
}

// Seal implementa cp.ImageGuard.
func (s *Service) Seal(ctx context.Context, use cp.ImageUse) (cp.ImageProof, error) {
	if s.keys == nil {
		return cp.ImageProof{Digest: use.Proof.Digest, Adoptable: true}, nil
	}
	ring, err := s.keys.get(ctx)
	if err != nil {
		return cp.ImageProof{}, err
	}
	return s.sign(ring, use, false)
}

func (s *Service) sign(ring keyring, use cp.ImageUse, adopted bool) (cp.ImageProof, error) {
	st := statement(use)
	st.Adopted = adopted
	signed, err := imagesign.Sign(ring.current, imagesign.New(st, s.now()))
	if err != nil {
		return cp.ImageProof{}, fmt.Errorf("assinando a imagem: %w", err)
	}
	return cp.ImageProof{Digest: use.Proof.Digest, Signature: &signed}, nil
}

// Reseal implementa cp.ImageGuard.
func (s *Service) Reseal(ctx context.Context, from, to cp.ImageUse) (cp.ImageProof, error) {
	if s.trusted(from) {
		to.Proof = cp.ImageProof{}
		return s.Seal(ctx, to)
	}
	proof, err := s.verified(ctx, from)
	if err != nil {
		return cp.ImageProof{}, err
	}
	to.Proof = cp.ImageProof{Digest: proof.Digest}
	return s.Seal(ctx, to)
}

// adopt assina uma imagem de antes das assinaturas, com o conteúdo que ela tem agora.
func (s *Service) adopt(ctx context.Context, ring keyring, use cp.ImageUse) (cp.ImageProof, error) {
	if use.Proof.Digest == "" && cp.BuiltImage(use.Image) {
		builder, ok := s.builder()
		if !ok {
			return cp.ImageProof{}, cp.NewImageError(cp.ImageMissing, use, "")
		}
		digest, err := builder.ResolveImage(ctx, builder.ImageName(cp.ImageRepo(use.Image)))
		if errors.Is(err, provider.ErrNotFound) {
			return cp.ImageProof{}, cp.NewImageError(cp.ImageMissing, use, "")
		}
		if err != nil {
			return cp.ImageProof{}, fmt.Errorf("lendo o digest da imagem: %w", err)
		}
		use.Proof.Digest = digest
	}
	proof, err := s.sign(ring, use, true)
	if err != nil {
		return cp.ImageProof{}, err
	}
	return proof, s.save(ctx, use, proof)
}

func (s *Service) save(ctx context.Context, use cp.ImageUse, proof cp.ImageProof) error {
	if use.Kind == imagesign.KindAgent {
		return s.Store.SetAgentProof(ctx, use.ID, use.Image, proof)
	}
	return s.Store.SetBlueprintProof(ctx, use.ID, use.Version, proof)
}

// inventory são as imagens guardadas no banco.
type inventory struct {
	// all são todas, em vigor ou não, e current, as que uma sandbox nova usaria.
	all, current []cp.ImageUse
	// waiting são as versões mais novas que a em vigor, à espera ou impedidas.
	waiting []waiting
	// pinned são os blueprints e versões que citam a imagem da plataforma pelo nome. Ela
	// não é verificada como deles, mas a assinatura os mantém valendo quando a plataforma
	// passa a usar outra.
	pinned []cp.ImageUse
	owners map[string]string // quem criou cada blueprint
}

type waiting struct {
	use       cp.ImageUse
	status    string
	needsTest bool
}

func (s *Service) inventory(ctx context.Context) (inventory, error) {
	inv := inventory{owners: map[string]string{}}
	saved, err := s.Store.ListBlueprints(ctx)
	if err != nil {
		return inv, err
	}
	versions, err := s.Store.ImageVersions(ctx) // da mais nova para a mais antiga
	if err != nil {
		return inv, err
	}
	agents, err := s.Store.CustomAgents(ctx)
	if err != nil {
		return inv, err
	}
	add := func(use cp.ImageUse, current bool) {
		if s.trusted(use) {
			if !use.Platform && use.Image != "" {
				inv.pinned = append(inv.pinned, use)
			}
			return
		}
		inv.all = append(inv.all, use)
		if current {
			inv.current = append(inv.current, use)
		}
	}
	teams, edited := map[string]string{}, map[string]bool{}
	for _, b := range saved {
		teams[b.ID], inv.owners[b.ID] = b.TeamID, b.CreatedBy
	}
	for _, v := range versions {
		use := v.ImageUse(teams[v.BlueprintID])
		switch v.Status {
		case cp.VersionReady:
			add(use, !edited[v.BlueprintID])
			edited[v.BlueprintID] = true
		case cp.VersionScanning, cp.VersionBlocked:
			add(use, false)
			if !edited[v.BlueprintID] {
				inv.waiting = append(inv.waiting, waiting{use, v.Status, v.NeedsTest})
			}
		case cp.VersionTesting, cp.VersionRejected:
			add(use, false)
		}
	}
	for _, b := range saved {
		add(b.ImageUse(), !edited[b.ID])
	}
	for _, a := range agents {
		add(a.ImageUse(), true)
	}
	return inv, nil
}

// Maintain adota as imagens de antes das assinaturas e assina com a chave de agora
// as que ainda têm a anterior. A adoção acontece uma vez só: terminada, o cofre
// guarda isso, e marcar uma linha no banco não basta para passar por ela.
func (s *Service) Maintain(ctx context.Context) error {
	if s.keys == nil {
		return nil
	}
	ring, err := s.keys.get(ctx)
	if err != nil {
		return err
	}
	if ring.adopted && ring.previous == nil {
		return nil
	}
	if ring.adopted && !s.now().Before(ring.previousUntil) {
		return s.keys.forgetPrevious(ctx)
	}
	inv, err := s.inventory(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, use := range inv.all {
		switch {
		case use.Proof.Signature == nil && use.Proof.Adoptable && !ring.adopted:
			_, err = s.adopt(ctx, ring, use)
		case use.Proof.Signature != nil && use.Proof.Signature.Key != ring.fingerprint() && s.mismatch(ring, use) == "":
			err = s.resign(ctx, ring, use)
		default:
			continue
		}
		var gone *cp.ImageError
		if err != nil && !errors.As(err, &gone) && !errors.Is(err, cp.ErrNotFound) {
			failed = append(failed, fmt.Errorf("assinando a imagem de %s: %w", use.ID, err))
		}
	}
	if err := s.signPinned(ctx, ring, inv); err != nil {
		failed = append(failed, err)
	}
	if len(failed) > 0 {
		return errors.Join(failed...) // a próxima rodada tenta de novo
	}
	if ring.adopted {
		return nil
	}
	return s.keys.endAdoption(ctx)
}

// signPinned assina o que cita a imagem da plataforma pelo nome, se ainda não confere
// com a chave de agora. A configuração da instalação responde por ela.
func (s *Service) signPinned(ctx context.Context, ring keyring, inv inventory) error {
	var failed []error
	for _, use := range inv.pinned {
		if use.Proof.Signature != nil && use.Proof.Signature.Key == ring.fingerprint() && s.mismatch(ring, use) == "" {
			continue
		}
		use.Proof = cp.ImageProof{}
		proof, err := s.sign(ring, use, true)
		if err == nil {
			err = s.save(ctx, use, proof)
		}
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			failed = append(failed, fmt.Errorf("assinando a imagem de %s: %w", use.ID, err))
		}
	}
	return errors.Join(failed...)
}

// resign assina a mesma declaração com a chave de agora.
func (s *Service) resign(ctx context.Context, ring keyring, use cp.ImageUse) error {
	signed, err := imagesign.Sign(ring.current, use.Proof.Signature.Statement)
	if err != nil {
		return err
	}
	return s.save(ctx, use, cp.ImageProof{Digest: use.Proof.Digest, Signature: &signed})
}

// Rotation é o resultado de uma troca de chave.
type Rotation struct {
	// Key é a impressão digital da chave nova.
	Key string `json:"key"`
	// Refused são as imagens que precisam ser construídas ou escolhidas de novo.
	Refused int `json:"refused"`
}

// Rotate troca a chave de assinatura. Com leaked, nada do que a antiga assinou vale
// mais, e cada imagem precisa ser construída de novo.
func (s *Service) Rotate(ctx context.Context, user cp.User, leaked bool) (Rotation, error) {
	if err := cp.Authorize(user, cp.RotateSigningKey, cp.OrgWide); err != nil {
		return Rotation{}, err
	}
	if s.keys == nil {
		return Rotation{}, fmt.Errorf("%w: esta instalação não tem cofre, e não assina as imagens", cp.ErrConflict)
	}
	ring, err := s.keys.rotate(ctx, leaked)
	if err != nil {
		return Rotation{}, err
	}
	detail := "troca"
	if leaked {
		detail = "a chave pode ter vazado"
	}
	s.Audit.Audit(ctx, user, "signing_key.rotate", ring.fingerprint(), detail)
	if err := s.Maintain(ctx); err != nil {
		// A chave já trocou, e a anterior ainda confere: a rotina termina o trabalho.
		s.Log.WarnContext(ctx, "nem todas as imagens foram assinadas com a chave nova", "erro", err)
	}
	inv, err := s.inventory(ctx)
	if err != nil {
		return Rotation{}, err
	}
	if err := s.signPinned(ctx, ring, inv); err != nil {
		s.Log.WarnContext(ctx, "nem todas as imagens foram assinadas com a chave nova", "erro", err)
	}
	out := Rotation{Key: ring.fingerprint()}
	for _, use := range inv.all {
		if s.mismatch(ring, use) != "" {
			out.Refused++
		}
	}
	return out, nil
}

// Security é a situação da verificação e da assinatura na instalação.
type Security struct {
	// SigningKey é a impressão digital da chave; vazia sem cofre.
	SigningKey string `json:"signingKey,omitempty"`
	// Scanner diz se a instalação tem um verificador.
	Scanner bool `json:"scanner"`
	// DBAt é de quando é a base de falhas; DBOld, que ela passou da idade; DBTriedAt e
	// DBError, a última tentativa de atualizá-la.
	DBAt      *time.Time `json:"dbAt,omitempty"`
	DBOld     bool       `json:"dbOld,omitempty"`
	DBTriedAt *time.Time `json:"dbTriedAt,omitempty"`
	DBError   string     `json:"dbError,omitempty"`
	// Base é a imagem de que os blueprints partem.
	Base cp.ImageView `json:"base"`
	// Browser é a do navegador das sandboxes; ausente se a instalação não o oferece.
	Browser *cp.ImageView `json:"browser,omitempty"`
	// WebEditor é a do editor no navegador; ausente se a instalação não o oferece.
	WebEditor *cp.ImageView `json:"webEditor,omitempty"`
}

// Security devolve a situação da verificação e da assinatura.
func (s *Service) Security(ctx context.Context, user cp.User) (Security, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return Security{}, err
	}
	var out Security
	if s.keys != nil {
		ring, err := s.keys.get(ctx)
		if err != nil {
			return Security{}, err
		}
		out.SigningKey = ring.fingerprint()
	}
	_, out.Scanner = s.scanner()
	db := s.scanDB()
	if !db.at.IsZero() {
		out.DBAt, out.DBOld = &db.at, s.now().Sub(db.at) > dbValid
	}
	if !db.tried.IsZero() {
		out.DBTriedAt, out.DBError = &db.tried, db.err
	}
	uses := []cp.ImageUse{{Kind: imagesign.KindBlueprint, Platform: true}}
	var shown []**cp.ImageView
	offered := func(image string, use func(string) cp.ImageUse, to **cp.ImageView) {
		if image != "" {
			uses, shown = append(uses, use(image)), append(shown, to)
		}
	}
	offered(s.AgentImages[cp.BrowserImageID], cp.BrowserImageUse, &out.Browser)
	offered(s.AgentImages[cp.WebEditorImageID], cp.WebEditorImageUse, &out.WebEditor)
	views, err := s.Views(ctx, uses)
	if err != nil {
		return out, err
	}
	out.Base = views[0]
	for i, to := range shown {
		*to = &views[i+1]
	}
	return out, nil
}
