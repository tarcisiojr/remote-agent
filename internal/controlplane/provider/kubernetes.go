package provider

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"
	sandboxUID        = 1000  // usuário "dev" da imagem
	helperTimeoutSec  = 1800  // o prazo da maior cópia, a de um workspace salvo
	loginSize         = "1Gi" // só um arquivo pequeno; é o mínimo usual dos discos
	// O que se grava fora dos volumes (/tmp, registros) também ocupa o disco do
	// host: acima disso o cluster reinicia a sandbox.
	agentScratch  = "10Gi"
	dockerScratch = "1Gi"
	cloneTimeout  = 90 * time.Second
	snapshotLabel = labelPrefix + "snapshots"
)

// KubernetesConfig descreve onde e como criar as sandboxes.
type KubernetesConfig struct {
	URL       string // ex.: https://kubernetes.default.svc
	Namespace string
	// TokenFile é relido a cada chamada, porque o token do cluster é rotativo.
	TokenFile string
	// RuntimeClass isola o pod numa VM (ex.: "kata"). Vazio usa o padrão do cluster.
	RuntimeClass string
	StorageClass string
	// SnapshotClass copia volumes na hora, sem duplicar os dados; exige um disco
	// que restaure snapshots. Vazia, a cópia é feita arquivo a arquivo.
	SnapshotClass string
	// ImagePullSecret dá acesso a um registry privado; fica no mesmo namespace.
	ImagePullSecret string
	WorkspaceSize   string
	HomeSize        string
	// LoginAccessMode precisa ser ReadWriteMany para um usuário ter sandboxes em
	// nós diferentes, porque o login é o mesmo em todas.
	LoginAccessMode string
	// DockerImage é a imagem do dockerd das sandboxes com Docker. Vazia, ou sem
	// RuntimeClass, o recurso fica desligado.
	DockerImage string
	DockerSize  string
	// Registry é o nome (com porta) do registry do cluster, como os nós o
	// conhecem; RegistryIP, o endereço do serviço. Com os dois, mais o
	// DockerImage, a plataforma constrói as imagens dos blueprints.
	Registry   string
	RegistryIP string
	// RegistryNamespace é onde roda o Deployment do registry, se a plataforma pode
	// pará-lo para recuperar o disco. Vazio, não pode.
	RegistryNamespace string
	// Scan é como as imagens são verificadas; o volume da base é um PVC que a
	// instalação cria.
	Scan ScanConfig
	// Hosts são os nomes que a sandbox alcança (Relay e proxy de saída). Eles são
	// gravados no pod, que fica sem DNS: consultas serviriam para vazar dados.
	Hosts []string
	// StartTimeout limita a espera pelo pod pronto.
	StartTimeout time.Duration
}

// Kubernetes implementa Provider: cada sandbox é um StatefulSet de uma réplica,
// que vai a zero ao suspender. Os volumes são PVCs independentes dele.
type Kubernetes struct {
	cfg    KubernetesConfig
	client *http.Client
	poll   time.Duration
	// noRoom é quanto o editor espera por espaço no nó.
	noRoom time.Duration
	// lookup resolve um nome na rede do control plane.
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	// registry é de quem usa o registry; parar o registry o pede só para si.
	registry sync.RWMutex
}

var _ Provider = (*Kubernetes)(nil)

// NewKubernetes cria o provider. client define TLS e transporte.
func NewKubernetes(cfg KubernetesConfig, client *http.Client) *Kubernetes {
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	for field, value := range map[*string]string{&cfg.WorkspaceSize: "20Gi", &cfg.HomeSize: "5Gi", &cfg.LoginAccessMode: "ReadWriteOnce", &cfg.DockerSize: "20Gi"} {
		if *field == "" {
			*field = value
		}
	}
	if cfg.StartTimeout == 0 {
		cfg.StartTimeout = 3 * time.Minute
	}
	return &Kubernetes{cfg: cfg, client: client, poll: 500 * time.Millisecond, noRoom: webEditorNoRoom, lookup: net.DefaultResolver.LookupNetIP}
}

// NewKubernetesInCluster usa a service account do pod do control plane.
func NewKubernetesInCluster(cfg KubernetesConfig) (*Kubernetes, error) {
	ca, err := os.ReadFile(serviceAccountDir + "/ca.crt")
	if err != nil {
		return nil, fmt.Errorf("lendo a CA do cluster: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("a CA do cluster não tem certificados válidos")
	}
	if cfg.URL == "" {
		cfg.URL = "https://kubernetes.default.svc"
	}
	cfg.TokenFile = serviceAccountDir + "/token"
	return NewKubernetes(cfg, &http.Client{Transport: clusterTransport(pool), Timeout: 30 * time.Second}), nil
}

// clusterTransport confia só na CA do cluster e conecta como o transporte padrão, que é
// onde fica a guarda da vez quando há reserva.
func clusterTransport(ca *x509.CertPool) *http.Transport {
	return &http.Transport{
		DialContext:     http.DefaultTransport.(*http.Transport).DialContext,
		TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS12},
	}
}

