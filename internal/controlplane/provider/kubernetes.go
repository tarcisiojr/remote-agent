package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"
	sandboxUID        = 1000 // usuário "dev" da imagem
	helperTimeoutSec  = 600
	loginSize         = "1Gi" // só um arquivo pequeno; é o mínimo usual dos discos
	// O que se grava fora dos volumes (/tmp, registros) também ocupa o disco do
	// host: acima disso o cluster reinicia a sandbox.
	agentScratch  = "10Gi"
	dockerScratch = "1Gi"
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
	// lookup resolve um nome na rede do control plane.
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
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
	return &Kubernetes{cfg: cfg, client: client, poll: 500 * time.Millisecond, lookup: net.DefaultResolver.LookupNetIP}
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
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	return NewKubernetes(cfg, &http.Client{Transport: tr, Timeout: 30 * time.Second}), nil
}

var errAlreadyExists = errors.New("já existe")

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
	req.Header.Set("Content-Type", "application/json")
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/merge-patch+json")
	}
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
	spec := object{"accessModes": []string{mode}, "resources": object{"requests": object{"storage": size}}}
	if k.cfg.StorageClass != "" {
		spec["storageClassName"] = k.cfg.StorageClass
	}
	err := k.do(ctx, http.MethodPost, k.core("persistentvolumeclaims", ""), object{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": object{"name": name, "labels": labels}, "spec": spec,
	}, nil)
	if errors.Is(err, errAlreadyExists) {
		return nil
	}
	return err
}

