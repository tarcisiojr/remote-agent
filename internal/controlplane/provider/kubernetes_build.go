package provider

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"remote-agents/internal/ids"
)

// Códigos de saída do script de build, para dizer à pessoa o que deu errado.
const (
	buildExitCheck = 42     // a imagem não parte da base da plataforma
	buildExitPush  = 43     // o registry recusou a imagem
	buildScratch   = "30Gi" // o disco do dockerd do build
	// buildDisk soma ao disco o que o dockerd grava fora dele. O cluster conta também os
	// volumes temporários no limite do pod, que é a soma dos contêineres, e despeja quem
	// passa.
	buildDisk   = "31Gi"
	builderName = "build"
)

// buildScript constrói a imagem no dockerd ao lado, confere e envia ao registry.
// O construtor clássico é o único que aceita --add-host: os passos RUN não têm
// DNS e só alcançam o proxy pelo nome gravado.
const buildScript = `set -eu
until docker version >/dev/null 2>&1 && test -e "$CLOSED"; do sleep 1; done
mkdir -p /tmp/ctx && printf '%s' "$DOCKERFILE" > /tmp/ctx/Dockerfile
DOCKER_BUILDKIT=0 docker build --rm --force-rm --memory="$MEMORY" $ADD_HOSTS $NO_CACHE \
  --build-arg HTTP_PROXY --build-arg HTTPS_PROXY --build-arg http_proxy="$HTTP_PROXY" --build-arg https_proxy="$HTTPS_PROXY" \
  --build-arg NO_PROXY --build-arg no_proxy="$NO_PROXY" --build-arg GOPROXY \
  -t "$TAG" /tmp/ctx
if [ -n "$CHECK" ]; then
  echo "Conferindo a imagem..."
  docker run --rm --network none --entrypoint sh "$TAG" -c "$CHECK" >/dev/null || exit ` + "42" + `
fi
echo "Enviando a imagem ao registry..."
docker push -q "$TAG" || exit ` + "43" + `
digest_of() { docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$1" | sed -n "s|^${1%:*}@||p" | head -n 1; }
digest_of "$TAG" > /dev/termination-log
if [ -n "$BASE" ] && docker image inspect "$BASE" >/dev/null 2>&1; then
  docker tag "$BASE" "$BASE_COPY" && docker push -q "$BASE_COPY" >/dev/null && digest_of "$BASE_COPY" >> /dev/termination-log || true
fi
`

// baseCopy é o nome da cópia da imagem base no registry do cluster, que muda com a
// imagem de origem.
func (k *Kubernetes) baseCopy(base string) string {
	if base == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(base))
	return k.ImageName("remote-agents/base:" + hex.EncodeToString(sum[:6]))
}

// CanBuild diz se esta instalação tem o necessário: microVM, o dockerd e um
// registry de onde os nós baixam as imagens.
func (k *Kubernetes) CanBuild() bool {
	return k.cfg.Registry != "" && k.cfg.RegistryIP != "" && k.cfg.DockerImage != "" && k.cfg.RuntimeClass != ""
}

// ImageRef leva o nome, para o nó saber de onde baixar, e o digest, que é o que vale.
func (k *Kubernetes) ImageRef(image, digest string) string { return image + "@" + digest }

// ResolveImage pergunta ao registry do cluster. As imagens de outros registries não
// foram construídas aqui, e o control plane não os alcança.
func (k *Kubernetes) ResolveImage(ctx context.Context, image string) (string, error) {
	image, digest, exact := strings.Cut(image, "@")
	path, ours := strings.CutPrefix(image, k.cfg.Registry+"/")
	if !ours || k.cfg.RegistryIP == "" {
		return "", fmt.Errorf("%w: %s", ErrNotFound, image)
	}
	repo, ref, _ := strings.Cut(path, ":")
	if exact {
		ref = digest
	}
	return k.registryDigest(ctx, repo, ref)
}

// ImageName põe a imagem no registry do cluster: é de lá que os nós a baixam.
func (k *Kubernetes) ImageName(name string) string {
	return k.cfg.Registry + "/" + name
}

