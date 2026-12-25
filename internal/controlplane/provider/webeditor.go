package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"remote-agents/internal/protocol"
)

// O ambiente do editor no navegador é um container à parte do da sandbox (ADR 0068), com a
// mesma imagem, o mesmo isolamento e a mesma rede. Dos volumes dela, recebe só o workspace.

// Os rótulos dele não são os da sandbox: quem procura as sandboxes não o encontra.
const (
	webEditorLabel   = labelPrefix + "web-editor"
	webEditorOfLabel = labelPrefix + "web-editor-of"
)

const (
	webEditorStopSec = 6
	webEditorScratch = "4Gi"
	// webEditorNoRoom é quanto se espera por espaço no nó da sandbox: o cluster não tem
	// como criar outro, porque o workspace está nele.
	webEditorNoRoom = 15 * time.Second
	// webEditorMargin é a folga do prazo que o cluster aplica, depois do da plataforma.
	webEditorMargin = 5 * time.Minute
)

// ErrNoRoom é o editor que não coube na máquina da sandbox.
var ErrNoRoom = errors.New("a máquina desta sandbox não tem memória ou processador livre para o editor")

// WebEditorSpec descreve o ambiente do editor de uma sandbox.
type WebEditorSpec struct {
	ID        string
	SandboxID string
	OwnerID   string
	// Image é a do editor, montada em protocol.WebEditorDir. A do ambiente é a da sandbox.
	Image           string
	WorkspaceVolume string
	WorkspaceMount  string
	Network         string
	Env             map[string]string
	MemoryMB        int
	CPUs            int
	// Lasts é o prazo: onde dá, o próprio cluster encerra o que passar dele.
	Lasts time.Duration
}

func (s WebEditorSpec) mounts() []imageMount {
	return []imageMount{{"web-editor", s.Image, protocol.WebEditorDir}}
}

func (s WebEditorSpec) labels() map[string]string {
	return map[string]string{webEditorLabel: s.ID, webEditorOfLabel: s.SandboxID, labelPrefix + "owner": s.OwnerID}
}

var webEditorCommand = []string{protocol.WebEditorDir + "/bin/agentd", protocol.WebEditorCommand}

// WebEditor é o ambiente de um editor que existe no provider.
type WebEditor struct {
	ID        string
	SandboxID string
	// Running é falso no que parou sozinho; OutOfMemory diz que foi por falta de memória.
	Running     bool
	OutOfMemory bool
}

// WebEditorRunner é implementado pelos providers que sobem o editor no navegador.
type WebEditorRunner interface {
	// StartWebEditor cria o ambiente e só volta com ele no ar. ErrNoRoom se não coube.
	StartWebEditor(ctx context.Context, spec WebEditorSpec) error
	// StopWebEditor o apaga e só volta com o workspace solto. O que não existe não é erro.
	StopWebEditor(ctx context.Context, id string) error
	// WebEditors lista todos os desta instalação, também os que pararam.
	WebEditors(ctx context.Context) ([]WebEditor, error)
}

var (
	_ WebEditorRunner = (*Docker)(nil)
	_ WebEditorRunner = (*Kubernetes)(nil)
)

// StartWebEditor cria o container ao lado do da sandbox.
func (d *Docker) StartWebEditor(ctx context.Context, spec WebEditorSpec) error {
	ref, err := d.Find(ctx, spec.SandboxID)
	if err != nil {
		return err
	}
	var sandbox struct{ Image string }
	if err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json", nil, &sandbox); err != nil {
		return err
	}
	id, err := d.createOver(ctx, spec.WorkspaceVolume, "?name="+url.QueryEscape(containerName(spec.ID)), map[string]any{
		"Image": sandbox.Image, "User": "dev", "Entrypoint": webEditorCommand, "Cmd": []string{},
		"Env": envList(spec.Env), "Labels": d.labels(spec.labels()), "Hostname": spec.ID, "StopTimeout": webEditorStopSec,
		"HostConfig": map[string]any{
			"Mounts":        append([]map[string]any{markedMount(spec.WorkspaceVolume, spec.WorkspaceMount, false)}, mountImages(spec.mounts())...),
			"Memory":        int64(spec.MemoryMB) << 20,
			"CpuPeriod":     cpuPeriod,
			"CpuQuota":      spec.CPUs * cpuPeriod,
			"NetworkMode":   spec.Network,
			"RestartPolicy": map[string]string{"Name": "no"},
			"SecurityOpt":   []string{"no-new-privileges:true"},
			"CapDrop":       []string{"ALL"},
			"PidsLimit":     pidsLimit,
			"Init":          true,
		},
	})
	if err != nil {
		return err
	}
	if err := d.start(ctx, id); err != nil {
		return errors.Join(err, d.StopWebEditor(context.WithoutCancel(ctx), spec.ID))
	}
	return nil
}

