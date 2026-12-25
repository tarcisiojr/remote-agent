package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// manifestLimit é o tamanho que o próprio registry aceita num manifesto.
	manifestLimit = 4 << 20
	// registryStop é quanto se espera o registry parar, e registryStart, ele recuperar o
	// disco e responder.
	registryStop  = 2 * time.Minute
	registryStart = 20 * time.Minute
	registryName  = "registry"
)

const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json"

// registryCall faz um pedido ao registry do cluster. Quem chama fecha o corpo.
func (k *Kubernetes) registryCall(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+k.cfg.RegistryIP+registryPort(k.cfg.Registry)+path, nil)
	if err != nil {
		return nil, err
	}
	// Sem o tipo certo no Accept, o registry responde 404 e a imagem ficaria.
	req.Header.Set("Accept", manifestTypes)
	return (&http.Client{Timeout: 15 * time.Second}).Do(req)
}

// registryGet lê um JSON do registry. ErrNotFound se ele não existe.
func (k *Kubernetes) registryGet(ctx context.Context, path string, out any) (http.Header, error) {
	resp, err := k.registryCall(ctx, http.MethodGet, path)
	if err != nil {
		return nil, fmt.Errorf("consultando o registry: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s no registry", ErrNotFound, path)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("consultando o registry: %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, manifestLimit)).Decode(out); err != nil {
		return nil, fmt.Errorf("lendo a resposta do registry: %w", err)
	}
	return resp.Header, nil
}

// registryNames lê uma lista do registry, de repositórios ou de tags, com as páginas
// seguintes. Um repositório que ficou vazio não tem nenhuma tag, ou responde 404.
func (k *Kubernetes) registryNames(ctx context.Context, path string) ([]string, error) {
	var out []string
	for path != "" {
		var page struct{ Repositories, Tags []string }
		header, err := k.registryGet(ctx, path, &page)
		if errors.Is(err, ErrNotFound) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out = append(append(out, page.Repositories...), page.Tags...)
		next, _, _ := strings.Cut(strings.TrimPrefix(header.Get("Link"), "<"), ">")
		if next == path || !strings.HasPrefix(next, "/v2/") { // o endereço é sempre o do registry
			break
		}
		path = next
	}
	return out, nil
}

// sameContent diz se uma sandbox usa, por outro nome do mesmo repositório, o conteúdo que
// vai ser apagado. Só as de antes de as imagens serem usadas por digest usam o nome.
func (k *Kubernetes) sameContent(ctx context.Context, sets json.RawMessage, repo, digest string) (bool, error) {
	names := regexp.MustCompile(`"` + regexp.QuoteMeta(k.ImageName(repo)) + `:([A-Za-z0-9_.-]+)"`)
	for _, match := range names.FindAllSubmatch(sets, -1) {
		other, err := k.registryDigest(ctx, repo, string(match[1]))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return false, err
		}
		if err == nil && other == digest {
			return true, nil
		}
	}
	return false, nil
}

var _ RegistryCompactor = (*Kubernetes)(nil)

// OnRegistry: tudo que é construído fica no registry do cluster.
func (k *Kubernetes) OnRegistry() bool { return k.CanBuild() }

// CanCompact: o chart precisa ter dado à plataforma a permissão de parar o registry.
func (k *Kubernetes) CanCompact() bool { return k.CanBuild() && k.cfg.RegistryNamespace != "" }

// CompactRegistry leva o Deployment do registry a zero e de volta a um. A coleta de lixo
// roda no initContainer do pod novo, que espera o anterior largar o volume.
func (k *Kubernetes) CompactRegistry(ctx context.Context, stopping func() error) error {
	if !k.CanCompact() {
		return ErrDockerUnavailable
	}
	if !k.registry.TryLock() {
		return ErrRegistryBusy
	}
	defer k.registry.Unlock()
	if err := stopping(); err != nil {
		return err
	}
	stop, cancel := context.WithTimeout(ctx, registryStop)
	defer cancel()
	err := k.scaleRegistry(stop, 0)
	if err == nil {
		err = k.waitFor(stop, "o registry parar", func() (bool, error) {
			_, running, err := k.registryScale(stop)
			if err != nil || running > 0 {
				return false, err
			}
			return !k.registryAnswers(stop) && stop.Err() == nil, nil
		})
	}
	// Ele volta mesmo se a parada falhou ou se o control plane está desligando.
	start, done := context.WithTimeout(context.WithoutCancel(ctx), registryStart)
	defer done()
	return errors.Join(err, k.StartRegistry(start))
}

// StartRegistry liga o registry, se ele está parado, e espera ele responder.
func (k *Kubernetes) StartRegistry(ctx context.Context) error {
	if k.CanCompact() {
		wanted, _, err := k.registryScale(ctx)
		if err == nil && wanted == 0 {
			err = k.scaleRegistry(ctx, 1)
		}
		if err != nil {
			return err
		}
	}
	return k.waitFor(ctx, "o registry responder", func() (bool, error) { return k.registryAnswers(ctx), nil })
}

func (k *Kubernetes) registryAnswers(ctx context.Context) bool {
	resp, err := k.registryCall(ctx, http.MethodGet, "/v2/")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (k *Kubernetes) scalePath() string {
	return "/apis/apps/v1/namespaces/" + url.PathEscape(k.cfg.RegistryNamespace) + "/deployments/" + registryName + "/scale"
}

// registryScale são as réplicas pedidas e as que existem. Um pod que está saindo já não conta,
// mas ainda responde por um instante: quem espera a parada confere também com registryAnswers.
// Senão, tomaria a resposta dele pela do pod novo e veria no disco o que ainda não foi coletado.
func (k *Kubernetes) registryScale(ctx context.Context) (wanted, running int, err error) {
	var scale struct{ Spec, Status struct{ Replicas int } }
	err = k.do(ctx, http.MethodGet, k.scalePath(), nil, &scale)
	return scale.Spec.Replicas, scale.Status.Replicas, err
}

func (k *Kubernetes) scaleRegistry(ctx context.Context, replicas int) error {
	return k.do(ctx, http.MethodPatch, k.scalePath(), object{"spec": object{"replicas": replicas}}, nil)
}

// HasLayer pergunta pelo próprio conteúdo: o registro de que ele fez parte da imagem
// continua depois da coleta de lixo.
func (k *Kubernetes) HasLayer(ctx context.Context, image, layer string) (bool, error) {
	path, ours := strings.CutPrefix(image, k.cfg.Registry+"/")
	repo, _, _ := strings.Cut(path, ":")
	if !ours || !ValidDigest(layer) {
		return false, fmt.Errorf("%w: %s", ErrNotFound, image)
	}
	resp, err := k.registryCall(ctx, http.MethodHead, "/v2/"+repo+"/blobs/"+layer)
	if err != nil {
		return false, fmt.Errorf("consultando o registry: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return false, fmt.Errorf("consultando o registry: %d", resp.StatusCode)
	}
	return resp.StatusCode == http.StatusOK, nil
}