var (
	errAlreadyExists = errors.New("já existe")
	errNoAddress     = errors.New("o nome não tem endereço")
)

type object = map[string]any

func (k *Kubernetes) core(resource, name string) string {
	return "/api/v1/namespaces/" + url.PathEscape(k.cfg.Namespace) + "/" + resource + suffix(name)
}

func (k *Kubernetes) statefulSet(name string) string {
	return "/apis/apps/v1/namespaces/" + url.PathEscape(k.cfg.Namespace) + "/statefulsets" + suffix(name)
}

func suffix(name string) string {
	if name == "" {
		return ""
	}
	return "/" + url.PathEscape(name)
}

func (k *Kubernetes) do(ctx context.Context, method, path string, body, out any) error {
	media := "application/json"
	if method == http.MethodPatch {
		media = "application/merge-patch+json"
	}
	return k.send(ctx, method, path, media, body, out)
}

func (k *Kubernetes) send(ctx context.Context, method, path, media string, body, out any) error {
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.cfg.URL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", media)
	if k.cfg.TokenFile != "" {
		token, err := os.ReadFile(k.cfg.TokenFile)
		if err != nil {
			return fmt.Errorf("lendo o token do cluster: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return fmt.Errorf("kubernetes %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var status struct{ Message, Reason string }
		_ = json.NewDecoder(resp.Body).Decode(&status)
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: %s", ErrNotFound, path)
		case status.Reason == "AlreadyExists":
			return fmt.Errorf("%w: %s", errAlreadyExists, path)
		}
		return fmt.Errorf("kubernetes %s %s: %d %s", method, path, resp.StatusCode, status.Message)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// waitFor repete check até ele terminar, falhar ou o contexto acabar.
func (k *Kubernetes) waitFor(ctx context.Context, what string, check func() (bool, error)) error {
	ticker := time.NewTicker(k.poll)
	defer ticker.Stop()
	for {
		done, err := check()
		if err != nil || done {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("esperando %s: %w", what, ctx.Err())
		case <-ticker.C:
		}
	}
}

// ensureClaim cria o PVC; se já existir, usa o que está lá.
func (k *Kubernetes) ensureClaim(ctx context.Context, name, size, mode string, labels map[string]string) error {
	return k.createClaim(ctx, name, size, mode, labels, nil)
}

// createClaim cria o PVC, vazio ou a partir de source.
func (k *Kubernetes) createClaim(ctx context.Context, name, size, mode string, labels map[string]string, source object) error {
	if k.cfg.SnapshotClass != "" {
		// Só os volumes desta classe de disco aceitam a cópia instantânea.
		labels = maps.Clone(labels)
		if labels == nil {
			labels = map[string]string{}
		}
		labels[snapshotLabel] = k.cfg.SnapshotClass
	}
	spec := object{"accessModes": []string{mode}, "resources": object{"requests": object{"storage": size}}}
	if k.cfg.StorageClass != "" {
		spec["storageClassName"] = k.cfg.StorageClass
	}
	if source != nil {
		spec["dataSource"] = source
	}
	err := k.do(ctx, http.MethodPost, k.core("persistentvolumeclaims", ""), object{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": object{"name": name, "labels": labels}, "spec": spec,
	}, nil)
	if errors.Is(err, errAlreadyExists) {
		// O que está sendo removido ainda ocupa o nome, e sumiria debaixo da sandbox.
		if _, _, err = k.claim(ctx, name); errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: %s", ErrRemoving, name)
		}
	}
	return err
}

// claim lê o tamanho de um volume, porque a cópia precisa caber no destino, e se
// ele aceita a cópia instantânea. ErrRemoving é o que só espera quem o usa parar.
func (k *Kubernetes) claim(ctx context.Context, name string) (size string, snapshots bool, err error) {
	var claim struct {
		Metadata struct {
			Labels            map[string]string
			DeletionTimestamp string
		}
		Spec struct {
			Resources struct{ Requests struct{ Storage string } }
		}
	}
	err = k.do(ctx, http.MethodGet, k.core("persistentvolumeclaims", name), nil, &claim)
	if err == nil && claim.Metadata.DeletionTimestamp != "" {
		err = fmt.Errorf("%w: %s", ErrRemoving, name)
	}
	snapshots = k.cfg.SnapshotClass != "" && claim.Metadata.Labels[snapshotLabel] == k.cfg.SnapshotClass
	return claim.Spec.Resources.Requests.Storage, snapshots, err
}

// podSpec é a base endurecida (perfil "restricted") de todo pod da plataforma.
func (k *Kubernetes) podSpec(container object, volumes []object) object {
	container["securityContext"] = object{
		"allowPrivilegeEscalation": false,
		"capabilities":             object{"drop": []string{"ALL"}},
	}
	spec := object{
		"containers": []object{container}, "volumes": volumes,
		"automountServiceAccountToken": false,
		"enableServiceLinks":           false,
		"securityContext": object{
			"runAsNonRoot": true, "runAsUser": sandboxUID, "runAsGroup": sandboxUID, "fsGroup": sandboxUID,
			"fsGroupChangePolicy": "OnRootMismatch",
			"seccompProfile":      object{"type": "RuntimeDefault"},
		},
	}
	if k.cfg.ImagePullSecret != "" {
		spec["imagePullSecrets"] = []object{{"name": k.cfg.ImagePullSecret}}
	}
	if k.cfg.RuntimeClass != "" {
		spec["runtimeClassName"] = k.cfg.RuntimeClass
	}
	return spec
}

// addImages monta cada imagem só para leitura (volume de imagem).
func addImages(pod object, images []imageMount) {
	agent := pod["containers"].([]object)[0]
	for _, m := range images {
		pod["volumes"] = append(pod["volumes"].([]object), object{"name": m.name, "image": object{"reference": m.image, "pullPolicy": "IfNotPresent"}})
		agent["volumeMounts"] = append(agent["volumeMounts"].([]object), object{"name": m.name, "mountPath": m.path, "readOnly": true})
	}
}

func claimVolume(name, claim string) object {
	return object{"name": name, "persistentVolumeClaim": object{"claimName": claim}}
}

// hostAliases resolve os nomes de que a sandbox precisa, na hora de iniciá-la.
func (k *Kubernetes) hostAliases(ctx context.Context) ([]object, error) {
	aliases := []object{}
	for _, host := range k.cfg.Hosts {
		addrs, err := k.lookup(ctx, "ip4", host)
		if err != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("resolvendo %s para a sandbox: %w", host, cmp.Or(err, errNoAddress))
		}
		aliases = append(aliases, object{"ip": addrs[0].Unmap().String(), "hostnames": []string{host}})
	}
	return aliases, nil
}

// memoryRequest é o que o cluster reserva. A microVM ocupa aos poucos toda a
// memória que recebeu e não a devolve: prometer menos que o limite deixaria uma
// sandbox derrubar as outras do mesmo nó.
func (k *Kubernetes) memoryRequest(limitMB int) string {
	if k.cfg.RuntimeClass == "" {
		limitMB /= 2
	}
	return fmt.Sprintf("%dMi", limitMB)
}

func (k *Kubernetes) sandbox(ref string, spec Spec, labels map[string]string, aliases []object) object {
	cpu, memory, request := k.share(spec.size())
	pod := k.podSpec(object{
		"name": "agentd", "image": spec.Image, "imagePullPolicy": "IfNotPresent",
		"envFrom": []object{{"secretRef": object{"name": ref}}},
		"volumeMounts": []object{
			{"name": "workspace", "mountPath": spec.WorkspaceMount},
			{"name": "home", "mountPath": spec.HomeMount},
		},
		"resources": object{
			"requests": object{"cpu": "250m", "memory": request},
			"limits":   object{"cpu": cpu, "memory": memory, "ephemeral-storage": agentScratch},
		},
	}, []object{claimVolume("workspace", spec.WorkspaceVolume), claimVolume("home", spec.HomeVolume)})
	if spec.LoginVolume != "" {
		agent := pod["containers"].([]object)[0]
		agent["volumeMounts"] = append(agent["volumeMounts"].([]object), object{"name": "login", "mountPath": spec.LoginMount})
		pod["volumes"] = append(pod["volumes"].([]object), claimVolume("login", spec.LoginVolume))
	}
	addImages(pod, spec.imageMounts())
	pod["hostname"] = spec.SandboxID
	pod["hostAliases"] = aliases
	// Nada escuta ali: a consulta falha na hora, em vez de esperar o bloqueio.
	pod["dnsPolicy"] = "None"
	pod["dnsConfig"] = object{"nameservers": []string{"127.0.0.1"}}
	pod["terminationGracePeriodSeconds"] = stopTimeoutSec
	// O processo "pause" vira o PID 1 e recolhe os processos órfãos do agente.
	pod["shareProcessNamespace"] = true
	selector := map[string]string{labelPrefix + "sandbox": spec.SandboxID}
	set := object{
		"replicas": 1, "serviceName": ref, "selector": object{"matchLabels": selector},
		"template": object{"metadata": object{"labels": labels}, "spec": pod},
	}
	if spec.Docker {
		k.addDocker(set, pod, spec)
	}
	return object{
		"apiVersion": "apps/v1", "kind": "StatefulSet",
		"metadata": object{"name": ref, "labels": labels}, "spec": set,
	}
}

const (
	dockerSocketDir = "/run/docker"
	dockerDisk      = "docker"
)

// diskMB é o tamanho de cada disco da sandbox: com Docker são dois.
func diskMB(spec Spec) int {
	if spec.Docker {
		return spec.DiskGB * 512
	}
	return spec.DiskGB * 1024
}

func diskSize(spec Spec) string { return fmt.Sprintf("%dMi", diskMB(spec)) }

// addDocker põe um dockerd ao lado do agente, na mesma microVM. Ele é
// privilegiado, mas só dentro dela: o kernel é o da VM e nenhum dispositivo do
// host é repassado. A política de admissão do chart recusa este pod fora da
// RuntimeClass da plataforma. O agente continua sem root, só com o soquete.
func (k *Kubernetes) addDocker(set, pod object, spec Spec) {
	agent := pod["containers"].([]object)[0]
	socket := object{"name": "docker-socket", "mountPath": dockerSocketDir}
	agent["volumeMounts"] = append(agent["volumeMounts"].([]object), socket)
	agent["env"] = []object{{"name": "DOCKER_HOST", "value": "unix://" + dockerSocketDir + "/docker.sock"}}
	cpu, memory, request := k.share(Size{MemoryMB: spec.MemoryMB, CPUs: spec.CPUs, Docker: true})

	// Só o proxy: as credenciais da sandbox não vão para o dockerd.
	env := []object{}
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"} {
		if v := spec.Env[name]; v != "" {
			env = append(env, object{"name": name, "value": v})
		}
	}
	size := k.cfg.DockerSize
	if spec.DiskGB > 0 {
		size = diskSize(spec)
		env = append(env, object{"name": "MAX_DISK_MB", "value": fmt.Sprint(diskMB(spec))})
	}
	pod["containers"] = []object{agent, {
		"name": "dockerd", "image": k.cfg.DockerImage, "imagePullPolicy": "IfNotPresent", "env": env,
		"securityContext": object{"privileged": true, "runAsNonRoot": false, "runAsUser": 0, "runAsGroup": 0},
		"volumeMounts": []object{
			socket,
			{"name": dockerDisk, "mountPath": "/disk"},
			// No mesmo caminho do agente, para "docker run -v $PWD:..." funcionar.
			{"name": "workspace", "mountPath": spec.WorkspaceMount},
		},
		"readinessProbe": object{
			"exec":          object{"command": []string{"docker", "-H", "unix://" + dockerSocketDir + "/docker.sock", "version"}},
			"periodSeconds": 2, "timeoutSeconds": 5, "failureThreshold": 60,
		},
		"resources": object{
			"requests": object{"cpu": "250m", "memory": request},
			"limits":   object{"cpu": cpu, "memory": memory, "ephemeral-storage": dockerScratch},
		},
	}}
	// Em memória, o soquete existe só dentro da microVM; num volume comum ele
	// passaria pelo host e não funcionaria entre os containers.
	pod["volumes"] = append(pod["volumes"].([]object), object{"name": "docker-socket", "emptyDir": object{"medium": "Memory", "sizeLimit": "1Mi"}})

	// O disco sobrevive à suspensão e é apagado junto com a sandbox.
	claim := object{"accessModes": []string{"ReadWriteOnce"}, "resources": object{"requests": object{"storage": size}}}
	if k.cfg.StorageClass != "" {
		claim["storageClassName"] = k.cfg.StorageClass
	}
	set["volumeClaimTemplates"] = []object{{"metadata": object{"name": dockerDisk}, "spec": claim}}
	set["persistentVolumeClaimRetentionPolicy"] = object{"whenDeleted": "Delete", "whenScaled": "Retain"}
}

