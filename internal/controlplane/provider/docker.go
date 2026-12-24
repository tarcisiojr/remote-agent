package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"remote-agents/internal/protocol"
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
	// Scan é como as imagens são verificadas.
	Scan     ScanConfig
	base     string
	client   *http.Client
	installs installs
	logins   sync.Map // por volume de login: um container criado de cada vez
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

// errConflict é o 409 do Docker fora de uma remoção: outra operação igual já roda.
var errConflict = errors.New("409")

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
		if resp.StatusCode == http.StatusConflict {
			return fmt.Errorf("docker %s %s: %w %s", method, path, errConflict, de.Message)
		}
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

// mountImages monta cada imagem só para leitura (exige o Docker 28).
func mountImages(images []imageMount) []map[string]any {
	mounts := make([]map[string]any, 0, len(images))
	for _, m := range images {
		mounts = append(mounts, map[string]any{"Type": "image", "Source": m.image, "Target": m.path, "ReadOnly": true})
	}
	return mounts
}

// Create cria volumes (copiando o template, se houver), o container e o inicia.
func (d *Docker) Create(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker {
		return "", ErrDockerUnavailable // o kernel é o do host: não há como isolar
	}
	if err := d.createVolume(ctx, spec.WorkspaceVolume, sandboxLabels(spec)); err != nil {
		return "", err
	}
	if spec.TemplateVolume != "" {
		check := ""
		if spec.TemplateRoom > 0 {
			check = spaceScript(spec.TemplateRoom, dockerSpareKB)
		}
		if err := d.copyVolume(ctx, spec.HelperImage, spec.TemplateVolume, spec.WorkspaceVolume, check); err != nil {
			return "", fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	}
	return d.run(ctx, spec)
}

// Recreate refaz só o container, sobre o workspace que já existe.
func (d *Docker) Recreate(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker {
		return "", ErrDockerUnavailable
	}
	if err := requireVolume(ctx, d, spec.WorkspaceVolume); err != nil {
		return "", err
	}
	ref, err := d.Find(ctx, spec.SandboxID)
	switch {
	case err == nil:
		return ref, d.Start(ctx, ref, spec.size())
	case !errors.Is(err, ErrNotFound):
		return "", err
	}
	return d.run(ctx, spec)
}

// Find acha o container pelo nome e confere se é desta instalação e desta sandbox.
func (d *Docker) Find(ctx context.Context, sandboxID string) (string, error) {
	var found struct {
		ID     string `json:"Id"`
		Config struct{ Labels map[string]string }
	}
	name := containerName(sandboxID)
	if err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, &found); err != nil {
		return "", err
	}
	labels := found.Config.Labels
	if labels[labelPrefix+"sandbox"] != sandboxID || labels[labelPrefix+"instance"] != d.Instance {
		return "", fmt.Errorf("%w: %s", ErrNameTaken, name)
	}
	return found.ID, nil
}

func containerName(sandboxID string) string { return "ra-" + sandboxID }

func sandboxLabels(spec Spec) map[string]string {
	return map[string]string{labelPrefix + "sandbox": spec.SandboxID, labelPrefix + "owner": spec.OwnerID}
}

