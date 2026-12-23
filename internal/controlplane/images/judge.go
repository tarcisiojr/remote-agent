package images

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/imagesign"
	"remote-agents/internal/controlplane/provider"
)

// blockDelay é quanto uma falha que apareceu depois demora a impedir a imagem em uso:
// uma publicada à noite não pode parar todo mundo de manhã.
const blockDelay = 7 * 24 * time.Hour

// findings guarda em memória as falhas de cada conteúdo, que são muitas e só mudam
// quando ele é verificado de novo.
type findings struct {
	mu   sync.Mutex
	list map[string]loaded
}

type loaded struct {
	at   time.Time
	list []cp.ImageFinding
}

func (f *findings) drop(digest string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.list, digest)
}

func (s *Service) findings(ctx context.Context, scan cp.ImageScan) ([]cp.ImageFinding, error) {
	if scan.ScannedAt.IsZero() {
		return nil, nil
	}
	s.found.mu.Lock()
	defer s.found.mu.Unlock()
	if have, ok := s.found.list[scan.Digest]; ok && have.at.Equal(scan.ScannedAt) {
		return have.list, nil
	}
	list, err := s.Store.ImageFindings(ctx, scan.Digest)
	if err != nil {
		return nil, err
	}
	if s.found.list == nil {
		s.found.list = map[string]loaded{}
	}
	s.found.list[scan.Digest] = loaded{scan.ScannedAt, list}
	return list, nil
}

// judge é o que é preciso saber para julgar qualquer imagem num instante.
type judge struct {
	s          *Service
	now        time.Time
	states     map[string]cp.ImageScan
	exceptions []cp.ImageException
	// base são as falhas da imagem da plataforma, a de agora e as anteriores.
	base map[[3]string]bool
}

func (s *Service) judge(ctx context.Context) (*judge, error) {
	j := &judge{s: s, now: s.now(), base: map[[3]string]bool{}}
	var err error
	if j.states, err = s.states(ctx); err != nil {
		return nil, err
	}
	if j.exceptions, err = s.Store.ImageExceptions(ctx); err != nil {
		return nil, err
	}
	for _, scan := range j.states {
		if scan.Base != cp.SandboxBase {
			continue
		}
		list, err := s.findings(ctx, scan)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			j.base[f.Key()] = true
		}
	}
	return j, nil
}

// opinion é o que se acha de uma imagem.
type opinion struct {
	view     cp.ImageView
	findings []cp.FindingView
	refusal  *cp.ImageError
}

func (s *Service) look(ctx context.Context, use cp.ImageUse, rules cp.Rules) (opinion, error) {
	j, err := s.judge(ctx)
	if err != nil {
		return opinion{}, err
	}
	return j.look(ctx, use, rules.Blueprints)
}

// allowed recusa a imagem que as regras impedem.
func (s *Service) allowed(ctx context.Context, use cp.ImageUse, rules cp.Rules) error {
	if !rules.Blueprints.Blocks() {
		return nil
	}
	seen, err := s.look(ctx, use, rules)
	if err == nil && seen.refusal != nil {
		err = seen.refusal
	}
	return err
}

