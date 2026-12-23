package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// StoredImage é uma imagem guardada na instalação.
type StoredImage struct {
	// Name é o nome completo, como em ImageName, e Digest, o conteúdo.
	Name, Digest string
	// Layers são as partes da imagem e quanto cada uma ocupa. Uma parte dividida com
	// outra imagem aparece nas duas, com a mesma chave.
	Layers map[string]int64
	// InUse diz que uma sandbox, ligada ou parada, depende dela.
	InUse bool
}

// ErrRegistryBusy diz que o registry não pode parar agora: há imagem sendo construída,
// verificada ou apagada.
var ErrRegistryBusy = errors.New("o registry está em uso")

// RegistryCompactor é implementado pelos providers em que apagar uma imagem não devolve
// o disco na hora: o espaço só volta com o registry parado.
type RegistryCompactor interface {
	// OnRegistry diz se é esse o caso desta instalação.
	OnRegistry() bool
	// CanCompact diz se a instalação deixa a plataforma parar o registry.
	CanCompact() bool
	// CompactRegistry para o registry e o liga de novo; é ao ligar que ele recupera o
	// espaço. Chama stopping logo antes de parar, para quem chama poder religá-lo se
	// cair no meio, e só volta com ele respondendo. ErrRegistryBusy se não dá agora.
	CompactRegistry(ctx context.Context, stopping func() error) error
	// StartRegistry liga o registry que ficou parado e espera ele responder.
	StartRegistry(ctx context.Context) error
	// HasLayer diz se o registry ainda guarda uma parte da imagem.
	HasLayer(ctx context.Context, image, layer string) (bool, error)
}

// ListImages lista as imagens que esta instância construiu. As de outro control plane no
// mesmo Docker ficam de fora: só ele sabe se as usa.
func (d *Docker) ListImages(ctx context.Context) ([]StoredImage, error) {
	inUse, err := d.mountedImages(ctx)
	if err != nil {
		return nil, err
	}
	var found []struct {
		ID         string `json:"Id"`
		RepoTags   []string
		Labels     map[string]string
		Size       int64
		SharedSize int64
	}
	query := url.Values{"filters": {`{"label":["` + labelPrefix + `blueprint=true"]}`}, "shared-size": {"1"}}
	if err := d.do(ctx, http.MethodGet, "/images/json?"+query.Encode(), nil, &found); err != nil {
		return nil, err
	}
	var out []StoredImage
	for _, image := range found {
		if image.Labels[labelPrefix+"instance"] != d.Instance {
			continue
		}
		own := image.Size - max(image.SharedSize, 0) // -1 se o Docker não calculou
		for _, tag := range image.RepoTags {
			out = append(out, StoredImage{Name: tag, Digest: image.ID, Layers: map[string]int64{image.ID: own}, InUse: inUse[image.ID] || inUse[tag]})
		}
	}
	return out, nil
}

// mountedImages são as imagens de que os containers dependem, ligados ou não: a de que
// nasceram e as dos agentes, que eles só montam.
func (d *Docker) mountedImages(ctx context.Context) (map[string]bool, error) {
	var containers []struct {
		Image, ImageID string
		Mounts         []struct{ Type, Name string }
	}
	if err := d.do(ctx, http.MethodGet, "/containers/json?all=1", nil, &containers); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, c := range containers {
		out[c.Image], out[c.ImageID] = true, true
		for _, m := range c.Mounts {
			if m.Type == "image" {
				out[m.Name] = true
			}
		}
	}
	return out, nil
}

// manifest é a parte de um manifesto, de imagem ou de índice, que diz do que ela é feita.
type manifest struct {
	Config    *part
	Layers    []part
	Manifests []part
}

type part struct {
	Digest string
	Size   int64
}

// ListImages lista tudo que o registry do cluster guarda com nome: também o que não é da
// plataforma, porque pode dividir camadas com o que é.
func (k *Kubernetes) ListImages(ctx context.Context) ([]StoredImage, error) {
	if !k.CanBuild() {
		return nil, ErrDockerUnavailable
	}
	k.registry.RLock()
	defer k.registry.RUnlock()
	var sets json.RawMessage
	if err := k.do(ctx, http.MethodGet, k.statefulSet(""), nil, &sets); err != nil {
		return nil, err
	}
	repos, err := k.registryNames(ctx, "/v2/_catalog?n=500")
	if err != nil {
		return nil, err
	}
	var out []StoredImage
	held := map[string]bool{}
	for _, repo := range repos {
		tags, err := k.registryNames(ctx, "/v2/"+repo+"/tags/list")
		if err != nil {
			return nil, err
		}
		for _, tag := range tags {
			image := StoredImage{Name: k.ImageName(repo + ":" + tag), Layers: map[string]int64{}}
			image.Digest, err = k.readManifest(ctx, repo, tag, image.Layers)
			if errors.Is(err, ErrNotFound) { // apagada durante a leitura
				continue
			}
			if err != nil {
				return nil, err
			}
			if inUse(sets, image.Name, image.Digest) {
				held[image.Digest] = true
			}
			out = append(out, image)
		}
	}
	// Um nome em uso segura os outros nomes do mesmo conteúdo.
	for i, image := range out {
		out[i].InUse = held[image.Digest]
	}
	return out, nil
}

// readManifest soma em layers as partes da imagem e devolve o digest dela.
func (k *Kubernetes) readManifest(ctx context.Context, repo, ref string, layers map[string]int64) (string, error) {
	var m manifest
	header, err := k.registryGet(ctx, "/v2/"+repo+"/manifests/"+ref, &m)
	if err != nil {
		return "", err
	}
	digest := header.Get("Docker-Content-Digest")
	if !ValidDigest(digest) {
		return "", errors.New("o registry não disse o digest de " + repo + ":" + ref)
	}
	if m.Config != nil {
		layers[m.Config.Digest] = m.Config.Size
	}
	for _, l := range m.Layers {
		layers[l.Digest] = l.Size
	}
	for _, child := range m.Manifests { // um índice, com uma imagem por arquitetura
		if !ValidDigest(child.Digest) {
			continue
		}
		if _, err := k.readManifest(ctx, repo, child.Digest, layers); err != nil && !errors.Is(err, ErrNotFound) {
			return "", err
		}
	}
	return digest, nil
}