// run cria a home e o login, se faltarem, e o container, e o inicia.
func (d *Docker) run(ctx context.Context, spec Spec) (string, error) {
	labels := sandboxLabels(spec)
	if err := d.createVolume(ctx, spec.HomeVolume, labels); err != nil {
		return "", err
	}
	binds := []string{spec.HomeVolume + ":" + spec.HomeMount}
	if spec.LoginVolume != "" {
		if err := d.createVolume(ctx, spec.LoginVolume, map[string]string{labelPrefix + "owner": spec.OwnerID}); err != nil {
			return "", err
		}
		binds = append(binds, spec.LoginVolume+":"+spec.LoginMount)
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
			"Binds":  binds,
			"Mounts": append([]map[string]any{markedMount(spec.WorkspaceVolume, spec.WorkspaceMount, false)}, mountImages(spec.imageMounts())...),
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
	id, err := d.createSandbox(ctx, spec, body)
	if err != nil {
		return "", err
	}
	return id, d.start(ctx, id)
}

// createSandbox cria o container. Num volume vazio, o Docker copia antes o que a imagem tem
// ali, e falha ("file exists") se dois containers fazem isso juntos: as sandboxes de uma
// pessoa, que dividem o volume do login, passam uma de cada vez.
func (d *Docker) createSandbox(ctx context.Context, spec Spec, body any) (string, error) {
	if spec.LoginVolume != "" {
		v, _ := d.logins.LoadOrStore(spec.LoginVolume, &sync.Mutex{})
		mu := v.(*sync.Mutex)
		mu.Lock()
		defer mu.Unlock()
	}
	return d.createOver(ctx, spec.WorkspaceVolume, "?name="+url.QueryEscape(containerName(spec.SandboxID)), body)
}

// bornEmptyLabel marca o volume que o Docker criou, vazio, porque o que um
// container montaria não existia mais. O próprio Docker o põe ao criar, e só nele:
// a marca vale mesmo que a plataforma pare antes de apagá-lo.
const bornEmptyLabel = labelPrefix + "born-empty"

// markedMount monta em target um volume que já deveria existir.
func markedMount(source, target string, readOnly bool) map[string]any {
	return map[string]any{
		"Type": "volume", "Source": source, "Target": target, "ReadOnly": readOnly,
		"VolumeOptions": map[string]any{"Labels": map[string]string{bornEmptyLabel: "true"}},
	}
}

// volume é o que identifica um volume: o nome volta a ser usado se ele é removido.
type volume struct {
	CreatedAt string
	Labels    map[string]string
}

func (v volume) bornEmpty() bool { return v.Labels[bornEmptyLabel] != "" }

// inspectVolume devolve ErrVolumeMissing ou, para o que nasceu vazio no lugar do
// original, ErrVolumeReplaced, com o que se sabe dele.
func (d *Docker) inspectVolume(ctx context.Context, name string) (volume, error) {
	var v volume
	err := d.do(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, &v)
	switch {
	case errors.Is(err, ErrNotFound):
		return v, fmt.Errorf("%w: %s", ErrVolumeMissing, name)
	case err == nil && v.bornEmpty():
		return v, fmt.Errorf("%w: %s", ErrVolumeReplaced, name)
	}
	return v, err
}

func (d *Docker) createContainer(ctx context.Context, query string, body any) (string, error) {
	var created struct {
		ID string `json:"Id"`
	}
	err := d.do(ctx, http.MethodPost, "/containers/create"+query, body, &created)
	return created.ID, err
}

// createOver cria o container que monta o volume source com markedMount, sem
// iniciá-lo. O Docker cria em silêncio, vazio, o volume que falta. Por isso ele é
// conferido antes e depois: com o container criado, está em uso e não pode mais ser
// removido. Se não é o mesmo, desfaz o container e devolve ErrVolumeMissing, ou
// ErrVolumeDoubt se outro o pôs no lugar.
func (d *Docker) createOver(ctx context.Context, source, query string, body any) (string, error) {
	before, err := d.inspectVolume(ctx, source)
	if err != nil {
		return "", err
	}
	id, err := d.createContainer(ctx, query, body)
	if err != nil {
		return "", err
	}
	after, err := d.inspectVolume(ctx, source)
	same := after.CreatedAt == before.CreatedAt && maps.Equal(after.Labels, before.Labels)
	if err == nil && same {
		return id, nil
	}
	if err == nil {
		err = fmt.Errorf("%w: %s", ErrVolumeDoubt, source)
	}
	undo := context.WithoutCancel(ctx)
	if dropErr := d.Delete(undo, id); dropErr != nil {
		return "", errors.Join(err, dropErr)
	}
	// Antes não tinha a marca: nasceu agora. O que não a tem é de outro, e fica.
	if after.bornEmpty() {
		if dropErr := d.DeleteVolume(undo, source); dropErr != nil {
			return "", errors.Join(err, dropErr)
		}
	}
	return "", err
}

// checkNeverStarted confere o container que nunca ligou: a plataforma pode ter
// parado depois de criá-lo e antes de conferir o workspace, que teria nascido
// vazio com ele. O que a plataforma cria tem o rótulo da sandbox; sem ele nem a
// marca de vazio, o container pode ser de uma versão que ainda não a punha.
func (d *Docker) checkNeverStarted(ctx context.Context, ref string) error {
	var info struct {
		State      struct{ Status string }
		Config     struct{ Labels map[string]string }
		HostConfig struct {
			Binds  []string
			Mounts []struct{ Type, Source string }
		}
	}
	if err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json", nil, &info); err != nil {
		return err
	}
	// O workspace é o único volume em Mounts; antes, era o primeiro de Binds.
	name := ""
	if len(info.HostConfig.Binds) > 0 {
		name, _, _ = strings.Cut(info.HostConfig.Binds[0], ":")
	}
	for _, m := range info.HostConfig.Mounts {
		if m.Type == "volume" {
			name = m.Source
		}
	}
	if info.State.Status != "created" || name == "" {
		return nil
	}
	v, err := d.inspectVolume(ctx, name)
	if err != nil {
		return err
	}
	if sandbox := info.Config.Labels[labelPrefix+"sandbox"]; v.Labels[labelPrefix+"sandbox"] != sandbox {
		return fmt.Errorf("%w (volume %s; se for o certo, apague o container %s, que nunca ligou, e retome)", ErrVolumeDoubt, name, containerName(sandbox))
	}
	return nil
}