func (j *judge) look(ctx context.Context, use cp.ImageUse, rules cp.BlueprintPolicy) (opinion, error) {
	out := opinion{view: cp.ImageView{Digest: use.Proof.Digest, Status: cp.ScanUnverified, Platform: j.s.trusted(use)}, findings: []cp.FindingView{}}
	scan, reason := j.scanOf(use, out.view.Platform)
	if out.view.Platform {
		out.view.Digest = scan.Digest
	}
	if reason == "" {
		out.view.Status = cp.ScanDone
		reason = scan.Reason // a tentativa seguinte falhou
	} else if reason == cp.ScanWaiting {
		out.view.Status = cp.ScanPending
	}
	out.view.Reason = cp.ScanReasons[reason]
	if !scan.ScannedAt.IsZero() {
		out.view.DBAt, out.view.ScannedAt = &scan.DBAt, &scan.ScannedAt
	}
	list, err := j.s.findings(ctx, scan)
	if err != nil {
		return opinion{}, err
	}
	var blocking cp.SeverityCounts
	var names []string
	for _, f := range list {
		key := f.Key()
		v := cp.FindingView{ImageFinding: f, Key: strings.Join(key[:], "|"), Group: cp.FindingOwn}
		switch {
		case out.view.Platform || j.base[f.Key()]:
			v.Group = cp.FindingBase
			out.view.Base.Add(f.Vulnerability)
		case j.excepted(use, cp.ExceptionVulnerability, f.Vulnerability):
			v.Group = cp.FindingExcepted
			out.view.Excepted.Add(f.Vulnerability)
		default:
			out.view.Own.Add(f.Vulnerability)
			if (f.Fixed == "" && !rules.Unfixed.Value) || !rules.BlockFrom.Value.Covers(f.Severity) {
				break
			}
			if f.Since != nil && j.now.Before(f.Since.Add(blockDelay)) {
				at := f.Since.Add(blockDelay)
				v.BlocksAt = &at
				if out.view.BlocksAt == nil || at.Before(*out.view.BlocksAt) {
					out.view.BlocksAt = &at
				}
				break
			}
			v.Blocking = true
			out.view.Blocking++
			blocking.Add(f.Vulnerability)
			names = append(names, f.ID+" em "+f.Package)
		}
		out.findings = append(out.findings, v)
	}
	switch {
	case out.view.Platform:
	case out.view.Blocking > 0:
		detail := countText(blocking)
		if use.Kind == imagesign.KindAgent {
			// As falhas de um agente não têm tela própria: a recusa diz quais são.
			detail += " (" + firstOf(names) + ")"
		}
		out.refusal = cp.NewImageError(cp.ImageBlocked, use, detail)
	case out.view.Status != cp.ScanDone && rules.Unverified.Value && !j.excepted(use, cp.ExceptionUnverified, provider.Vulnerability{}):
		out.refusal = cp.NewImageError(cp.ImageUnverified, use, out.view.Reason)
	}
	if out.refusal != nil {
		out.view.BlockedReason = out.refusal.Message
	}
	return out, nil
}

// scanOf acha a verificação da imagem e diz por que ela não vale; vazio, se vale.
func (j *judge) scanOf(use cp.ImageUse, platform bool) (cp.ImageScan, string) {
	var scan cp.ImageScan
	switch {
	case platform && use.Kind == imagesign.KindAgent:
		scan, _ = latestBase(j.states, use.ID)
	case platform:
		scan, _ = latestBase(j.states, cp.SandboxBase)
	case use.Proof.Digest == "" && !cp.BuiltImage(use.Image):
		return scan, cp.ScanExternal
	default:
		scan = j.states[use.Proof.Digest]
	}
	switch {
	case scan.Status == cp.ScanDone && j.now.Sub(scan.ScannedAt) > scanValid:
		return scan, cp.ScanOld
	case scan.Status == cp.ScanDone:
		return scan, ""
	case scan.Status == cp.ScanUnverified:
		return scan, scan.Reason
	}
	if _, ok := j.s.scanner(); !ok {
		return scan, cp.ScanNoScanner
	}
	return scan, cp.ScanWaiting
}

func (j *judge) excepted(use cp.ImageUse, kind string, v provider.Vulnerability) bool {
	return slices.ContainsFunc(j.exceptions, func(e cp.ImageException) bool {
		return e.Active(j.now) && e.Kind == kind && e.VulnID == v.ID && e.Package == v.Package && reaches(e, use)
	})
}

// reaches diz se a exceção vale para a imagem.
func reaches(e cp.ImageException, use cp.ImageUse) bool {
	switch e.Scope {
	case cp.ExceptionOrganization:
		return true
	case cp.ExceptionAgent:
		return use.Kind == imagesign.KindAgent && use.ID == e.TargetID
	}
	return use.Kind == imagesign.KindBlueprint && use.ID == e.TargetID
}

// countText escreve as contagens: "1 falha crítica e 2 altas".
func countText(c cp.SeverityCounts) string {
	var parts []string
	for _, g := range []struct {
		n         int
		one, many string
	}{{c.Critical, "crítica", "críticas"}, {c.High, "alta", "altas"}, {c.Medium, "média", "médias"}, {c.Low, "baixa", "baixas"}} {
		if g.n == 0 {
			continue
		}
		name, noun := g.many, "falhas "
		if g.n == 1 {
			name, noun = g.one, "falha "
		}
		if len(parts) > 0 {
			noun = ""
		}
		parts = append(parts, fmt.Sprintf("%d %s%s", g.n, noun, name))
	}
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " e " + parts[len(parts)-1]
}

// maxNamed é quantas falhas a recusa de um agente nomeia.
const maxNamed = 5

func firstOf(names []string) string {
	if extra := len(names) - maxNamed; extra > 0 {
		return fmt.Sprintf("%s e mais %d", strings.Join(names[:maxNamed], ", "), extra)
	}
	return strings.Join(names, ", ")
}