// BuildImage constrói num pod descartável, numa microVM, com o mesmo dockerd das
// sandboxes. O contêiner que roda o build não tem privilégio nenhum.
func (k *Kubernetes) BuildImage(ctx context.Context, req BuildRequest, log io.Writer) (Built, error) {
	if !k.CanBuild() {
		return Built{}, ErrDockerUnavailable
	}
	k.registry.RLock() // espera, se o registry está parado para recuperar o disco
	defer k.registry.RUnlock()
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return Built{}, err
	}
	name := "ra-build-" + ids.Hex(5)
	if err := k.do(ctx, http.MethodPost, k.core("pods", ""), k.buildPod(name, req, aliases), nil); err != nil {
		return Built{}, err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.core("pods", name), nil, nil) }()
	if err := k.waitBuilder(ctx, name, false); err != nil {
		return Built{}, err
	}
	if err := k.followLog(ctx, name, log); err != nil {
		return Built{}, err
	}
	code, message, err := k.builderExit(ctx, name)
	if err != nil {
		return Built{}, err
	}
	if err := buildError(code); err != nil {
		return Built{}, err
	}
	return k.built(ctx, req, message)
}

// built lê os digests que o contêiner do build deixou e confere o da imagem com o
// registry: os passos do Dockerfile não alcançam nenhum dos dois.
func (k *Kubernetes) built(ctx context.Context, req BuildRequest, message string) (Built, error) {
	said := strings.Fields(message)
	if len(said) == 0 || !ValidDigest(said[0]) {
		return Built{}, errors.New("o build terminou sem dizer o digest da imagem")
	}
	stored, err := k.ResolveImage(ctx, req.Tag)
	if err != nil {
		return Built{}, fmt.Errorf("conferindo o digest da imagem: %w", err)
	}
	if stored != said[0] {
		return Built{}, errors.New("a imagem no registry não é a que o build enviou")
	}
	out := Built{Digest: said[0]}
	if len(said) > 1 && ValidDigest(said[1]) && req.Base != "" {
		out.Base, out.BaseDigest = k.baseCopy(req.Base), said[1]
	}
	return out, nil
}

// buildCheck é o que confere a imagem; a de um agente não roda sozinha.
func buildCheck(req BuildRequest) string {
	if req.Volume {
		return ""
	}
	return checkScript
}

// noCacheFlag é a opção do docker build para refazer todos os passos.
func noCacheFlag(req BuildRequest) string {
	if req.NoCache {
		return "--no-cache"
	}
	return ""
}

func buildError(code int) error {
	switch code {
	case 0:
		return nil
	case buildExitCheck:
		return errors.New("a imagem final precisa partir da imagem base da plataforma (FROM)")
	case buildExitPush:
		return errors.New("o registry do cluster recusou a imagem")
	}
	return fmt.Errorf("o build terminou com o código %d", code)
}