// Create cria os volumes (copiando o template, se houver) e sobe a sandbox.
func (k *Kubernetes) Create(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker && (k.cfg.DockerImage == "" || k.cfg.RuntimeClass == "") {
		return "", ErrDockerUnavailable
	}
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return "", err
	}
	labels := sandboxLabels(spec)
	size := k.cfg.WorkspaceSize
	if spec.DiskGB > 0 {
		size = diskSize(spec)
	}
	if spec.TemplateVolume != "" {
		if err := k.copyVolume(ctx, spec.HelperImage, spec.TemplateVolume, spec.WorkspaceVolume, size, labels, ""); err != nil {
			return "", fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	} else if err := k.ensureClaim(ctx, spec.WorkspaceVolume, size, "ReadWriteOnce", labels); err != nil {
		return "", err
	}
	return k.run(ctx, spec, aliases)
}

// Recreate refaz o StatefulSet e o Secret sobre o workspace que já existe. O
// Secret pode ter ficado, com os valores de antes: ele é trocado.
func (k *Kubernetes) Recreate(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker && (k.cfg.DockerImage == "" || k.cfg.RuntimeClass == "") {
		return "", ErrDockerUnavailable
	}
	if err := requireVolume(ctx, k, spec.WorkspaceVolume); err != nil {
		return "", err
	}
	ref, err := k.Find(ctx, spec.SandboxID)
	switch {
	case err == nil: // só os volumes dela sumiram
		if err := k.ensureHomes(ctx, spec); err != nil {
			return ref, err
		}
		return ref, k.Start(ctx, ref, spec.size())
	case !errors.Is(err, ErrNotFound):
		return "", err
	}
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return "", err
	}
	secret := k.core("secrets", containerName(spec.SandboxID))
	if err := k.do(ctx, http.MethodDelete, secret, nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}
	return k.run(ctx, spec, aliases)
}