// Views diz o que se sabe de cada imagem, na mesma ordem. Cada uma é julgada pelas
// regras do time dela.
func (s *Service) Views(ctx context.Context, uses []cp.ImageUse) ([]cp.ImageView, error) {
	j, err := s.judge(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := s.rules(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]cp.ImageView, 0, len(uses))
	for _, use := range uses {
		seen, err := j.look(ctx, use, rules(use.TeamID).Blueprints)
		if err != nil {
			return nil, err
		}
		if !seen.view.Platform {
			s.showSignature(ctx, use, &seen.view)
		}
		out = append(out, seen.view)
	}
	return out, nil
}

// WouldBlock conta os blueprints em uso que hoje abrem sandboxes e deixariam de abrir se
// as regras da organização fossem org.
func (s *Service) WouldBlock(ctx context.Context, org cp.TeamPolicy) (int, error) {
	list, err := s.Library.All(ctx)
	if err != nil {
		return 0, err
	}
	now, err := s.rules(ctx)
	if err != nil {
		return 0, err
	}
	next, err := s.Policies.RulesUnder(ctx, org)
	if err != nil {
		return 0, err
	}
	j, err := s.judge(ctx)
	if err != nil {
		return 0, err
	}
	blocks := func(use cp.ImageUse, rules cp.Rules) (bool, error) {
		seen, err := j.look(ctx, use, rules.Blueprints)
		return seen.refusal != nil, err
	}
	count := 0
	for _, b := range list {
		use := b.ImageUse()
		was, err := blocks(use, now(use.TeamID))
		if err != nil {
			return 0, err
		}
		will, err := blocks(use, next(use.TeamID))
		if err != nil {
			return 0, err
		}
		if will && !was {
			count++
		}
	}
	return count, nil
}

// showSignature põe na vista a situação da assinatura.
func (s *Service) showSignature(ctx context.Context, use cp.ImageUse, v *cp.ImageView) {
	if s.keys == nil {
		v.SignatureNote = "esta instalação não tem cofre, e não assina as imagens"
		return
	}
	ring, err := s.keys.get(ctx)
	switch {
	case err != nil:
		v.SignatureNote = "não foi possível ler a chave no cofre"
	case use.Proof.Signature == nil && use.Proof.Adoptable && !ring.adopted:
		v.SignatureNote = "ela ainda vai ser assinada"
	default:
		if v.SignatureError = s.mismatch(ring, use); v.SignatureError == "" {
			v.SignedAt, v.Adopted = &use.Proof.Signature.SignedAt, use.Proof.Signature.Adopted
		}
	}
}

// Findings são as falhas da imagem, com o que cada uma causa.
func (s *Service) Findings(ctx context.Context, use cp.ImageUse) ([]cp.FindingView, error) {
	rules, err := s.rules(ctx)
	if err != nil {
		return nil, err
	}
	seen, err := s.look(ctx, use, rules(use.TeamID))
	return seen.findings, err
}

// Settle decide as versões que esperam: a verificada passa a valer ou é impedida, e a
// impedida volta a valer se a regra ou uma exceção nova deixar.
func (s *Service) Settle(ctx context.Context) error {
	inv, err := s.inventory(ctx)
	if err != nil || len(inv.waiting) == 0 {
		return err
	}
	j, err := s.judge(ctx)
	if err != nil {
		return err
	}
	rules, err := s.rules(ctx)
	if err != nil {
		return err
	}
	for _, v := range inv.waiting {
		policy := rules(v.use.TeamID).Blueprints
		seen, err := j.look(ctx, v.use, policy)
		if err != nil {
			return err
		}
		if v.status == cp.VersionScanning && seen.view.Status == cp.ScanPending && policy.Blocks() {
			continue // a verificação ainda vai dizer
		}
		to, action, detail := cp.VersionReady, "blueprint.unblocked", ""
		if v.needsTest {
			to = cp.VersionTesting // ela ainda precisa passar no teste
		}
		if seen.refusal != nil {
			to, action, detail = cp.VersionBlocked, "blueprint.blocked", seen.refusal.Message
		}
		if to == v.status {
			continue
		}
		moved, err := s.Store.SetVersionStatus(ctx, v.use.ID, v.use.Version, v.status, to)
		if err != nil {
			return err
		}
		if moved && (to == cp.VersionBlocked || v.status == cp.VersionBlocked) {
			s.Audit.Audit(ctx, platform, action, v.use.ID, strings.TrimSuffix(fmt.Sprintf("versão %d: %s", v.use.Version, detail), ": "))
		}
	}
	return nil
}
