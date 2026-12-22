package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const (
	stopTimeoutSec = 30
	labelPrefix    = "remote-agents."
	pidsLimit      = 1024
	cpuPeriod      = 100_000 // em microssegundos, o padrão do kernel
	agentdPath     = "/usr/local/bin/agentd"
)

// Docker implementa Provider sobre a API do Docker Engine (ambiente local).
type Docker struct {
	// Instance separa os recursos de control planes que dividem o mesmo Docker:
	// vai como rótulo em tudo que é criado, e as limpezas por rótulo só alcançam
	// o que é dela. Vazia é a instalação única, sem o rótulo.
	Instance string
	base     string
	client   *http.Client
}

// labels soma aos rótulos dados o da instância, se houver uma.
func (d *Docker) labels(own map[string]string) map[string]string {
	if d.Instance == "" {
		return own
	}
	all := map[string]string{labelPrefix + "instance": d.Instance}
	maps.Copy(all, own)
	return all
}

// NewDockerSocket fala com o Docker pelo socket Unix (ex.: /var/run/docker.sock).
func NewDockerSocket(socket string) *Docker {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}
	return &Docker{base: "http://docker", client: &http.Client{Transport: tr}}
}

// NewDockerHTTP fala com uma API compatível num endereço HTTP (testes).
func NewDockerHTTP(base string, client *http.Client) *Docker {
	return &Docker{base: strings.TrimRight(base, "/"), client: client}
}

var _ Provider = (*Docker)(nil)

type dockerError struct {
	Message string `json:"message"`
}

// do envia a requisição e decodifica a resposta em out (se não for nil).
// Status 304 (já iniciado/parado) é tratado como sucesso.
func (d *Docker) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("docker %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, path)
	case resp.StatusCode == http.StatusConflict && method == http.MethodDelete:
		return fmt.Errorf("%w: %s", ErrInUse, path)
	case resp.StatusCode == http.StatusNotModified:
		return nil
	case resp.StatusCode >= 300:
		var de dockerError
		_ = json.NewDecoder(resp.Body).Decode(&de)
		return fmt.Errorf("docker %s %s: %d %s", method, path, resp.StatusCode, de.Message)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (d *Docker) createVolume(ctx context.Context, name string, labels map[string]string) error {
	return d.do(ctx, http.MethodPost, "/volumes/create", map[string]any{"Name": name, "Labels": d.labels(labels)}, nil)
}

// envList transforma o mapa em "CHAVE=valor", em ordem estável.
func envList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// agentMounts monta a imagem de cada agente só para leitura (exige o Docker 28).
func agentMounts(agents []AgentImage) []map[string]any {
	mounts := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		mounts = append(mounts, map[string]any{"Type": "image", "Source": a.Image, "Target": agentMount(a), "ReadOnly": true})
	}
	return mounts
}

// Create cria volumes (copiando o template, se houver), o container e o inicia.
func (d *Docker) Create(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker {
		return "", ErrDockerUnavailable // o kernel é o do host: não há como isolar
	}
	labels := map[string]string{labelPrefix + "sandbox": spec.SandboxID, labelPrefix + "owner": spec.OwnerID}
	if err := d.createVolume(ctx, spec.WorkspaceVolume, labels); err != nil {
		return "", err
	}
	if spec.TemplateVolume != "" {
		if err := d.CopyVolume(ctx, spec.HelperImage, spec.TemplateVolume, spec.WorkspaceVolume); err != nil {
			return "", fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	}
	if err := d.createVolume(ctx, spec.HomeVolume, labels); err != nil {
		return "", err
	}
	if err := d.createVolume(ctx, spec.LoginVolume, map[string]string{labelPrefix + "owner": spec.OwnerID}); err != nil {
		return "", err
	}
	body := map[string]any{
		"Image": spec.Image,
		// Fixos: a imagem do blueprint não escolhe quem roda nem com qual usuário.
		"User":        "dev",
		"Entrypoint":  []string{agentdPath},
		"Cmd":         []string{},
		"Env":         envList(spec.Env),
		"Labels":      d.labels(labels),
		"Hostname":    spec.SandboxID,
		"StopTimeout": stopTimeoutSec,
		"HostConfig": map[string]any{
			"Binds": []string{
				spec.WorkspaceVolume + ":" + spec.WorkspaceMount,
				spec.HomeVolume + ":" + spec.HomeMount,
				spec.LoginVolume + ":" + spec.LoginMount,
			},
			"Mounts": agentMounts(spec.Agents),
			"Memory": int64(spec.MemoryMB) << 20,
			// NanoCpus recusaria um limite acima dos processadores da máquina.
			"CpuPeriod":     cpuPeriod,
			"CpuQuota":      spec.CPUs * cpuPeriod,
			"NetworkMode":   spec.Network,
			"RestartPolicy": map[string]string{"Name": "unless-stopped"},
			"SecurityOpt":   []string{"no-new-privileges:true"},
			"CapDrop":       []string{"ALL"},
			"PidsLimit":     pidsLimit,
			"Init":          true,
		},
	}
	var created struct {
		ID string `json:"Id"`
	}
	path := "/containers/create?name=" + url.QueryEscape("ra-"+spec.SandboxID)
	if err := d.do(ctx, http.MethodPost, path, body, &created); err != nil {
		return "", err
	}
	if err := d.Start(ctx, created.ID, Size{}); err != nil {
		return created.ID, err
	}
	return created.ID, nil
}

func (d *Docker) Start(ctx context.Context, ref string, size Size) error {
	if size != (Size{}) {
		memory := int64(size.MemoryMB) << 20
		// Sem mudar a memória com swap junto, o Docker recusa um tamanho maior que o
		// da criação. O dobro é o que ele mesmo dá a quem só pede memória.
		update := map[string]any{"Memory": memory, "MemorySwap": 2 * memory, "CpuPeriod": cpuPeriod, "CpuQuota": size.CPUs * cpuPeriod}
		if err := d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/update", update, nil); err != nil {
			return fmt.Errorf("mudando os recursos da sandbox: %w", err)
		}
	}
	return d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/start", nil, nil)
}