// Find confere se o StatefulSet com o nome da sandbox é dela. O namespace já
// separa as instalações.
func (k *Kubernetes) Find(ctx context.Context, sandboxID string) (string, error) {
	ref := containerName(sandboxID)
	var set struct {
		Metadata struct{ Labels map[string]string }
	}
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return "", err
	}
	if set.Metadata.Labels[labelPrefix+"sandbox"] != sandboxID {
		return "", fmt.Errorf("%w: %s", ErrNameTaken, ref)
	}
	return ref, nil
}

// ensureHomes cria a home e o login, se faltarem.
func (k *Kubernetes) ensureHomes(ctx context.Context, spec Spec) error {
	if err := k.ensureClaim(ctx, spec.HomeVolume, k.cfg.HomeSize, "ReadWriteOnce", sandboxLabels(spec)); err != nil {
		return err
	}
	if spec.LoginVolume == "" {
		return nil
	}
	owner := map[string]string{labelPrefix + "owner": spec.OwnerID}
	return k.ensureClaim(ctx, spec.LoginVolume, loginSize, k.cfg.LoginAccessMode, owner)
}

// run cria a home e o login, se faltarem, e sobe a sandbox.
func (k *Kubernetes) run(ctx context.Context, spec Spec, aliases []object) (string, error) {
	ref, labels := containerName(spec.SandboxID), sandboxLabels(spec)
	if err := k.ensureHomes(ctx, spec); err != nil {
		return "", err
	}
	// As variáveis têm credenciais: ficam num Secret, não na definição do pod.
	err := k.do(ctx, http.MethodPost, k.core("secrets", ""), object{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": object{"name": ref, "labels": labels}, "stringData": spec.Env,
	}, nil)
	if err != nil {
		return "", err
	}
	if err := k.do(ctx, http.MethodPost, k.statefulSet(""), k.sandbox(ref, spec, labels, aliases), nil); err != nil {
		_ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.core("secrets", ref), nil, nil)
		return "", err
	}
	return ref, k.waitReady(ctx, ref)
}

