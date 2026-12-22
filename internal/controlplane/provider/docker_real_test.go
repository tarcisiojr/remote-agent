package provider

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"remote-agents/internal/ids"
)

// vanishing apaga o volume antes de cada container ser criado e, com keep, não
// deixa apagar o que nascer no lugar.
type vanishing struct {
	http.RoundTripper
	volume string
	keep   bool
}

func (v *vanishing) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/volumes/"+v.volume) && v.keep {
		return nil, errors.New("a plataforma caiu")
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/create") && v.volume != "" {
		drop, err := http.NewRequestWithContext(r.Context(), http.MethodDelete, "http://docker/volumes/"+v.volume, nil)
		if err != nil {
			return nil, err
		}
		res, err := v.RoundTripper.RoundTrip(drop)
		if err != nil {
			return nil, err
		}
		_ = res.Body.Close()
	}
	return v.RoundTripper.RoundTrip(r)
}

// Confere com o Docker de verdade o que o servidor simulado supõe: ele marca o
// volume que cria para um container, e só esse. Roda com o socket em
// RA_TEST_DOCKER_SOCKET e, em RA_TEST_DOCKER_IMAGE, uma imagem local com sh. Só
// mexe em recursos de nome próprio, e nenhum container chega a ligar.
func TestDockerReal(t *testing.T) {
	socket, image := os.Getenv("RA_TEST_DOCKER_SOCKET"), os.Getenv("RA_TEST_DOCKER_IMAGE")
	if socket == "" || image == "" {
		t.Skip("sem RA_TEST_DOCKER_SOCKET e RA_TEST_DOCKER_IMAGE")
	}
	ctx := context.Background()
	v := &vanishing{RoundTripper: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	d := NewDockerHTTP("http://docker", &http.Client{Transport: v})
	id := ids.New("sbx")
	s := Spec{SandboxID: id, OwnerID: "teste", Image: image, HelperImage: image, MemoryMB: 64, CPUs: 1, Network: "none",
		WorkspaceVolume: "ra-ws-" + id, WorkspaceMount: "/w", HomeVolume: "ra-cfg-" + id, HomeMount: "/h", LoginVolume: "ra-home-" + id, LoginMount: "/l"}
	t.Cleanup(func() {
		v.volume, v.keep = "", false
		if ref, err := d.Find(ctx, id); err == nil {
			_ = d.Delete(ctx, ref)
		}
		for _, name := range []string{s.WorkspaceVolume, s.HomeVolume, s.LoginVolume} {
			if err := d.DeleteVolume(ctx, name); err != nil && !errors.Is(err, ErrNotFound) {
				t.Errorf("sobrou %s: %v", name, err)
			}
		}
	})
	found := func() bool {
		t.Helper()
		ok, err := d.VolumeExists(ctx, s.WorkspaceVolume)
		if err != nil && !errors.Is(err, ErrVolumeReplaced) {
			t.Fatal(err)
		}
		return ok
	}

	for name, labels := range map[string]map[string]string{"com rótulos": sandboxLabels(s), "sem rótulos": nil} {
		if err := d.createVolume(ctx, s.WorkspaceVolume, labels); err != nil {
			t.Fatal(err)
		}
		// Montar o que existe não o marca.
		id, err := d.createOver(ctx, s.WorkspaceVolume, "", map[string]any{"Image": image, "HostConfig": map[string]any{"Mounts": []map[string]any{markedMount(s.WorkspaceVolume, "/w", false)}}})
		if err != nil || !found() {
			t.Fatalf("%s: o volume que existe continua valendo: %v", name, err)
		}
		if err := d.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}

		v.volume, v.keep = s.WorkspaceVolume, true
		if _, err := d.Recreate(ctx, s); !errors.Is(err, ErrVolumeMissing) {
			t.Fatalf("%s, sumiu no meio: %v", name, err)
		}
		v.volume, v.keep = "", false
		if _, err := d.inspectVolume(ctx, s.WorkspaceVolume); !errors.Is(err, ErrVolumeMissing) || found() {
			t.Fatalf("%s: o volume que nasceu vazio não conta: %v", name, err)
		}
		if _, err := d.Recreate(ctx, s); !errors.Is(err, ErrVolumeMissing) {
			t.Fatalf("%s: aceitou o volume vazio: %v", name, err)
		}
		if err := d.DeleteVolume(ctx, s.WorkspaceVolume); err != nil {
			t.Fatalf("%s: o volume vazio deveria ter ficado para trás: %v", name, err)
		}
	}
}