// Stop pede o encerramento com SIGTERM; o agentd usa esse tempo para salvar o WIP.
func (d *Docker) Stop(ctx context.Context, ref string) error {
	return d.do(ctx, http.MethodPost, fmt.Sprintf("/containers/%s/stop?t=%d", url.PathEscape(ref), stopTimeoutSec), nil, nil)
}

func (d *Docker) Delete(ctx context.Context, ref string) error {
	return d.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ref)+"?force=true", nil, nil)
}

func (d *Docker) DeleteVolume(ctx context.Context, name string) error {
	return d.do(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil, nil)
}

func (d *Docker) Running(ctx context.Context, ref string) (bool, error) {
	var info struct {
		State struct {
			Running bool `json:"Running"`
		} `json:"State"`
	}
	if err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json", nil, &info); err != nil {
		return false, err
	}
	return info.State.Running, nil
}

const copyScript = "cp -a /from/. /to/"

// credentialsExit é o código de saída do script quando há credenciais.
const credentialsExit = 3

// scanScript procura credenciais que não podem ir para um blueprint, que é
// compartilhado com toda a empresa: chaves privadas, credenciais do git, da
// AWS e do Claude Code, e .env/.npmrc com valores sensíveis preenchidos.
const scanScript = `cd /from || exit 1
tools="-path ./.git/remote-agents -o -path ./.remote-agents" # caches trazem chaves de exemplo
hits=$(find . \( -name node_modules -o $tools \) -prune -o -type f \( -name id_rsa -o -name id_ecdsa -o -name id_ed25519 \
  -o -name .netrc -o -name .git-credentials -o -name .credentials.json -o -path '*/.aws/credentials' \) -print)
env=$(find . \( -name node_modules -o $tools \) -prune -o -type f \( -name .env -o -name '.env.local' -o -name '.env.production' -o -name .npmrc \) \
  -exec grep -lEi '(token|secret|password|passwd|api_?key|private_?key)[a-z0-9_]*[[:space:]]*=[[:space:]]*[^[:space:]$]' {} +)
[ -z "$hits$env" ] || exit 3
`

// InstantCopy: no Docker, a cópia é arquivo a arquivo.
func (d *Docker) InstantCopy() bool { return false }

// CopyVolume copia from → to preservando donos e permissões.
func (d *Docker) CopyVolume(ctx context.Context, image, from, to string) error {
	if err := d.createVolume(ctx, to, nil); err != nil {
		return err
	}
	code, err := d.runHelper(ctx, image, copyBinds(from, to), copyScript)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("cópia do volume terminou com código %d", code)
	}
	return nil
}

// SnapshotVolume verifica credenciais e copia from → to. Em caso de falha, o
// volume de destino é removido.
func (d *Docker) SnapshotVolume(ctx context.Context, image, from, to string) error {
	if err := d.createVolume(ctx, to, map[string]string{labelPrefix + "template": "true"}); err != nil {
		return err
	}
	code, err := d.runHelper(ctx, image, copyBinds(from, to), scanScript+copyScript)
	switch {
	case err != nil:
	case code == credentialsExit:
		err = ErrCredentialsFound
	case code != 0:
		err = fmt.Errorf("snapshot do workspace terminou com código %d", code)
	default:
		return nil
	}
	_ = d.DeleteVolume(context.WithoutCancel(ctx), to)
	return err
}

// copyBinds monta a origem em /from (somente leitura) e o destino em /to.
func copyBinds(from, to string) []string { return []string{from + ":/from:ro", to + ":/to"} }

// runHelper roda um script num container temporário, sem rede, com os volumes
// informados, e devolve o código de saída.
func (d *Docker) runHelper(ctx context.Context, image string, binds []string, script string) (int, error) {
	body := map[string]any{
		"Image":      image,
		"User":       "0:0",
		"Entrypoint": []string{"sh", "-c"},
		"Cmd":        []string{script},
		"Labels":     d.labels(map[string]string{labelPrefix + "helper": "true"}),
		"HostConfig": map[string]any{
			"Binds":       binds,
			"NetworkMode": "none",
		},
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := d.do(ctx, http.MethodPost, "/containers/create", body, &created); err != nil {
		return 0, err
	}
	defer func() { _ = d.Delete(context.WithoutCancel(ctx), created.ID) }()
	if err := d.Start(ctx, created.ID, Size{}); err != nil {
		return 0, err
	}
	var wait struct {
		StatusCode int `json:"StatusCode"`
	}
	err := d.do(ctx, http.MethodPost, "/containers/"+created.ID+"/wait", nil, &wait)
	return wait.StatusCode, err
}