type podStatus struct {
	Metadata struct{ DeletionTimestamp string }
	Status   struct {
		Phase             string
		Conditions        []struct{ Type, Reason, Message string }
		ContainerStatuses []struct {
			Ready bool
			State struct {
				Waiting    *struct{ Reason, Message string }
				Terminated *struct {
					ExitCode int
					Message  string
				}
			}
		}
	}
}

// fatalWait diz se a espera de um container não se resolve sozinha.
func fatalWait(reason string) bool {
	switch reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull", "CreateContainerConfigError", "CrashLoopBackOff":
		return true
	}
	return false
}

// waitReady espera o pod; erros que não se resolvem sozinhos falham na hora.
func (k *Kubernetes) waitReady(ctx context.Context, ref string) error {
	ctx, cancel := context.WithTimeout(ctx, k.cfg.StartTimeout)
	defer cancel()
	noRoom := ""
	err := k.waitFor(ctx, "a sandbox iniciar", func() (bool, error) {
		var pod podStatus
		err := k.do(ctx, http.MethodGet, k.core("pods", ref+"-0"), nil, &pod)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		noRoom = ""
		if pod.Metadata.DeletionTimestamp != "" {
			return false, nil // é o anterior, que ainda está saindo
		}
		for _, c := range pod.Status.Conditions {
			if c.Type == "PodScheduled" && c.Reason == "Unschedulable" {
				noRoom = c.Message
			}
		}
		ready := len(pod.Status.ContainerStatuses) > 0
		for _, c := range pod.Status.ContainerStatuses {
			ready = ready && c.Ready
			if w := c.State.Waiting; w != nil {
				if fatalWait(w.Reason) {
					return false, fmt.Errorf("a sandbox não iniciou: %s: %s", w.Reason, w.Message)
				}
			}
		}
		return ready, nil
	})
	if err != nil && noRoom != "" {
		return fmt.Errorf("o cluster não tem espaço para a sandbox (%s): %w", noRoom, err)
	}
	return err
}

