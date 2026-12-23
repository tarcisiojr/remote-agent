package provider

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// BuildRequest é a imagem de um blueprint a construir.
type BuildRequest struct {
	Tag        string
	Dockerfile string
	// Network e Proxy são os mesmos das sandboxes: o build não alcança nada além.
	Network  string
	Proxy    string
	NoProxy  string
	GoProxy  string
	MemoryMB int
	// Volume diz que a imagem não é de sandbox, e sim montada numa (a de um
	// agente): não há o que rodar nela para conferir.
	Volume bool
	// NoCache refaz todos os passos: a instalação de um agente baixa o que
	// houver de novo, e um passo que falhou em silêncio não fica guardado.
	NoCache bool
	// Base é a imagem de que a construída parte. No Kubernetes, uma cópia dela vai
	// ao registry do cluster, para ser verificada como as outras; vazia, não vai.
	Base string
}

// Built é a imagem que saiu de um build.
type Built struct {
	// Digest identifica o conteúdo: é por ele, e nunca pelo nome, que ela é usada.
	Digest string
	// Base e BaseDigest são a cópia da imagem de partida, se o build a guardou.
	Base, BaseDigest string
}

// digestPattern é um digest como o Docker e o registry o escrevem.
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ValidDigest diz se o texto é um digest.
func ValidDigest(digest string) bool { return digestPattern.MatchString(digest) }

// A etapa intermediária do build de um agente leva InstallStageLabel, com o
// valor do argumento InstallStageArg (o Dockerfile declara os dois): o Docker
// local a guarda sem nome, e ela é apagada ao fim do build. O valor diz de qual
// instância ela é; sem uma, é InstallStageDefault.
const (
	InstallStageLabel   = labelPrefix + "install-stage"
	InstallStageArg     = "RA_INSTALL_STAGE"
	InstallStageDefault = "true"
)

func (d *Docker) installStage() string { return cmp.Or(d.Instance, InstallStageDefault) }

// ImageBuilder é implementado pelos providers que sabem construir imagens.
type ImageBuilder interface {
	// CanBuild diz se a instalação tem o que o build precisa.
	CanBuild() bool
	// ImageName é o nome completo com que a imagem é guardada e baixada.
	ImageName(name string) string
	// BuildImage constrói e confere a imagem, escrevendo o progresso em log. O
	// digest vem do próprio build: o nome pode apontar para outra logo depois.
	BuildImage(ctx context.Context, req BuildRequest, log io.Writer) (Built, error)
	// ResolveImage devolve o digest da imagem, dada pelo nome ou por ImageRef.
	// ErrNotFound se ela não está guardada nesta instalação.
	ResolveImage(ctx context.Context, image string) (string, error)
	// ImageRef é como uma sandbox usa o conteúdo exato de uma imagem construída.
	ImageRef(image, digest string) string
	// ListImages lista as imagens guardadas, com o que segura cada uma.
	ListImages(ctx context.Context) ([]StoredImage, error)
	// RemoveImage apaga a imagem; pode devolver ErrInUse se uma
	// sandbox ainda depende dela.
	RemoveImage(ctx context.Context, tag string) error
}

var _ ImageBuilder = (*Docker)(nil)

// checkScript confere se a imagem ainda serve de sandbox.
const checkScript = `test -x /usr/local/bin/agentd && command -v tmux && command -v git && test -d /home/dev && id -u dev`

// CanBuild: o Docker local sempre constrói.
func (d *Docker) CanBuild() bool { return true }

// ImageName: a imagem fica no próprio Docker, com o nome dado.
func (d *Docker) ImageName(name string) string { return name }

// ImageRef: no Docker local, o digest é o próprio ID da imagem.
func (d *Docker) ImageRef(_, digest string) string { return digest }

func (d *Docker) ResolveImage(ctx context.Context, image string) (string, error) {
	var found struct {
		ID string `json:"Id"`
	}
	if err := d.do(ctx, http.MethodGet, "/images/"+image+"/json", nil, &found); err != nil {
		return "", err
	}
	if !ValidDigest(found.ID) {
		return "", fmt.Errorf("o Docker não disse o digest da imagem %s", image)
	}
	return found.ID, nil
}

// BuildImage usa o construtor clássico da API do Docker, o único que aceita a
// rede das sandboxes (sem saída direta) durante o RUN.
func (d *Docker) BuildImage(ctx context.Context, req BuildRequest, log io.Writer) (Built, error) {
	if req.Volume {
		d.installs.start()
		digest, err := d.build(ctx, req, log)
		return Built{Digest: digest}, errors.Join(err, d.installs.finish(func() error { return d.pruneInstallStages(ctx) }))
	}
	digest, err := d.build(ctx, req, log)
	if err != nil {
		return Built{}, err
	}
	code, err := d.runHelper(ctx, digest, "", "", checkScript)
	if err != nil {
		return Built{}, fmt.Errorf("conferindo a imagem: %w", err)
	}
	if code != 0 {
		return Built{}, errors.New("a imagem final precisa partir da imagem base da plataforma (FROM)")
	}
	return Built{Digest: digest}, nil
}