func (d *Docker) Start(ctx context.Context, ref string, size Size) error {
	if err := d.checkNeverStarted(ctx, ref); err != nil {
		return err
	}
	if size != (Size{}) {
		memory := int64(size.MemoryMB) << 20
		// Sem mudar a memória com swap junto, o Docker recusa um tamanho maior que o
		// da criação. O dobro é o que ele mesmo dá a quem só pede memória.
		update := map[string]any{"Memory": memory, "MemorySwap": 2 * memory, "CpuPeriod": cpuPeriod, "CpuQuota": size.CPUs * cpuPeriod}
		if err := d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/update", update, nil); err != nil {
			return fmt.Errorf("mudando os recursos da sandbox: %w", err)
		}
	}
	return d.start(ctx, ref)
}

// start liga o container cujo volume já foi conferido.
func (d *Docker) start(ctx context.Context, ref string) error {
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

// VolumeExists informa se o volume existe.
func (d *Docker) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, err := d.inspectVolume(ctx, name)
	if errors.Is(err, ErrVolumeMissing) && !errors.Is(err, ErrVolumeReplaced) {
		return false, nil
	}
	return err == nil, err
}

// Stopped: o Docker conta como rodando o container que ele está reiniciando.
func (d *Docker) Stopped(ctx context.Context, ref string) (bool, error) {
	running, err := d.Running(ctx, ref)
	return err == nil && !running, err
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
// AWS e do Claude Code, .env/.npmrc com valores sensíveis preenchidos, e a
// configuração do repositório com senha ou token no endereço ou num cabeçalho.
const scanScript = `cd /from || exit 1
tools="-path ./.git/remote-agents -o -path ./.remote-agents" # caches trazem chaves de exemplo
hits=$(find . \( -name node_modules -o $tools \) -prune -o -type f \( -name id_rsa -o -name id_ecdsa -o -name id_ed25519 \
  -o -name .netrc -o -name .git-credentials -o -name .credentials.json -o -path '*/.aws/credentials' \) -print)
env=$(find . \( -name node_modules -o $tools \) -prune -o -type f \( -name .env -o -name '.env.local' -o -name '.env.production' -o -name .npmrc \) \
  -exec grep -lEi '(token|secret|password|passwd|api_?key|private_?key)[a-z0-9_]*[[:space:]]*=[[:space:]]*[^[:space:]$]' {} +)
git=$(find . \( -name node_modules -o $tools \) -prune -o -type f \( -path '*/.git/config' -o -path '*/.git/config.worktree' -o -path '*/.git/modules/*/config' \) \
  -exec grep -lEi '://[^/@[:space:]]*:[^/@[:space:]]+@|https?://[^/@[:space:]]{20,}@|extraheader[[:space:]]*=[[:space:]]*[^[:space:]]|password=[^[:space:]$]' {} +)
[ -z "$hits$env$git" ] || exit 3
`

// noSpaceExit é o código de saída do script quando a cópia não cabe.
const noSpaceExit = 4

// spaceScript confere se copies cópias de /from cabem em /to, deixando livres os KiB de
// margin. Um disco que não informa o espaço não impede a cópia.
func spaceScript(copies, margin int) string {
	return `need=$(du -sk /from 2>/dev/null | cut -f1)
free=$(df -Pk /to 2>/dev/null | tail -n 1 | tr -s ' ' | cut -d ' ' -f 4)
case "$need:$free" in :*|*:|*[!0-9:]*) ;; *) [ "$((need * ` + strconv.Itoa(copies) + ` + ` + strconv.Itoa(margin) + `))" -le "$free" ] || exit 4 ;; esac
`
}

// dockerSpareKB fica livre depois de uma cópia: no Docker, o disco é o mesmo do banco e
// de todas as sandboxes.
const dockerSpareKB = 1 << 20

// InstantCopy: no Docker, a cópia é arquivo a arquivo.
func (d *Docker) InstantCopy() bool { return false }

// CopyVolume copia from → to preservando donos e permissões.
func (d *Docker) CopyVolume(ctx context.Context, image, from, to string) error {
	return d.copyVolume(ctx, image, from, to, "")
}

// copyVolume é CopyVolume depois que check aprova.
func (d *Docker) copyVolume(ctx context.Context, image, from, to, check string) error {
	if err := requireVolume(ctx, d, from); err != nil {
		return err
	}
	if err := d.createVolume(ctx, to, nil); err != nil {
		return err
	}
	code, err := d.runHelper(ctx, image, from, to, check+copyScript)
	if err != nil {
		return err
	}
	return copyResult(code)
}

// SnapshotVolume verifica credenciais e copia from → to. Em caso de falha, o
// volume de destino é removido.
func (d *Docker) SnapshotVolume(ctx context.Context, image, from, to string) error {
	if err := requireVolume(ctx, d, from); err != nil {
		return err
	}
	if err := d.createVolume(ctx, to, map[string]string{labelPrefix + "template": "true"}); err != nil {
		return err
	}
	code, err := d.runHelper(ctx, image, from, to, scanScript+spaceScript(1, dockerSpareKB)+copyScript)
	if err == nil {
		err = copyResult(code)
	}
	if err != nil {
		_ = d.DeleteVolume(context.WithoutCancel(ctx), to)
	}
	return err
}

// VolumeSize mede o que o volume ocupa.
func (d *Docker) VolumeSize(ctx context.Context, image, name string) (int64, error) {
	if err := requireVolume(ctx, d, name); err != nil {
		return 0, err
	}
	var size int64
	_, err := d.runHelperThen(ctx, image, name, "", "du -sk /from | cut -f1", func(id string) error {
		out, err := d.output(ctx, id, true)
		if err != nil {
			return err
		}
		kb, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		if err != nil {
			return fmt.Errorf("medindo o volume %s: %w", name, err)
		}
		size = kb << 10
		return nil
	})
	return size, err
}

// SavedLogins lê os logins do volume da pessoa.
func (d *Docker) SavedLogins(ctx context.Context, image, volume string) ([]protocol.SavedLogin, error) {
	ctx, cancel := context.WithTimeout(ctx, loginsTimeout)
	defer cancel()
	if found, err := d.VolumeExists(ctx, volume); err != nil || !found {
		return nil, err
	}
	var out []byte
	code, err := d.runHelperThen(ctx, image, volume, "", loginsScript, func(id string) (err error) {
		out, err = d.output(ctx, id, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	return parseLogins(code, out)
}

// EraseLogin apaga um login do volume da pessoa.
func (d *Docker) EraseLogin(ctx context.Context, image, volume string, login protocol.SavedLogin) error {
	ctx, cancel := context.WithTimeout(ctx, loginsTimeout)
	defer cancel()
	if found, err := d.VolumeExists(ctx, volume); err != nil || !found {
		return err
	}
	return erased(d.runHelper(ctx, image, volume, volume, eraseLoginScript(login)))
}

// runHelper roda um script num container temporário, sem rede, com a origem em
// /from (somente leitura) e o destino em /to, se houver, e devolve o código de
// saída.
func (d *Docker) runHelper(ctx context.Context, image, from, to, script string) (int, error) {
	return d.runHelperThen(ctx, image, from, to, script, func(string) error { return nil })
}

// runHelperThen é runHelper com then antes de o container ser removido.
func (d *Docker) runHelperThen(ctx context.Context, image, from, to, script string, then func(id string) error) (int, error) {
	host := map[string]any{"NetworkMode": "none"}
	create := d.createContainer
	if from != "" {
		if to != "" {
			host["Binds"] = []string{to + ":/to"}
		}
		host["Mounts"] = []map[string]any{markedMount(from, "/from", true)}
		create = func(ctx context.Context, query string, body any) (string, error) {
			return d.createOver(ctx, from, query, body)
		}
	}
	body := map[string]any{
		"Image":      image,
		"User":       "0:0",
		"Entrypoint": []string{"sh", "-c"},
		"Cmd":        []string{script},
		"Labels":     d.labels(map[string]string{labelPrefix + "helper": "true"}),
		"HostConfig": host,
	}
	id, err := create(ctx, "", body)
	if err != nil {
		return 0, err
	}
	defer func() { _ = d.Delete(context.WithoutCancel(ctx), id) }()
	if err := d.start(ctx, id); err != nil {
		return 0, err
	}
	var wait struct {
		StatusCode int `json:"StatusCode"`
	}
	if err := d.do(ctx, http.MethodPost, "/containers/"+id+"/wait", nil, &wait); err != nil {
		return 0, err
	}
	return wait.StatusCode, then(id)
}