// buildPod monta o pod: o dockerd privilegiado (só dentro da microVM, como na
// sandbox) e o contêiner sem privilégio que fala com ele pelo soquete.
func (k *Kubernetes) buildPod(name string, req BuildRequest, aliases []object) object {
	aliases = append(aliases, object{"ip": k.cfg.RegistryIP, "hostnames": []string{registryHost(k.cfg.Registry)}})
	addHosts := make([]string, 0, len(aliases))
	for _, a := range aliases {
		for _, h := range a["hostnames"].([]string) {
			addHosts = append(addHosts, "--add-host="+h+":"+a["ip"].(string))
		}
	}
	noProxy := strings.Trim(req.NoProxy+","+registryHost(k.cfg.Registry), ",")
	socket := object{"name": "docker-socket", "mountPath": dockerSocketDir}
	memory := fmt.Sprintf("%dMi", req.MemoryMB)
	builder := object{
		"name": builderName, "image": k.cfg.DockerImage, "imagePullPolicy": "IfNotPresent",
		"command": []string{"sh", "-c", buildScript},
		"env": []object{
			{"name": "DOCKER_HOST", "value": "unix://" + dockerSocketDir + "/docker.sock"},
			{"name": "HOME", "value": "/tmp"},
			{"name": "DOCKERFILE", "value": req.Dockerfile},
			{"name": "TAG", "value": req.Tag},
			{"name": "CHECK", "value": buildCheck(req)},
			{"name": "BASE", "value": req.Base},
			{"name": "BASE_COPY", "value": k.baseCopy(req.Base)},
			// Aviso do dockerd de que os passos RUN já não alcançam o registry.
			{"name": "CLOSED", "value": dockerSocketDir + "/registry-closed"},
			{"name": "MEMORY", "value": fmt.Sprintf("%dm", req.MemoryMB)},
			{"name": "ADD_HOSTS", "value": strings.Join(addHosts, " ")},
			{"name": "NO_CACHE", "value": noCacheFlag(req)},
			{"name": "HTTP_PROXY", "value": req.Proxy},
			{"name": "HTTPS_PROXY", "value": req.Proxy},
			{"name": "NO_PROXY", "value": noProxy},
			{"name": "GOPROXY", "value": req.GoProxy},
		},
		"volumeMounts": []object{socket},
		"resources": object{
			"requests": object{"cpu": "100m", "memory": "64Mi"},
			"limits":   object{"cpu": "1", "memory": "256Mi"},
		},
	}
	pod := k.podSpec(builder, []object{
		{"name": "docker-socket", "emptyDir": object{"medium": "Memory", "sizeLimit": "1Mi"}},
		{"name": dockerDisk, "emptyDir": object{"sizeLimit": buildScratch}},
	})
	// O dockerd do pod de build envia direto ao registry, sem TLS: o endereço
	// só existe dentro do cluster e só os pods de build o alcançam.
	pod["containers"] = append(pod["containers"].([]object), object{
		"name": "dockerd", "image": k.cfg.DockerImage, "imagePullPolicy": "IfNotPresent",
		"env": []object{
			{"name": "HTTPS_PROXY", "value": req.Proxy}, {"name": "HTTP_PROXY", "value": req.Proxy},
			{"name": "NO_PROXY", "value": noProxy}, {"name": "INSECURE_REGISTRY", "value": k.cfg.Registry},
		},
		"securityContext": object{"privileged": true, "runAsNonRoot": false, "runAsUser": 0, "runAsGroup": 0},
		"volumeMounts":    []object{socket, {"name": dockerDisk, "mountPath": "/disk"}},
		"resources": object{
			// Sem o pedido, o cluster reservaria o limite inteiro no nó.
			"requests": object{"cpu": "250m", "memory": k.memoryRequest(req.MemoryMB), "ephemeral-storage": dockerScratch},
			"limits":   object{"cpu": "2", "memory": memory, "ephemeral-storage": buildDisk},
		},
	})
	pod["restartPolicy"] = "Never"
	pod["hostAliases"] = aliases
	pod["dnsPolicy"] = "None"
	pod["dnsConfig"] = object{"nameservers": []string{"127.0.0.1"}}
	return object{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": object{"name": name, "labels": map[string]string{labelPrefix + "build": "true"}}, "spec": pod,
	}
}

// registryHost tira a porta: é o nome que vai no /etc/hosts do pod.
func registryHost(registry string) string {
	host, _, _ := strings.Cut(registry, ":")
	return host
}

// buildExit é como o contêiner de build terminou; Message é o que ele deixou em
// /dev/termination-log.
type buildExit struct {
	ExitCode int
	Message  string
}

type buildPodStatus struct {
	Status struct {
		Phase             string
		ContainerStatuses []struct {
			Name  string
			State struct {
				Waiting    *struct{ Reason, Message string }
				Running    *struct{}
				Terminated *buildExit
			}
		}
	}
}

// builderState devolve o estado do contêiner de build, se ele já aparece.
func (k *Kubernetes) builderState(ctx context.Context, name string) (started bool, exit *buildExit, err error) {
	var p buildPodStatus
	if err := k.do(ctx, http.MethodGet, k.core("pods", name), nil, &p); err != nil {
		return false, nil, err
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.Name != builderName {
			continue
		}
		if w := c.State.Waiting; w != nil && (strings.Contains(w.Reason, "ImagePull") || w.Reason == "CreateContainerConfigError") {
			return false, nil, fmt.Errorf("o pod de build não iniciou: %s %s", w.Reason, w.Message)
		}
		if t := c.State.Terminated; t != nil {
			return true, t, nil
		}
		started = c.State.Running != nil
	}
	// Só depois: a fase vira Failed também quando o contêiner termina com um código, e é
	// ele que diz o motivo.
	if p.Status.Phase == "Failed" {
		return true, &buildExit{ExitCode: 1}, nil
	}
	return started, nil, nil
}

