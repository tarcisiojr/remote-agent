package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const (
	// activeLabel marca o pod que atende; é por ele que o Service escolhe para onde mandar.
	activeLabel = "remote-agents.active"
	// awareLabel marca, no chart, os pods que conhecem a vez.
	awareLabel = "remote-agents.standby"
)

// ActiveRoute leva o tráfego de um serviço da plataforma ao pod da réplica ativa.
type ActiveRoute struct {
	k *Kubernetes
	// namespace é o da plataforma, e não o das sandboxes.
	namespace, app string
}

// ActiveRoute é a rota dos pods com o rótulo app, no namespace da plataforma.
func (k *Kubernetes) ActiveRoute(namespace, app string) *ActiveRoute {
	return &ActiveRoute{k: k, namespace: namespace, app: app}
}

func (a *ActiveRoute) pods(name string) string {
	return "/api/v1/namespaces/" + url.PathEscape(a.namespace) + "/pods" + suffix(name)
}

func (a *ActiveRoute) mark(ctx context.Context, pod string, value any) error {
	body := object{"metadata": object{"labels": object{activeLabel: value}}}
	return a.k.do(ctx, http.MethodPatch, a.pods(pod), body, nil)
}

// PlatformPod é um pod da plataforma.
type PlatformPod struct {
	Name string
	// Aware diz que ele conhece a vez, e só trabalha nela.
	Aware bool
}

// Pods são os pods do serviço que ainda podem trabalhar, mesmo os que estão terminando.
func (a *ActiveRoute) Pods(ctx context.Context) ([]PlatformPod, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name   string
				Labels map[string]string
			}
			Status struct{ Phase string }
		}
	}
	if err := a.k.do(ctx, http.MethodGet, a.pods("")+"?"+url.Values{"labelSelector": {"app=" + a.app}}.Encode(), nil, &list); err != nil {
		return nil, fmt.Errorf("listando os pods de %s: %w", a.app, err)
	}
	var out []PlatformPod
	for _, item := range list.Items {
		if item.Status.Phase != "Succeeded" && item.Status.Phase != "Failed" {
			out = append(out, PlatformPod{Name: item.Metadata.Name, Aware: item.Metadata.Labels[awareLabel] == "true"})
		}
	}
	return out, nil
}

// To faz pod ser o único a receber o tráfego. Repetir não muda nada: serve também para
// acertar o rótulo que alguém mexeu ou que uma queda deixou.
func (a *ActiveRoute) To(ctx context.Context, pod string) error {
	var list struct {
		Items []struct{ Metadata struct{ Name string } }
	}
	query := url.Values{"labelSelector": {"app=" + a.app + "," + activeLabel}}
	if err := a.k.do(ctx, http.MethodGet, a.pods("")+"?"+query.Encode(), nil, &list); err != nil {
		return fmt.Errorf("procurando quem recebe o tráfego: %w", err)
	}
	marked := false
	for _, item := range list.Items {
		if item.Metadata.Name == pod {
			marked = true
			continue
		}
		if err := a.Leave(ctx, item.Metadata.Name); err != nil {
			return err
		}
	}
	if marked {
		return nil
	}
	if err := a.mark(ctx, pod, "true"); err != nil {
		return fmt.Errorf("levando o tráfego para %s: %w", pod, err)
	}
	return nil
}

// Leave tira o tráfego de pod.
func (a *ActiveRoute) Leave(ctx context.Context, pod string) error {
	if err := a.mark(ctx, pod, nil); err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("tirando o tráfego de %s: %w", pod, err)
	}
	return nil
}
