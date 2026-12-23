package images

import (
	"context"
	"errors"
	"fmt"
	"slices"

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

// inUse lê tudo que segura uma imagem: os blueprints em vigor e o original dos salvos,
// as versões que ainda podem valer, os agentes e todas as sandboxes, inclusive as
// suspensas e as reservas. As versões antigas, já substituídas, não contam. Uma leitura
// que falha é um erro: sem saber, não se apaga nada.
func (s *Service) inUse(ctx context.Context, builder provider.ImageBuilder) (used, error) {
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
		if !replaced[v.BlueprintID] && v.Status != cp.VersionFailed {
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
	return u, s.addDigests(ctx, builder, u)
}

// addDigests acha o conteúdo das imagens construídas aqui: as de antes das assinaturas
// e as que ainda constroem só têm o nome no banco.
func (s *Service) addDigests(ctx context.Context, builder provider.ImageBuilder, u used) error {
	for image := range u.names {
		if !cp.BuiltImage(image) {
			continue
		}
		digest, err := builder.ResolveImage(ctx, builder.ImageName(image))
		if errors.Is(err, provider.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("lendo o digest de %s: %w", image, err)
		}
		u.digests[digest] = true
	}
	return nil
}

// Discard implementa cp.ImageGuard.
func (s *Service) Discard(ctx context.Context, images []string) []error {
	out := make([]error, len(images))
	builder, ok := s.builder()
	if !ok || len(images) == 0 {
		return out
	}
	u, err := s.inUse(ctx, builder)
	removed := false
	for i, image := range images {
		if out[i] = err; err == nil {
			var gone bool
			gone, out[i] = discard(ctx, builder, u, image)
			removed = removed || gone
		}
	}
	if removed {
		s.owe(ctx, 0, "")
	}
	return out
}

// discard apaga a imagem, se nada depende dela, e diz se ela existia.
func discard(ctx context.Context, builder provider.ImageBuilder, u used, image string) (bool, error) {
	digest, err := builder.ResolveImage(ctx, image)
	if err == nil && u.holds(image, digest) {
		return false, provider.ErrInUse
	}
	if err == nil {
		err = builder.RemoveImage(ctx, image)
	}
	if errors.Is(err, provider.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