// StopWebEditor dá ao editor o tempo de gravar e apaga o container.
func (d *Docker) StopWebEditor(ctx context.Context, id string) error {
	at := "/containers/" + url.PathEscape(containerName(id))
	stopErr := d.do(ctx, http.MethodPost, fmt.Sprintf("%s/stop?t=%d", at, webEditorStopSec), nil, nil)
	if errors.Is(stopErr, ErrNotFound) {
		return nil
	}
	// Apagar à força vale também para o que não quis parar.
	if err := d.do(ctx, http.MethodDelete, at+"?force=true", nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
		return errors.Join(stopErr, err)
	}
	return nil
}

// WebEditors lista os containers de editor desta instalação.
func (d *Docker) WebEditors(ctx context.Context) ([]WebEditor, error) {
	var list []struct {
		ID     string `json:"Id"`
		State  string
		Labels map[string]string
	}
	if err := d.do(ctx, http.MethodGet, "/containers/json?all=1&filters="+url.QueryEscape(`{"label":["`+webEditorLabel+`"]}`), nil, &list); err != nil {
		return nil, err
	}
	var out []WebEditor
	for _, c := range list {
		if c.Labels[labelPrefix+"instance"] != d.Instance {
			continue
		}
		e := WebEditor{ID: c.Labels[webEditorLabel], SandboxID: c.Labels[webEditorOfLabel], Running: c.State == "running" || c.State == "created"}
		if !e.Running {
			var info struct{ State struct{ OOMKilled bool } }
			err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(c.ID)+"/json", nil, &info)
			if errors.Is(err, ErrNotFound) {
				continue // saiu entre as duas leituras
			}
			if err != nil {
				return nil, err
			}
			e.OutOfMemory = info.State.OOMKilled
		}
		out = append(out, e)
	}
	return out, nil
}

// StartWebEditor cria o pod no nó da sandbox: o workspace só pode ser usado nele.
func (k *Kubernetes) StartWebEditor(ctx context.Context, spec WebEditorSpec) error {
	sandbox, err := k.Find(ctx, spec.SandboxID)
	if err != nil {
		return err
	}
	image, err := k.sandboxImage(ctx, sandbox)
	if err != nil {
		return err
	}
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return err
	}
	name, labels := containerName(spec.ID), spec.labels()
	pod := k.podSpec(object{
		"name": "web-editor", "image": image, "imagePullPolicy": "IfNotPresent", "command": webEditorCommand,
		"envFrom":      []object{{"secretRef": object{"name": name}}},
		"volumeMounts": []object{{"name": "workspace", "mountPath": spec.WorkspaceMount}},
		"resources": object{
			"requests": object{"cpu": "250m", "memory": k.memoryRequest(spec.MemoryMB)},
			"limits":   object{"cpu": fmt.Sprint(spec.CPUs), "memory": fmt.Sprintf("%dMi", spec.MemoryMB), "ephemeral-storage": webEditorScratch},
		},
	}, []object{claimVolume("workspace", spec.WorkspaceVolume)})
	addImages(pod, spec.mounts())
	pod["hostname"] = spec.ID
	pod["hostAliases"] = aliases
	pod["dnsPolicy"] = "None"
	pod["dnsConfig"] = object{"nameservers": []string{"127.0.0.1"}}
	pod["shareProcessNamespace"] = true
	pod["restartPolicy"] = "Never"
	pod["terminationGracePeriodSeconds"] = webEditorStopSec
	pod["activeDeadlineSeconds"] = int((spec.Lasts + webEditorMargin).Seconds())
	pod["affinity"] = object{"podAffinity": object{"requiredDuringSchedulingIgnoredDuringExecution": []object{{
		"topologyKey":   "kubernetes.io/hostname",
		"labelSelector": object{"matchLabels": object{labelPrefix + "sandbox": spec.SandboxID}},
	}}}}

	// O pod primeiro: o Secret é dele, e o cluster o apaga junto mesmo que a plataforma caia
	// no meio. Até o Secret existir, o container espera.
	var created struct{ Metadata struct{ UID string } }
	err = k.do(ctx, http.MethodPost, k.core("pods", ""), object{
		"apiVersion": "v1", "kind": "Pod", "metadata": object{"name": name, "labels": labels}, "spec": pod,
	}, &created)
	if err == nil {
		err = k.do(ctx, http.MethodPost, k.core("secrets", ""), object{
			"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata": object{"name": name, "labels": labels, "ownerReferences": []object{{
				"apiVersion": "v1", "kind": "Pod", "name": name, "uid": created.Metadata.UID,
			}}}, "stringData": spec.Env,
		}, nil)
	}
	if err == nil {
		err = k.waitWebEditor(ctx, name)
	}
	if err != nil {
		return errors.Join(err, k.StopWebEditor(context.WithoutCancel(ctx), spec.ID))
	}
	return nil
}