func (k *Kubernetes) waitGone(ctx context.Context, pod string) error {
	return k.waitFor(ctx, "a sandbox parar", func() (bool, error) {
		err := k.do(ctx, http.MethodGet, k.core("pods", pod), nil, nil)
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		return false, err
	})
}

func (k *Kubernetes) patchSet(ctx context.Context, ref string, spec object) error {
	return k.do(ctx, http.MethodPatch, k.statefulSet(ref), object{"spec": spec}, nil)
}

// share é o que cada container recebe: com Docker, o agente e o dockerd ficam com
// metade cada um.
func (k *Kubernetes) share(size Size) (cpu, memory, request string) {
	cpu, mb := fmt.Sprint(size.CPUs), size.MemoryMB
	if size.Docker {
		cpu, mb = fmt.Sprintf("%dm", size.CPUs*500), mb/2
	}
	return cpu, fmt.Sprintf("%dMi", mb), k.memoryRequest(mb)
}

// resize muda os recursos da sandbox parada. O strategic merge junta os
// containers pelo nome; o merge patch trocaria a lista inteira.
func (k *Kubernetes) resize(ctx context.Context, ref string, size Size) error {
	cpu, memory, request := k.share(size)
	resources := object{"requests": object{"memory": request}, "limits": object{"cpu": cpu, "memory": memory}}
	containers := []object{{"name": "agentd", "resources": resources}}
	if size.Docker {
		containers = append(containers, object{"name": "dockerd", "resources": resources})
	}
	spec := object{"template": object{"spec": object{"containers": containers}}}
	return k.send(ctx, http.MethodPatch, k.statefulSet(ref), "application/strategic-merge-patch+json", object{"spec": spec}, nil)
}

func (k *Kubernetes) Start(ctx context.Context, ref string, size Size) error {
	if size != (Size{}) {
		if err := k.resize(ctx, ref, size); err != nil {
			return fmt.Errorf("mudando os recursos da sandbox: %w", err)
		}
	}
	// Os endereços podem ter mudado enquanto a sandbox estava suspensa.
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return err
	}
	template := object{"spec": object{"hostAliases": aliases}}
	if err := k.patchSet(ctx, ref, object{"replicas": 1, "template": template}); err != nil {
		return err
	}
	return k.waitReady(ctx, ref)
}

// Stop encerra o pod com SIGTERM e espera: o agentd usa esse tempo para salvar o WIP.
func (k *Kubernetes) Stop(ctx context.Context, ref string) error {
	if err := k.patchSet(ctx, ref, object{"replicas": 0}); err != nil {
		return err
	}
	return k.waitGone(ctx, ref+"-0")
}

// Delete remove o StatefulSet e o Secret; só volta quando o pod liberou os volumes.
func (k *Kubernetes) Delete(ctx context.Context, ref string) error {
	secretErr := k.do(ctx, http.MethodDelete, k.core("secrets", ref), nil, nil)
	if err := k.do(ctx, http.MethodDelete, k.statefulSet(ref), object{"propagationPolicy": "Background"}, nil); err != nil {
		return err
	}
	if secretErr != nil && !errors.Is(secretErr, ErrNotFound) {
		return secretErr
	}
	return k.waitGone(ctx, ref+"-0")
}

func (k *Kubernetes) DeleteVolume(ctx context.Context, name string) error {
	err := k.do(ctx, http.MethodDelete, k.core("persistentvolumeclaims", name), nil, nil)
	if k.cfg.SnapshotClass == "" {
		return err
	}
	// O snapshot de uma cópia que uma queda interrompeu: sem isto, ninguém o apagaria.
	left := k.do(ctx, http.MethodDelete, k.snapshots(copySnapshot(name)), nil, nil)
	if left != nil && !errors.Is(left, ErrNotFound) {
		return fmt.Errorf("apagando o snapshot da cópia: %w", left)
	}
	return err
}

// copySnapshot é o snapshot de onde nasce a cópia instantânea chamada volume.
func copySnapshot(volume string) string { return "ra-copy-" + volume }

// VolumeExists informa se o PVC existe.
func (k *Kubernetes) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, _, err := k.claim(ctx, name)
	return exists(err)
}

// Stopped olha o que foi pedido, e não os pods: o cluster repõe um que sumiu, e
// isso pode demorar.
func (k *Kubernetes) Stopped(ctx context.Context, ref string) (bool, error) {
	var set struct{ Spec struct{ Replicas *int } }
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return false, err
	}
	return set.Spec.Replicas != nil && *set.Spec.Replicas == 0, nil
}

