package images

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/imagesign"
	"remote-agents/internal/controlplane/provider"
)

const (
	// scanEvery é de quanto em quanto tempo uma imagem em vigor é verificada de novo:
	// falhas novas aparecem em imagens antigas.
	scanEvery = 7 * 24 * time.Hour
	// scanValid é até quando vale o último resultado, se as tentativas falham.
	scanValid = 21 * 24 * time.Hour
	// scanRetry é a espera depois de uma tentativa que falhou.
	scanRetry = 24 * time.Hour
	// dbValid é a idade máxima da base de falhas.
	dbValid = 7 * 24 * time.Hour
	// requestPause é o intervalo entre os pedidos de verificar de novo.
	requestPause = 10 * time.Minute
	// scanKeep é quanto fica o resultado de uma imagem que ninguém guarda mais. A de um
	// agente em instalação ainda não está no banco.
	scanKeep = 24 * time.Hour
)

// target é um conteúdo a verificar.
type target struct {
	digest, image string
	base          string
	use           cp.ImageUse // vazio numa imagem da plataforma
	// inUse diz que ela já abre sandboxes, mesmo sem ter sido verificada, onde as regras
	// impedem falhas: o que se achar agora também dá o prazo.
	inUse bool
}

func targetOf(use cp.ImageUse) target {
	return target{digest: use.Proof.Digest, image: use.Image, use: use}
}

func (s *Service) scanner() (provider.ImageScanner, bool) {
	scanner, ok := s.Provider.(provider.ImageScanner)
	return scanner, ok && scanner.CanScan()
}

// states são as verificações guardadas, por digest.
func (s *Service) states(ctx context.Context) (map[string]cp.ImageScan, error) {
	list, err := s.Store.ImageScans(ctx)
	out := make(map[string]cp.ImageScan, len(list))
	for _, scan := range list {
		out[scan.Digest] = scan
	}
	return out, err
}

// due diz se é hora de verificar.
func (s *Service) due(scan cp.ImageScan) bool {
	idle, db := s.now().Sub(scan.AttemptedAt), s.scanDB()
	switch {
	case scan.RequestedAt != nil || scan.Status == "" || scan.Status == cp.ScanPending:
		return true
	case scan.Reason == cp.ScanNoScanner:
		_, ok := s.scanner()
		return ok
	case scan.Reason == cp.ScanNoDB || scan.Reason == cp.ScanOldDB:
		return db.changed.After(scan.AttemptedAt) || idle >= scanRetry
	case scan.Reason == cp.ScanNothing: // uma base nova não traz o que ela não tem
		return idle >= scanEvery
	case scan.Reason != "":
		return idle >= scanRetry
	case scan.Base != "": // acompanha a base: o que vem dela é dela na mesma data
		return scan.DBAt.Before(db.at) || idle >= scanEvery
	}
	return idle >= scanEvery
}

// scan verifica o conteúdo, se for hora, e guarda o resultado. Há uma verificação por
// vez na instalação. fresh diz que apareceu uma falha que não estava na anterior.
func (s *Service) scan(ctx context.Context, t target) (fresh bool, err error) {
	s.scanning.Lock()
	defer s.scanning.Unlock()
	if ctx.Err() != nil { // o prazo acabou na fila: a rotina verifica depois
		return false, ctx.Err()
	}
	states, err := s.states(ctx)
	if err != nil {
		return false, err
	}
	before := states[t.digest]
	if !s.due(before) {
		return false, nil
	}
	started := time.Now()
	report, reason := s.read(ctx, t)
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return false, ctx.Err() // o desligamento não é um resultado
	}
	now := s.now().UTC()
	after := cp.ImageScan{Digest: t.digest, Image: cp.ImageRepo(t.image), Base: cmp.Or(t.base, before.Base), Status: cp.ScanUnverified, Reason: reason, AttemptedAt: now}
	var previous []cp.ImageFinding
	if before.Status == cp.ScanDone {
		if previous, err = s.Store.ImageFindings(ctx, t.digest); err != nil {
			return false, err
		}
	}
	if reason == "" {
		after.Status, after.DBAt, after.ScannedAt = cp.ScanDone, report.DBAt, now
		after.Findings, fresh = compare(previous, report.Vulnerabilities, before.Status == cp.ScanDone || t.inUse, now)
	} else if before.Status == cp.ScanDone {
		after = before
		after.Reason, after.AttemptedAt, after.Findings = reason, now, previous
	}
	result := cp.ScanDone
	if reason != "" {
		result = cp.ScanUnverified
	}
	s.Meter.ImageScanned(result, time.Since(started))
	// O resultado precisa ser gravado mesmo se o prazo de quem esperava acabou.
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return fresh, s.Store.SaveImageScan(save, after)
}