// sandboxImage é a imagem com que a sandbox foi criada.
func (k *Kubernetes) sandboxImage(ctx context.Context, ref string) (string, error) {
	var set struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct{ Name, Image string }
				}
			}
		}
	}
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return "", err
	}
	for _, c := range set.Spec.Template.Spec.Containers {
		if c.Name == "agentd" {
			return c.Image, nil
		}
	}
	return "", fmt.Errorf("%w: a sandbox %s não tem o container do agente", ErrNotFound, ref)
}

func (k *Kubernetes) waitWebEditor(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, k.cfg.StartTimeout)
	defer cancel()
	var waiting, unset time.Time // desde quando não há espaço, e desde quando falta o Secret
	return k.waitFor(ctx, "o editor iniciar", func() (bool, error) {
		var pod podStatus
		if err := k.do(ctx, http.MethodGet, k.core("pods", name), nil, &pod); err != nil {
			return false, err
		}
		if pod.Status.Phase == "Failed" || pod.Status.Phase == "Succeeded" {
			return false, errors.New("o editor parou ao iniciar")
		}
		full := false
		for _, c := range pod.Status.Conditions {
			full = full || c.Type == "PodScheduled" && c.Reason == "Unschedulable"
		}
		switch {
		case !full:
			waiting = time.Time{}
		case waiting.IsZero():
			waiting = time.Now()
		case time.Since(waiting) >= k.noRoom:
			return false, ErrNoRoom
		}
		for _, c := range pod.Status.ContainerStatuses {
			w := c.State.Waiting
			// O pod nasce antes do Secret: por um instante, este não é um erro.
			if w != nil && w.Reason == "CreateContainerConfigError" {
				if unset.IsZero() {
					unset = time.Now()
				}
				if time.Since(unset) < k.noRoom {
					return false, nil
				}
			}
			if w != nil && fatalWait(w.Reason) {
				return false, fmt.Errorf("o editor não iniciou: %s: %s", w.Reason, w.Message)
			}
			if c.Ready {
				return true, nil
			}
		}
		return false, nil
	})
}

// StopWebEditor apaga o pod e o Secret e espera o pod sair.
func (k *Kubernetes) StopWebEditor(ctx context.Context, id string) error {
	name := containerName(id)
	var errs []error
	for _, path := range []string{k.core("secrets", name), k.core("pods", name)} {
		if err := k.do(ctx, http.MethodDelete, path, nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	ctx, cancel := context.WithTimeout(ctx, k.cfg.StartTimeout)
	defer cancel()
	return k.waitGone(ctx, name)
}

// WebEditors lista os pods de editor do namespace.
func (k *Kubernetes) WebEditors(ctx context.Context) ([]WebEditor, error) {
	var list struct {
		Items []struct {
			Metadata struct{ Labels map[string]string }
			Status   struct {
				Phase, Reason     string
				ContainerStatuses []struct {
					State struct{ Terminated *struct{ Reason string } }
				}
			}
		}
	}
	if err := k.do(ctx, http.MethodGet, k.core("pods", "")+"?labelSelector="+url.QueryEscape(webEditorLabel), nil, &list); err != nil {
		return nil, err
	}
	var out []WebEditor
	for _, p := range list.Items {
		id := p.Metadata.Labels[webEditorLabel]
		if id == "" {
			continue
		}
		e := WebEditor{ID: id, SandboxID: p.Metadata.Labels[webEditorOfLabel], Running: p.Status.Phase == "Running" || p.Status.Phase == "Pending"}
		for _, c := range p.Status.ContainerStatuses {
			e.OutOfMemory = e.OutOfMemory || !e.Running && c.State.Terminated != nil && c.State.Terminated.Reason == "OOMKilled"
		}
		out = append(out, e)
	}
	return out, nil
}