func (k *Kubernetes) Running(ctx context.Context, ref string) (bool, error) {
	var set struct{ Status struct{ ReadyReplicas int } }
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return false, err
	}
	return set.Status.ReadyReplicas > 0, nil
}

// kubeCopyScript copia item a item: sem ser root, não dá para preservar os
// atributos da raiz do volume, que pertence ao cluster.
const kubeCopyScript = `cd /from && find . -mindepth 1 -maxdepth 1 ! -name lost+found -exec cp -a -t /to {} +`

// InstantCopy informa se copiar um volume não gasta tempo nem disco.
func (k *Kubernetes) InstantCopy() bool { return k.cfg.SnapshotClass != "" }

// CopyVolume copia from → to.
func (k *Kubernetes) CopyVolume(ctx context.Context, image, from, to string) error {
	return k.copyVolume(ctx, image, from, to, "", nil, "")
}

// SnapshotVolume verifica credenciais e copia from → to. Em caso de falha, o
// volume de destino é removido.
func (k *Kubernetes) SnapshotVolume(ctx context.Context, image, from, to string) error {
	err := k.copyVolume(ctx, image, from, to, "", map[string]string{labelPrefix + "template": "true"}, scanScript)
	if err != nil {
		_ = k.DeleteVolume(context.WithoutCancel(ctx), to)
	}
	return err
}

// VolumeSize é o tamanho do disco pedido para o volume.
func (k *Kubernetes) VolumeSize(ctx context.Context, _, name string) (int64, error) {
	size, _, err := k.claim(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return 0, fmt.Errorf("%w: %s", ErrVolumeMissing, name)
	}
	if err != nil {
		return 0, err
	}
	return quantity(size)
}

// quantity lê um tamanho do Kubernetes, como 10Gi.
func quantity(s string) (int64, error) {
	units := map[string]float64{"": 1, "k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40}
	number := strings.TrimRight(s, "kKMGTi")
	n, err := strconv.ParseFloat(number, 64)
	unit, ok := units[s[len(number):]]
	if err != nil || !ok {
		return 0, fmt.Errorf("tamanho de volume ilegível: %q", s)
	}
	return int64(n * unit), nil
}

// copyVolume copia from → to, com size (vazio, o da origem), depois que check
// aprova o conteúdo. Usa a cópia instantânea quando o disco aceita e, se ela
// falhar, copia os arquivos.
func (k *Kubernetes) copyVolume(ctx context.Context, image, from, to, size string, labels map[string]string, check string) error {
	fromSize, snapshots, err := k.claim(ctx, from)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %s", ErrVolumeMissing, from)
	}
	if err != nil {
		return err
	}
	if size == "" {
		size = fromSize
	}
	if snapshots && size == fromSize {
		code, err := k.cloneVolume(ctx, image, from, to, size, labels, check)
		if err == nil {
			return copyResult(code)
		}
		slog.WarnContext(ctx, "cópia instantânea falhou; copiando os arquivos", "origem", from, "erro", err)
		if err := k.dropClaim(ctx, to); err != nil {
			return err
		}
	}
	if err := k.ensureClaim(ctx, to, size, "ReadWriteOnce", labels); err != nil {
		return err
	}
	if check != "" {
		check += spaceScript(1, 0) // o destino é um disco só dele
	}
	code, err := k.runHelper(ctx, image, check+kubeCopyScript, from, to)
	if err != nil {
		return err
	}
	return copyResult(code)
}

func copyResult(code int) error {
	switch code {
	case 0:
		return nil
	case credentialsExit:
		return ErrCredentialsFound
	case noSpaceExit:
		return ErrNoSpace
	}
	return fmt.Errorf("cópia do volume terminou com código %d", code)
}

// cloneVolume cria to a partir de um snapshot de from: os dois dividem os mesmos
// blocos no disco, e só o que mudar depois ocupa espaço novo.
func (k *Kubernetes) cloneVolume(ctx context.Context, image, from, to, size string, labels map[string]string, check string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	snapshot := copySnapshot(to)
	err := k.do(ctx, http.MethodPost, k.snapshots(""), object{
		"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot", "metadata": object{"name": snapshot},
		"spec": object{"volumeSnapshotClassName": k.cfg.SnapshotClass, "source": object{"persistentVolumeClaimName": from}},
	}, nil)
	if err != nil && !errors.Is(err, errAlreadyExists) {
		return 0, err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.snapshots(snapshot), nil, nil) }()
	err = k.waitFor(ctx, "o snapshot do volume", func() (bool, error) {
		var s struct{ Status struct{ ReadyToUse bool } }
		err := k.do(ctx, http.MethodGet, k.snapshots(snapshot), nil, &s)
		return s.Status.ReadyToUse, err
	})
	if err != nil {
		return 0, err
	}
	source := object{"apiGroup": "snapshot.storage.k8s.io", "kind": "VolumeSnapshot", "name": snapshot}
	if err := k.createClaim(ctx, to, size, "ReadWriteOnce", labels, source); err != nil {
		return 0, err
	}
	// O disco só é criado quando um pod o usa. Aproveita para conferir a cópia.
	return k.runHelper(ctx, image, check+"true", to, "")
}