// build pede a imagem ao Docker, espera ela ficar pronta e devolve o digest dela.
func (d *Docker) build(ctx context.Context, req BuildRequest, log io.Writer) (string, error) {
	buildCtx, err := dockerfileTar(req.Dockerfile)
	if err != nil {
		return "", err
	}
	buildArgs := map[string]string{
		"HTTP_PROXY": req.Proxy, "HTTPS_PROXY": req.Proxy, "http_proxy": req.Proxy, "https_proxy": req.Proxy,
		"NO_PROXY": req.NoProxy, "no_proxy": req.NoProxy,
		"GOPROXY": req.GoProxy, // só vale com "ARG GOPROXY" no Dockerfile
	}
	if req.Volume {
		buildArgs[InstallStageArg] = d.installStage()
	}
	args, err := json.Marshal(buildArgs)
	if err != nil {
		return "", err
	}
	labels, err := json.Marshal(d.labels(map[string]string{labelPrefix + "blueprint": "true"}))
	if err != nil {
		return "", err
	}
	query := url.Values{
		"t": {req.Tag}, "version": {"1"}, "networkmode": {req.Network}, "buildargs": {string(args)},
		"rm": {"1"}, "forcerm": {"1"}, "memory": {strconv.Itoa(req.MemoryMB << 20)},
		"labels": {string(labels)},
	}
	if req.NoCache {
		query.Set("nocache", "1")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base+"/build?"+query.Encode(), buildCtx)
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/x-tar")
	resp, err := d.client.Do(r)
	if err != nil {
		return "", fmt.Errorf("construindo a imagem: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var de dockerError
		_ = json.NewDecoder(resp.Body).Decode(&de)
		return "", fmt.Errorf("construindo a imagem: %d %s", resp.StatusCode, de.Message)
	}
	return copyBuildLog(resp.Body, log)
}

// installs conta as instalações de agentes em andamento. A limpeza alcança as
// etapas de todas, e apagar a de uma que ainda roda a derruba no meio: só a
// última a terminar limpa, e quem chega durante a limpeza espera por ela.
type installs struct {
	mu      sync.Mutex
	running int
}

func (i *installs) start() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.running++
}

func (i *installs) finish(clean func() error) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.running--; i.running > 0 {
		return nil
	}
	return clean()
}

// pruneAttempts e pruneRetryDelay limitam as novas tentativas da limpeza.
const (
	pruneAttempts   = 5
	pruneRetryDelay = 200 * time.Millisecond
)

// pruneInstallStages apaga as etapas intermediárias que os builds de agentes
// desta instância deixam sem nome; a imagem final e as de blueprint não têm o
// rótulo, e o valor dele poupa as de outro control plane no mesmo Docker.
//
// O Docker responde 404 quando outro build apaga uma imagem no meio da
// varredura: a imagem do agente está pronta, e basta varrer de novo. Ele só faz
// uma varredura por vez e responde 409 às outras, como a de outro control plane:
// se ela não acabar logo, a próxima instalação apaga o que ficou.
func (d *Docker) pruneInstallStages(ctx context.Context) error {
	filters := `{"dangling":["true"],"label":["` + InstallStageLabel + "=" + d.installStage() + `"]}`
	for attempt := 1; ; attempt++ {
		err := d.do(ctx, http.MethodPost, "/images/prune?filters="+url.QueryEscape(filters), nil, nil)
		if err == nil {
			return nil
		}
		busy := errors.Is(err, errConflict)
		if busy && attempt == pruneAttempts {
			return nil
		}
		if !busy && !errors.Is(err, ErrNotFound) || attempt == pruneAttempts {
			return fmt.Errorf("apagando a etapa intermediária: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pruneRetryDelay):
		}
	}
}

func (d *Docker) RemoveImage(ctx context.Context, tag string) error {
	return d.do(ctx, http.MethodDelete, "/images/"+tag, nil, nil)
}

func dockerfileTar(dockerfile string) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	err := tw.WriteHeader(&tar.Header{Name: "Dockerfile", Mode: 0o644, Size: int64(len(dockerfile)), ModTime: time.Unix(0, 0)})
	if err == nil {
		_, err = tw.Write([]byte(dockerfile))
	}
	return &buf, errors.Join(err, tw.Close())
}

// copyBuildLog repassa a saída do build e devolve o digest da imagem, que vem
// fora do texto dos passos; um passo que falha vem no fluxo.
func copyBuildLog(body io.Reader, log io.Writer) (string, error) {
	digest := ""
	dec := json.NewDecoder(body)
	for {
		var line struct {
			Stream string `json:"stream"`
			Status string `json:"status"`
			Error  string `json:"error"`
			Aux    struct {
				ID string `json:"ID"`
			} `json:"aux"`
		}
		err := dec.Decode(&line)
		if errors.Is(err, io.EOF) {
			if !ValidDigest(digest) {
				return "", errors.New("o build terminou sem dizer o digest da imagem")
			}
			return digest, nil
		}
		if err != nil {
			return "", fmt.Errorf("lendo a saída do build: %w", err)
		}
		if line.Error != "" {
			return "", errors.New(line.Error)
		}
		if line.Aux.ID != "" {
			digest = line.Aux.ID
		}
		if line.Status != "" {
			line.Stream = line.Status + "\n"
		}
		if _, err := io.WriteString(log, line.Stream); err != nil {
			return "", err
		}
	}
}