// read verifica a imagem e diz por que não deu, se não deu. Só o que foi lido até o
// fim, com uma base recente, é um resultado.
func (s *Service) read(ctx context.Context, t target) (provider.ScanReport, string) {
	scanner, ok := s.scanner()
	builder, builds := s.builder()
	if !ok || !builds {
		return provider.ScanReport{}, cp.ScanNoScanner
	}
	report, err := scanner.ScanImage(ctx, builder.ImageRef(builder.ImageName(cp.ImageRepo(t.image)), t.digest))
	if err == nil {
		s.sawDB(report.DBAt)
		if s.now().Sub(report.DBAt) > dbValid {
			return provider.ScanReport{}, cp.ScanOldDB
		}
		return report, ""
	}
	if errors.Is(err, provider.ErrScanNothing) {
		s.Log.InfoContext(ctx, "imagem sem o que verificar", "imagem", t.image, "digest", t.digest, "motivo", err)
		return provider.ScanReport{}, cp.ScanNothing
	}
	s.Log.WarnContext(ctx, "imagem não verificada", "imagem", t.image, "digest", t.digest, "erro", err)
	switch {
	case errors.Is(err, provider.ErrNoScanDB):
		return provider.ScanReport{}, cp.ScanNoDB
	case errors.Is(err, provider.ErrScanUnsupported):
		return provider.ScanReport{}, cp.ScanUnsupported
	case errors.Is(err, provider.ErrNotFound):
		return provider.ScanReport{}, cp.ScanMissing
	case errors.Is(err, context.DeadlineExceeded):
		return provider.ScanReport{}, cp.ScanTimeout
	}
	return provider.ScanReport{}, cp.ScanFailed
}

// compare ordena as falhas, das mais graves para as menos, e marca as novas. A que
// ganhou correção ou ficou mais grave também é nova: antes ela não impedia.
func compare(previous []cp.ImageFinding, found []provider.Vulnerability, compares bool, now time.Time) (out []cp.ImageFinding, fresh bool) {
	known := make(map[[3]string]cp.ImageFinding, len(previous))
	for _, f := range previous {
		known[f.Key()] = f
	}
	for _, v := range found {
		f := cp.ImageFinding{Vulnerability: v}
		if old, ok := known[v.Key()]; ok && (old.Fixed != "" || v.Fixed == "") && gravity(v.Severity) >= gravity(old.Severity) {
			f.Since = old.Since
		} else if compares {
			f.Since, fresh = &now, true
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b cp.ImageFinding) int {
		return cmp.Or(gravity(a.Severity)-gravity(b.Severity), strings.Compare(a.ID, b.ID), strings.Compare(a.Package, b.Package), strings.Compare(a.Version, b.Version))
	})
	return out, fresh
}

// gravity é a posição da gravidade: zero é a maior.
func gravity(severity string) int { return slices.Index(provider.Severities, severity) }

// baseTargets são as imagens da plataforma. A que não se acha fica de fora: no
// Kubernetes, só a de que os blueprints partem chega ao registry, com KeepBase.
func (s *Service) baseTargets(ctx context.Context, states map[string]cp.ImageScan) []target {
	var out []target
	if builder, ok := s.builder(); ok {
		images := map[string]string{cp.SandboxBase: s.SandboxImage}
		for id, image := range s.AgentImages {
			images[id] = image
		}
		for _, name := range slices.Sorted(maps.Keys(images)) {
			if images[name] == "" {
				continue
			}
			if digest, err := builder.ResolveImage(ctx, images[name]); err == nil {
				out = append(out, target{digest: digest, image: images[name], base: name})
			}
		}
	}
	if slices.ContainsFunc(out, func(t target) bool { return t.base == cp.SandboxBase }) {
		return out
	}
	if scan, ok := latestBase(states, cp.SandboxBase); ok {
		out = append(out, target{digest: scan.Digest, image: scan.Image, base: scan.Base})
	}
	return out
}

// latestBase é a verificação da imagem da plataforma em uso: a que ainda espera ou a
// última tentada.
func latestBase(states map[string]cp.ImageScan, name string) (out cp.ImageScan, ok bool) {
	for _, digest := range slices.Sorted(maps.Keys(states)) {
		scan := states[digest]
		if scan.Base != name {
			continue
		}
		if !ok || scan.Status == cp.ScanPending || out.Status != cp.ScanPending && scan.AttemptedAt.After(out.AttemptedAt) {
			out, ok = scan, true
		}
	}
	return out, ok
}

// KeepBase implementa cp.ImageGuard.
func (s *Service) KeepBase(ctx context.Context, image, digest string) error {
	if digest == "" {
		return nil
	}
	states, err := s.states(ctx)
	if err != nil {
		return err
	}
	if _, known := states[digest]; known {
		return nil
	}
	return s.Store.SaveImageScan(ctx, cp.ImageScan{Digest: digest, Image: cp.ImageRepo(image), Base: cp.SandboxBase, Status: cp.ScanPending})
}