// dropClaim apaga um volume e espera ele sumir, para o nome poder ser usado.
func (k *Kubernetes) dropClaim(ctx context.Context, name string) error {
	if err := k.DeleteVolume(ctx, name); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return k.waitFor(ctx, "o volume ser removido", func() (bool, error) {
		_, _, err := k.claim(ctx, name)
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		if errors.Is(err, ErrRemoving) {
			err = nil
		}
		return false, err
	})
}

func (k *Kubernetes) snapshots(name string) string {
	return "/apis/snapshot.storage.k8s.io/v1/namespaces/" + url.PathEscape(k.cfg.Namespace) + "/volumesnapshots" + suffix(name)
}

// SavedLogins lê os logins do volume da pessoa. A resposta sai na mensagem de término do pod.
func (k *Kubernetes) SavedLogins(ctx context.Context, image, volume string) ([]protocol.SavedLogin, error) {
	ctx, cancel := context.WithTimeout(ctx, loginsTimeout)
	defer cancel()
	if found, err := k.VolumeExists(ctx, volume); err != nil || !found {
		return nil, err
	}
	code, out, err := k.runHelperOutput(ctx, image, loginsScript+" > /dev/termination-log", volume, "")
	if err != nil {
		return nil, err
	}
	return parseLogins(code, []byte(out))
}

// EraseLogin apaga um login do volume da pessoa.
func (k *Kubernetes) EraseLogin(ctx context.Context, image, volume string, login protocol.SavedLogin) error {
	ctx, cancel := context.WithTimeout(ctx, loginsTimeout)
	defer cancel()
	if found, err := k.VolumeExists(ctx, volume); err != nil || !found {
		return err
	}
	return erased(k.runHelper(ctx, image, eraseLoginScript(login), volume, volume))
}

// runHelper roda um script num pod temporário com os volumes em /from (somente
// leitura) e /to, se houver. Sem o rótulo de sandbox, a política de rede o deixa isolado.
func (k *Kubernetes) runHelper(ctx context.Context, image, script, from, to string) (int, error) {
	code, _, err := k.runHelperOutput(ctx, image, script, from, to)
	return code, err
}

// runHelperOutput é runHelper com o que o script escreveu em /dev/termination-log.
func (k *Kubernetes) runHelperOutput(ctx context.Context, image, script, from, to string) (int, string, error) {
	name := "ra-helper-" + ids.Hex(5)
	volumes, mounts := []object{claimVolume("from", from)}, []object{{"name": "from", "mountPath": "/from", "readOnly": true}}
	if to != "" {
		volumes, mounts = append(volumes, claimVolume("to", to)), append(mounts, object{"name": "to", "mountPath": "/to"})
	}
	pod := k.podSpec(object{
		"name": "helper", "image": image, "imagePullPolicy": "IfNotPresent",
		"command":      []string{"sh", "-c", script},
		"volumeMounts": mounts,
		"resources": object{
			"requests": object{"cpu": "100m", "memory": "64Mi"},
			"limits":   object{"cpu": "1", "memory": "512Mi"},
		},
	}, volumes)
	pod["restartPolicy"] = "Never"
	pod["activeDeadlineSeconds"] = helperTimeoutSec
	err := k.do(ctx, http.MethodPost, k.core("pods", ""), object{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": object{"name": name, "labels": map[string]string{labelPrefix + "helper": "copy-volume"}}, "spec": pod,
	}, nil)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.core("pods", name), nil, nil) }()

	code, message := 0, ""
	err = k.waitFor(ctx, "o pod auxiliar", func() (bool, error) {
		var p podStatus
		if err := k.do(ctx, http.MethodGet, k.core("pods", name), nil, &p); err != nil {
			return false, err
		}
		if cs := p.Status.ContainerStatuses; len(cs) > 0 && cs[0].State.Terminated != nil {
			message = cs[0].State.Terminated.Message
		}
		switch p.Status.Phase {
		case "Succeeded":
			return true, nil
		case "Failed":
			code = 1
			if cs := p.Status.ContainerStatuses; len(cs) > 0 && cs[0].State.Terminated != nil {
				code = cs[0].State.Terminated.ExitCode
			}
			return true, nil
		}
		return false, nil
	})
	return code, message, err
}