// waitBuilder espera o contêiner de build começar ou, com finished, terminar.
func (k *Kubernetes) waitBuilder(ctx context.Context, name string, finished bool) error {
	return k.waitFor(ctx, "o pod de build", func() (bool, error) {
		started, exit, err := k.builderState(ctx, name)
		if finished {
			return exit != nil, err
		}
		return started, err
	})
}

func (k *Kubernetes) builderExit(ctx context.Context, name string) (int, string, error) {
	if err := k.waitBuilder(ctx, name, true); err != nil {
		return 0, "", err
	}
	_, exit, err := k.builderState(ctx, name)
	if err != nil || exit == nil {
		return 0, "", errors.Join(err, errors.New("o build terminou sem código de saída"))
	}
	return exit.ExitCode, exit.Message, nil
}

// followLog repassa a saída do build enquanto ele roda.
func (k *Kubernetes) followLog(ctx context.Context, name string, log io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		k.cfg.URL+k.core("pods", name)+"/log?follow=true&container="+builderName, nil)
	if err != nil {
		return err
	}
	if k.cfg.TokenFile != "" {
		token, err := os.ReadFile(k.cfg.TokenFile)
		if err != nil {
			return fmt.Errorf("lendo o token do cluster: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	// Sem o limite de tempo do cliente: o build pode levar muitos minutos.
	client := *k.client
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("lendo a saída do build: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("lendo a saída do build: %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		if _, err := io.WriteString(log, scanner.Text()+"\n"); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// inUse diz se alguma sandbox, rodando ou suspensa, menciona a imagem (do blueprint
// ou de um agente): ao retomá-la, o nó pode precisar baixá-la de novo. As de antes
// de as imagens serem usadas por digest só têm o nome.
func inUse(sets json.RawMessage, image, digest string) bool {
	return bytes.Contains(sets, []byte(`"`+image+`"`)) || bytes.Contains(sets, []byte(`"`+image+`@`)) ||
		digest != "" && bytes.Contains(sets, []byte("@"+digest+`"`))
}

// registryDo pede algo sobre um manifesto; só a resposta importa, não o corpo.
func (k *Kubernetes) registryDo(ctx context.Context, method, repo, ref string) (*http.Response, error) {
	resp, err := k.registryCall(ctx, method, "/v2/"+repo+"/manifests/"+ref)
	if err == nil {
		resp.Body.Close()
	}
	return resp, err
}

func (k *Kubernetes) registryDigest(ctx context.Context, repo, ref string) (string, error) {
	resp, err := k.registryDo(ctx, http.MethodHead, repo, ref)
	if err != nil {
		return "", fmt.Errorf("consultando o registry: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("%w: %s:%s no registry", ErrNotFound, repo, ref)
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if resp.StatusCode >= 300 || !ValidDigest(digest) {
		return "", fmt.Errorf("consultando o registry: %d", resp.StatusCode)
	}
	return digest, nil
}

// RemoveImage tira a imagem do registry, com todos os nomes que o mesmo conteúdo tem no
// repositório: quem chama confere que ninguém usa nenhum. O espaço só volta na coleta
// de lixo do registry, que precisa dele parado.
func (k *Kubernetes) RemoveImage(ctx context.Context, tag string) error {
	path, ok := strings.CutPrefix(tag, k.cfg.Registry+"/")
	if !ok || k.cfg.RegistryIP == "" {
		return nil // não está no registry do cluster
	}
	k.registry.RLock()
	defer k.registry.RUnlock()
	var sets json.RawMessage
	if err := k.do(ctx, http.MethodGet, k.statefulSet(""), nil, &sets); err != nil {
		return err
	}
	if inUse(sets, tag, "") {
		return ErrInUse
	}
	repo, ref, _ := strings.Cut(path, ":")
	digest, err := k.registryDigest(ctx, repo, ref)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if inUse(sets, tag, digest) { // o mesmo conteúdo, com outro nome
		return ErrInUse
	}
	if same, err := k.sameContent(ctx, sets, repo, digest); err != nil || same {
		return cmp.Or(err, ErrInUse)
	}
	resp, err := k.registryDo(ctx, http.MethodDelete, repo, digest)
	if err != nil {
		return fmt.Errorf("apagando do registry: %w", err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("apagando do registry: %d", resp.StatusCode)
	}
	return nil
}

func registryPort(registry string) string {
	if _, port, ok := strings.Cut(registry, ":"); ok {
		return ":" + port
	}
	return ""
}

var _ ImageBuilder = (*Kubernetes)(nil)