// scanBases verifica antes o que vem da plataforma, para não o cobrar de quem a usa.
func (s *Service) scanBases(ctx context.Context) error {
	states, err := s.states(ctx)
	if err != nil {
		return err
	}
	for _, t := range s.baseTargets(ctx, states) {
		if s.due(states[t.digest]) {
			if _, err := s.scan(ctx, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// Inspect implementa cp.ImageGuard.
func (s *Service) Inspect(ctx context.Context, use cp.ImageUse, rules cp.Rules) error {
	if s.trusted(use) || !rules.Blueprints.Blocks() {
		s.wake()
		return nil
	}
	if use.Proof.Digest != "" {
		if err := s.scanBases(ctx); err != nil {
			return err
		}
		if _, err := s.scan(ctx, targetOf(use)); err != nil {
			return err
		}
	}
	return s.allowed(ctx, use, rules)
}

// ScanDue verifica as imagens em vigor que ainda não foram, as pedidas de novo e as
// de mais de uma semana, uma por vez.
func (s *Service) ScanDue(ctx context.Context) error {
	if err := s.scanBases(ctx); err != nil {
		return err
	}
	inv, err := s.inventory(ctx)
	if err != nil {
		return err
	}
	states, err := s.states(ctx)
	if err != nil {
		return err
	}
	rules, err := s.rules(ctx)
	if err != nil {
		return err
	}
	var current []target
	for _, use := range inv.current {
		t := targetOf(use)
		t.inUse = rules(use.TeamID).Blueprints.Blocks()
		current = append(current, t)
	}
	for _, v := range inv.waiting {
		current = append(current, targetOf(v.use))
	}
	for _, use := range inv.all { // uma versão antiga só quando alguém pede
		if states[use.Proof.Digest].RequestedAt != nil {
			current = append(current, targetOf(use))
		}
	}
	var failed []error
	for _, t := range current {
		if t.digest == "" || !s.due(states[t.digest]) {
			continue
		}
		fresh, err := s.scan(ctx, t)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && fresh {
			err = s.warn(ctx, t.use, inv.owners[t.use.ID])
		}
		failed = append(failed, err)
	}
	return errors.Join(append(failed, s.forget(ctx, inv, states))...)
}

// warn conta a quem fez o blueprint, ou a quem administra os agentes, que uma falha
// nova vai impedir a imagem em uso.
func (s *Service) warn(ctx context.Context, use cp.ImageUse, owner string) error {
	rules, err := s.rules(ctx)
	if err != nil {
		return err
	}
	seen, err := s.look(ctx, use, rules(use.TeamID))
	if err != nil || seen.view.BlocksAt == nil {
		return err
	}
	day := seen.view.BlocksAt.Format("02/01/2006")
	s.Audit.Audit(ctx, platform, "image.new_flaw", use.ID, "ela impede a imagem a partir de "+day)
	if s.Notify == nil {
		return nil
	}
	if use.Kind == imagesign.KindBlueprint {
		s.Notify(owner, fmt.Sprintf("A imagem do blueprint %s tem uma falha de segurança nova, que já tem correção. A partir de %s ele não abre sandboxes novas: construa de novo a versão antes disso.", use.ID, day))
		return nil
	}
	users, err := s.Store.ListUsers(ctx)
	for _, u := range users {
		if !u.Disabled && cp.Can(u, cp.ManageAgents, cp.OrgWide) {
			s.Notify(u.ID, fmt.Sprintf("O agente %s tem uma falha de segurança nova, que já tem correção. A partir de %s ele fica de fora das sandboxes novas: instale-o de novo antes disso.", use.ID, day))
		}
	}
	return err
}

// forget apaga os resultados das imagens que ninguém guarda mais. Os da plataforma
// ficam: há versões que partiram de uma anterior.
func (s *Service) forget(ctx context.Context, inv inventory, states map[string]cp.ImageScan) error {
	kept := map[string]bool{}
	for _, use := range inv.all {
		kept[use.Proof.Digest] = true
	}
	for digest, scan := range states {
		if kept[digest] || scan.Base != "" || s.now().Sub(scan.AttemptedAt) < scanKeep {
			continue
		}
		if err := s.Store.DeleteImageScan(ctx, digest); err != nil {
			return err
		}
		s.found.drop(digest)
	}
	return nil
}

// Request pede para verificar de novo a imagem de uma versão. Quem chama confere que
// a pessoa edita o blueprint.
func (s *Service) Request(ctx context.Context, use cp.ImageUse) error {
	if s.trusted(use) || use.Proof.Digest == "" {
		return fmt.Errorf("%w: só se verificam imagens construídas nesta instalação", cp.ErrInvalidInput)
	}
	if _, ok := s.scanner(); !ok {
		return fmt.Errorf("%w: %s", cp.ErrConflict, cp.ScanReasons[cp.ScanNoScanner])
	}
	states, err := s.states(ctx)
	if err != nil {
		return err
	}
	scan, known := states[use.Proof.Digest]
	if known && (scan.RequestedAt != nil || s.now().Sub(scan.AttemptedAt) < requestPause) {
		return fmt.Errorf("%w: a imagem acabou de ser verificada ou já está na fila; tente de novo em alguns minutos", cp.ErrConflict)
	}
	if !known {
		if err := s.Store.SaveImageScan(ctx, cp.ImageScan{Digest: use.Proof.Digest, Image: cp.ImageRepo(use.Image), Status: cp.ScanPending}); err != nil {
			return err
		}
	}
	if err := s.Store.RequestImageScan(ctx, use.Proof.Digest, s.now().UTC()); err != nil {
		return err
	}
	s.wake()
	return nil
}