// claimSize é o tamanho pedido por um volume: a cópia precisa caber no destino.
func (k *Kubernetes) claimSize(ctx context.Context, name string) (string, error) {
	var claim struct {
		Spec struct {
			Resources struct{ Requests struct{ Storage string } }
		}
	}
	err := k.do(ctx, http.MethodGet, k.core("persistentvolumeclaims", name), nil, &claim)
	return claim.Spec.Resources.Requests.Storage, err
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

func claimVolume(name, claim string) object {
	return object{"name": name, "persistentVolumeClaim": object{"claimName": claim}}
}

// hostAliases resolve os nomes de que a sandbox precisa, na hora de iniciá-la.
func (k *Kubernetes) hostAliases(ctx context.Context) ([]object, error) {
	aliases := []object{}
	for _, host := range k.cfg.Hosts {
		addrs, err := k.lookup(ctx, "ip4", host)
		if err != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("resolvendo %s para a sandbox: %w", host, errors.Join(err, ErrNotFound))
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
	pod := k.podSpec(object{
		"name": "agentd", "image": spec.Image, "imagePullPolicy": "IfNotPresent",
		"envFrom": []object{{"secretRef": object{"name": ref}}},
		"volumeMounts": []object{
			{"name": "workspace", "mountPath": spec.WorkspaceMount},
			{"name": "home", "mountPath": spec.HomeMount},
			{"name": "login", "mountPath": spec.LoginMount},
		},
		"resources": object{
			"requests": object{"cpu": "250m", "memory": k.memoryRequest(spec.MemoryMB)},
			"limits":   object{"cpu": fmt.Sprint(spec.CPUs), "memory": fmt.Sprintf("%dMi", spec.MemoryMB), "ephemeral-storage": agentScratch},
		},
	}, []object{claimVolume("workspace", spec.WorkspaceVolume), claimVolume("home", spec.HomeVolume), claimVolume("login", spec.LoginVolume)})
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
	half := fmt.Sprintf("%dMi", spec.MemoryMB/2)
	request := k.memoryRequest(spec.MemoryMB / 2)
	halfCPU := fmt.Sprintf("%dm", spec.CPUs*500)
	agent["resources"].(object)["limits"].(object)["memory"] = half
	agent["resources"].(object)["limits"].(object)["cpu"] = halfCPU
	agent["resources"].(object)["requests"].(object)["memory"] = request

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
			"limits":   object{"cpu": halfCPU, "memory": half, "ephemeral-storage": dockerScratch},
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
	ref := "ra-" + spec.SandboxID
	labels := map[string]string{labelPrefix + "sandbox": spec.SandboxID, labelPrefix + "owner": spec.OwnerID}
	size := k.cfg.WorkspaceSize
	if spec.DiskGB > 0 {
		size = diskSize(spec)
	}
	if err := k.ensureClaim(ctx, spec.WorkspaceVolume, size, "ReadWriteOnce", labels); err != nil {
		return "", err
	}
	if spec.TemplateVolume != "" {
		if err := k.CopyVolume(ctx, spec.HelperImage, spec.TemplateVolume, spec.WorkspaceVolume); err != nil {
			return "", fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	}
	owner := map[string]string{labelPrefix + "owner": spec.OwnerID}
	if err := k.ensureClaim(ctx, spec.HomeVolume, k.cfg.HomeSize, "ReadWriteOnce", labels); err != nil {
		return "", err
	}
	if err := k.ensureClaim(ctx, spec.LoginVolume, loginSize, k.cfg.LoginAccessMode, owner); err != nil {
		return "", err
	}
	// As variáveis têm credenciais: ficam num Secret, não na definição do pod.
	err = k.do(ctx, http.MethodPost, k.core("secrets", ""), object{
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
	Status struct {
		Phase             string
		Conditions        []struct{ Type, Reason, Message string }
		ContainerStatuses []struct {
			Ready bool
			State struct {
				Waiting    *struct{ Reason, Message string }
				Terminated *struct{ ExitCode int }
			}
		}
	}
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
		for _, c := range pod.Status.Conditions {
			if c.Type == "PodScheduled" && c.Reason == "Unschedulable" {
				noRoom = c.Message
			}
		}
		ready := len(pod.Status.ContainerStatuses) > 0
		for _, c := range pod.Status.ContainerStatuses {
			ready = ready && c.Ready
			if w := c.State.Waiting; w != nil {
				switch w.Reason {
				case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull", "CreateContainerConfigError", "CrashLoopBackOff":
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

func (k *Kubernetes) Start(ctx context.Context, ref string) error {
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
	return k.do(ctx, http.MethodDelete, k.core("persistentvolumeclaims", name), nil, nil)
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

// CopyVolume copia from → to com um pod temporário.
func (k *Kubernetes) CopyVolume(ctx context.Context, image, from, to string) error {
	size, err := k.claimSize(ctx, from)
	if err != nil {
		return err
	}
	if err := k.ensureClaim(ctx, to, size, "ReadWriteOnce", nil); err != nil {
		return err
	}
	code, err := k.runHelper(ctx, image, from, to, kubeCopyScript)
	if err == nil && code != 0 {
		err = fmt.Errorf("cópia do volume terminou com código %d", code)
	}
	return err
}

// SnapshotVolume verifica credenciais e copia from → to. Em caso de falha, o
// volume de destino é removido.
func (k *Kubernetes) SnapshotVolume(ctx context.Context, image, from, to string) error {
	labels := map[string]string{labelPrefix + "template": "true"}
	size, err := k.claimSize(ctx, from)
	if err != nil {
		return err
	}
	if err := k.ensureClaim(ctx, to, size, "ReadWriteOnce", labels); err != nil {
		return err
	}
	code, err := k.runHelper(ctx, image, from, to, scanScript+kubeCopyScript)
	switch {
	case err != nil:
	case code == credentialsExit:
		err = ErrCredentialsFound
	case code != 0:
		err = fmt.Errorf("snapshot do workspace terminou com código %d", code)
	default:
		return nil
	}
	_ = k.DeleteVolume(context.WithoutCancel(ctx), to)
	return err
}

// runHelper roda um script num pod temporário com os volumes em /from (somente
// leitura) e /to. Sem o rótulo de sandbox, a política de rede o deixa isolado.
func (k *Kubernetes) runHelper(ctx context.Context, image, from, to, script string) (int, error) {
	id := make([]byte, 5)
	if _, err := rand.Read(id); err != nil {
		return 0, err
	}
	name := "ra-helper-" + hex.EncodeToString(id)
	source := claimVolume("from", from)
	pod := k.podSpec(object{
		"name": "helper", "image": image, "imagePullPolicy": "IfNotPresent",
		"command": []string{"sh", "-c", script},
		"volumeMounts": []object{
			{"name": "from", "mountPath": "/from", "readOnly": true},
			{"name": "to", "mountPath": "/to"},
		},
		"resources": object{
			"requests": object{"cpu": "100m", "memory": "64Mi"},
			"limits":   object{"cpu": "1", "memory": "512Mi"},
		},
	}, []object{source, claimVolume("to", to)})
	pod["restartPolicy"] = "Never"
	pod["activeDeadlineSeconds"] = helperTimeoutSec
	err := k.do(ctx, http.MethodPost, k.core("pods", ""), object{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": object{"name": name, "labels": map[string]string{labelPrefix + "helper": "copy-volume"}}, "spec": pod,
	}, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.core("pods", name), nil, nil) }()

	code := 0
	err = k.waitFor(ctx, "a cópia do volume", func() (bool, error) {
		var p podStatus
		if err := k.do(ctx, http.MethodGet, k.core("pods", name), nil, &p); err != nil {
			return false, err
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
	return code, err
}
