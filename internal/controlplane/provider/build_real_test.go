package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"testing"

	"remote-agents/internal/ids"
)

// Construir de novo com o Docker de verdade: com o cache, sai a mesma imagem; sem ele,
// os passos rodam outra vez; e a imagem base nova vale nos dois casos. Mesmas variáveis
// de TestDockerReal.
func TestDockerConstroiDeNovoDeVerdade(t *testing.T) {
	socket, image := os.Getenv("RA_TEST_DOCKER_SOCKET"), os.Getenv("RA_TEST_DOCKER_IMAGE")
	if socket == "" || image == "" {
		t.Skip("sem RA_TEST_DOCKER_SOCKET e RA_TEST_DOCKER_IMAGE")
	}
	d, id := NewDockerSocket(socket), ids.Hex(4)
	base, tag := "ra-teste-base:"+id, "ra-teste-de-novo:"+id
	var made []string
	t.Cleanup(func() {
		for i := len(made) - 1; i >= 0; i-- {
			if err := d.RemoveImage(context.Background(), made[i]); err != nil && !errors.Is(err, ErrNotFound) {
				t.Errorf("sobrou %s: %v", made[i], err)
			}
		}
		// O construtor clássico deixa etapas sem nome.
		filters := url.QueryEscape(`{"dangling":["true"],"label":["ra-teste=` + id + `"]}`)
		if err := d.do(context.Background(), http.MethodPost, "/images/prune?filters="+filters, nil, nil); err != nil {
			t.Errorf("etapas: %v", err)
		}
	})
	build := func(tag, dockerfile string, fresh bool) string {
		t.Helper()
		got, err := d.BuildImage(t.Context(), BuildRequest{Tag: tag, Dockerfile: dockerfile, Volume: true, Network: "none", MemoryMB: 256, NoCache: fresh}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, got.Digest)
		return got.Digest
	}
	file := "FROM " + base + "\nUSER 0:0\nLABEL ra-teste=" + id + "\nRUN cat /proc/sys/kernel/random/uuid > /sorteio"
	build(base, "FROM "+image+"\nLABEL versao=1", false)
	first := build(tag, file, false)
	if again := build(tag, file, false); again != first {
		t.Fatal("com o cache, a imagem devia ser a mesma")
	}
	if fresh := build(tag, file, true); fresh == first {
		t.Fatal("sem o cache, os passos precisam rodar de novo")
	}
	old := build(tag, file, false)
	build(base, "FROM "+image+"\nLABEL versao=2", false)
	if updated := build(tag, file, false); updated == old {
		t.Fatal("a imagem base nova precisa valer mesmo com o cache")
	}
}

// O Docker apaga por nome: com dois nomes no mesmo conteúdo, tirar um não tira o outro, e
// o último fica enquanto um container, mesmo parado, só o monta. É o que o registry não
// faz (TestKubernetesApagaAImagemDoRegistry). Mesmas variáveis de TestDockerReal.
func TestDockerApagaPorNomeDeVerdade(t *testing.T) {
	socket, image := os.Getenv("RA_TEST_DOCKER_SOCKET"), os.Getenv("RA_TEST_DOCKER_IMAGE")
	if socket == "" || image == "" {
		t.Skip("sem RA_TEST_DOCKER_SOCKET e RA_TEST_DOCKER_IMAGE")
	}
	ctx := context.Background()
	d, id := NewDockerSocket(socket), ids.Hex(4)
	first, second := "ra-teste-nomes:"+id+"-1", "ra-teste-nomes:"+id+"-2"
	var digests []string
	for _, tag := range []string{first, second} {
		got, err := d.BuildImage(ctx, BuildRequest{Tag: tag, Dockerfile: "FROM " + image + "\nLABEL ra-teste=" + id, Volume: true, Network: "none", MemoryMB: 256}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.RemoveImage(ctx, tag) })
		digests = append(digests, got.Digest)
	}
	if digests[0] != digests[1] {
		t.Fatal("com o cache, os dois nomes deviam ter o mesmo conteúdo")
	}
	container, err := d.createContainer(ctx, "", map[string]any{"Image": image, "HostConfig": map[string]any{"Mounts": mountImages(Spec{Agents: []AgentImage{{ID: "acme", Image: digests[0]}}}.imageMounts())}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Delete(ctx, container) })
	if err := d.RemoveImage(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got, err := d.ResolveImage(ctx, second); err != nil || got != digests[1] {
		t.Fatalf("o outro nome continua: %s %v", got, err)
	}
	if err := d.RemoveImage(ctx, second); !errors.Is(err, ErrInUse) {
		t.Fatalf("um container parado ainda monta a imagem: %v", err)
	}
}
