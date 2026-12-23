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
