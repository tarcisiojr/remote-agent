package provider

import (
	"cmp"
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// Endpoint é quem ocupa um endereço da rede das sandboxes agora.
type Endpoint struct {
	IPs []string
	// Sandbox é o id da sandbox; vazio, o endereço não é de uma.
	Sandbox string
	// Build diz que é uma construção de imagem da plataforma.
	Build bool
	// Stopping diz que está saindo: perde o endereço para quem está de pé.
	Stopping bool
}

// CallerFinder é implementado pelos providers que dizem de quem é cada endereço. É por
// ele que o proxy de saída sabe de que sandbox é o tráfego: nada do que ela declara conta.
type CallerFinder interface {
	// Endpoints lista quem está de pé na rede das sandboxes.
	Endpoints(ctx context.Context, network string) ([]Endpoint, error)
}

var (
	_ CallerFinder = (*Docker)(nil)
	_ CallerFinder = (*Kubernetes)(nil)
)

// addresses deixa os endereços na forma em que o proxy os vê e tira os vazios.
func addresses(raw ...string) []string {
	var out []string
	for _, s := range raw {
		if ip, err := netip.ParseAddr(s); err == nil {
			out = append(out, ip.Unmap().String())
		}
	}
	return out
}

// Endpoints lista os containers ligados na rede. A sandbox é reconhecida pelo nome do
// container junto com o rótulo: o container de uma construção herda os rótulos do
// Dockerfile, que a pessoa escreve, mas não escolhe o próprio nome.
func (d *Docker) Endpoints(ctx context.Context, network string) ([]Endpoint, error) {
	var list []struct {
		Names           []string
		Labels          map[string]string
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress, GlobalIPv6Address string }
		}
	}
	filters := `{"network":["` + network + `"],"status":["running"]}`
	if err := d.do(ctx, http.MethodGet, "/containers/json?filters="+url.QueryEscape(filters), nil, &list); err != nil {
		return nil, err
	}
	out := make([]Endpoint, 0, len(list))
	for _, c := range list {
		at := c.NetworkSettings.Networks[network]
		e := Endpoint{IPs: addresses(at.IPAddress, at.GlobalIPv6Address)}
		id, marked := c.Labels[labelPrefix+"sandbox"]
		switch {
		case !marked:
			e.Build = true
		case c.Labels[labelPrefix+"instance"] == d.Instance && len(c.Names) > 0 && strings.TrimPrefix(c.Names[0], "/") == containerName(id):
			e.Sandbox = id
		}
		// O editor no navegador sai com as regras da sandbox dele.
		if editor := c.Labels[webEditorLabel]; editor != "" && c.Labels[labelPrefix+"instance"] == d.Instance && len(c.Names) > 0 && strings.TrimPrefix(c.Names[0], "/") == containerName(editor) {
			e.Sandbox, e.Build = c.Labels[webEditorOfLabel], false
		}
		out = append(out, e)
	}
	return out, nil
}

// Endpoints lista os pods do namespace das sandboxes que ainda têm endereço. O
// namespace já é a rede: o parâmetro não importa aqui.
func (k *Kubernetes) Endpoints(ctx context.Context, _ string) ([]Endpoint, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Labels            map[string]string
				DeletionTimestamp string
			}
			Status struct {
				Phase  string
				PodIP  string
				PodIPs []struct{ IP string }
			}
		}
	}
	if err := k.do(ctx, http.MethodGet, k.core("pods", ""), nil, &list); err != nil {
		return nil, err
	}
	out := make([]Endpoint, 0, len(list.Items))
	for _, p := range list.Items {
		if p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
			continue // o endereço já voltou para a rede
		}
		raw := []string{p.Status.PodIP}
		for _, ip := range p.Status.PodIPs {
			if ip.IP != p.Status.PodIP {
				raw = append(raw, ip.IP)
			}
		}
		_, build := p.Metadata.Labels[labelPrefix+"build"]
		sandbox := cmp.Or(p.Metadata.Labels[labelPrefix+"sandbox"], p.Metadata.Labels[webEditorOfLabel])
		out = append(out, Endpoint{IPs: addresses(raw...), Sandbox: sandbox, Build: build && sandbox == "", Stopping: p.Metadata.DeletionTimestamp != ""})
	}
	return out, nil
}
