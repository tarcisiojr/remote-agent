package images

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

// used são as imagens de que algo ainda depende. Valem o nome e o conteúdo: o registry
// apaga por digest, e com ele vão todos os nomes que a imagem tem no repositório.
type used struct {
	names, digests map[string]bool
	// installing são os agentes com a instalação em curso: a imagem nova só entra no
	// banco quando ela termina.
	installing []string
}

func (u used) add(image, digest string) {
	if image != "" {
		u.names[cp.ImageRepo(image)] = true
	}
	if digest != "" {
		u.digests[digest] = true
	}
}

func (u used) holds(image, digest string) bool {
	return u.names[cp.ImageRepo(image)] || u.digests[digest] ||
		slices.ContainsFunc(u.installing, func(id string) bool { return cp.IsAgentImage(image, id) })
}

// usage confere o uso das imagens durante uma passada. O conteúdo de um nome não muda, e
// fica guardado: perguntar por ele é lento, e nada lento pode ficar entre a leitura do
// banco e a exclusão.
type usage struct {
	s       *Service
	builder provider.ImageBuilder
	// known é o conteúdo de cada nome já consultado; vazio, a imagem não existe.
	known map[string]string
	// last é a última leitura.
	last used
}

func (s *Service) newUsage(ctx context.Context, builder provider.ImageBuilder) (*usage, error) {
	l := &usage{s: s, builder: builder, known: map[string]string{}}
	return l, l.read(ctx)
}

// read lê de novo o que está em uso. Ela termina sempre no banco: se apareceu um nome
// novo, o conteúdo dele é buscado e o banco é lido outra vez.
func (l *usage) read(ctx context.Context) error {
	for {
		u, err := l.s.inUse(ctx)
		if err != nil {
			return err
		}
		asked := false
		for image := range u.names {
			if _, ok := l.known[image]; ok || !cp.BuiltImage(image) {
				continue
			}
			digest, err := l.builder.ResolveImage(ctx, l.builder.ImageName(image))
			if err != nil && !errors.Is(err, provider.ErrNotFound) {
				return fmt.Errorf("lendo o digest de %s: %w", image, err)
			}
			l.known[image], asked = digest, true
		}
		if asked {
			continue
		}
		for image := range u.names {
			u.add("", l.known[image]) // as de antes das assinaturas só têm o nome no banco
		}
		l.last = u
		return nil
	}
}

// inUse lê do banco tudo que segura uma imagem: os blueprints em vigor e o original dos
// salvos, as versões que ainda podem valer, os agentes e todas as sandboxes, inclusive as
// suspensas e as reservas. As versões antigas, já substituídas, não contam. Uma leitura
// que falha é um erro: sem saber, não se apaga nada.
func (s *Service) inUse(ctx context.Context) (used, error) {
	u := used{names: map[string]bool{}, digests: map[string]bool{}}
	current, err := s.Library.All(ctx)
	if err != nil {
		return u, err
	}
	saved, err := s.Store.ListBlueprints(ctx) // sem edições: é ao que "restaurar original" volta
	if err != nil {
		return u, err
	}
	versions, err := s.Store.ImageVersions(ctx) // da mais nova para a mais antiga
	if err != nil {
		return u, err
	}
	agents, err := s.Store.CustomAgents(ctx)
	if err != nil {
		return u, err
	}
	sandboxes, err := s.Store.ListSandboxes(ctx, cp.Everything)
	if err != nil {
		return u, err
	}
	u.add(s.SandboxImage, "")
	for _, image := range s.AgentImages {
		u.add(image, "")
	}
	for _, b := range slices.Concat(current, saved) {
		u.add(b.Image, b.Proof.Digest)
	}
	replaced := map[string]bool{}
	for _, v := range versions {
		if !replaced[v.BlueprintID] && v.Status != cp.VersionFailed && v.Status != cp.VersionRejected {
			u.add(v.Image, v.Proof.Digest)
		}
		replaced[v.BlueprintID] = replaced[v.BlueprintID] || v.Status == cp.VersionReady
	}
	for _, a := range agents {
		u.add(a.Image, a.Proof.Digest)
		if a.Build == cp.AgentBuilding {
			u.installing = append(u.installing, a.ID)
		}
	}
	for _, sb := range sandboxes {
		u.add("", sb.ImageDigest)
	}
	return u, nil
}

// Discard implementa cp.ImageGuard.
func (s *Service) Discard(ctx context.Context, images []string) []error {
	out := make([]error, len(images))
	builder, ok := s.builder()
	if !ok || len(images) == 0 {
		return out
	}
	look, err := s.newUsage(ctx, builder)
	removed := false
	for i, image := range images {
		if out[i] = err; err == nil {
			var gone bool
			gone, out[i] = look.discard(ctx, image)
			removed = removed || gone
		}
	}
	if removed {
		s.owe(ctx, 0, "")
	}
	return out
}

// discard apaga a imagem, se nada depende dela, e diz se ela existia. O conteúdo fica
// marcado antes da última leitura do banco: o que passar a usá-lo depois dela vê a marca,
// ou que ele já não existe, em Confirm.
func (l *usage) discard(ctx context.Context, image string) (bool, error) {
	digest, err := l.builder.ResolveImage(ctx, image)
	if errors.Is(err, provider.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if l.last.holds(image, digest) { // sem marcar: ela pode ser a em vigor
		return false, provider.ErrInUse
	}
	defer l.s.leaving.mark(digest)()
	if err := l.read(ctx); err != nil {
		return false, err
	}
	if l.last.holds(image, digest) {
		return false, provider.ErrInUse
	}
	err = l.builder.RemoveImage(ctx, image)
	if errors.Is(err, provider.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// leaving são os conteúdos que estão sendo apagados agora.
type leaving struct {
	mu      sync.Mutex
	digests map[string]int
}

// mark marca o conteúdo e devolve como tirar a marca.
func (l *leaving) mark(digest string) (done func()) {
	l.count(digest, 1)
	return func() { l.count(digest, -1) }
}

func (l *leaving) count(digest string, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.digests == nil {
		l.digests = map[string]int{}
	}
	if l.digests[digest] += n; l.digests[digest] == 0 {
		delete(l.digests, digest)
	}
}

func (l *leaving) has(digest string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.digests[digest] > 0
}

// Confirm implementa cp.ImageGuard.
func (s *Service) Confirm(ctx context.Context, use cp.ImageUse) error {
	if s.trusted(use) || use.Proof.Digest == "" && !cp.BuiltImage(use.Image) {
		return nil
	}
	builder, ok := s.builder()
	if !ok {
		return cp.NewImageError(cp.ImageMissing, use, "")
	}
	image := builder.ImageName(cp.ImageRepo(use.Image))
	digest, err := use.Proof.Digest, error(nil)
	if digest == "" {
		digest, err = builder.ResolveImage(ctx, image)
	}
	// Nesta ordem: a marca sai depois que a imagem já não existe.
	if err == nil && s.leaving.has(digest) {
		err = provider.ErrNotFound
	}
	if err == nil {
		_, err = builder.ResolveImage(ctx, builder.ImageRef(image, digest))
	}
	if errors.Is(err, provider.ErrNotFound) {
		return cp.NewImageError(cp.ImageMissing, use, "")
	}
	if err != nil {
		return fmt.Errorf("conferindo a imagem: %w", err)
	}
	return nil
}
