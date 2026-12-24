package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// createsTogether cria duas sandboxes ao mesmo tempo e diz quantos containers o Docker chegou a
// criar juntos. Cada criação espera um pouco pela outra.
func createsTogether(t *testing.T, logins ...string) int {
	t.Helper()
	fake := newFakeDocker()
	var mu sync.Mutex
	inside, most, met := 0, 0, make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/create" {
			mu.Lock()
			if inside++; inside > most {
				if most = inside; most == len(logins) {
					close(met)
				}
			}
			mu.Unlock()
			select {
			case <-met:
			case <-time.After(200 * time.Millisecond):
			}
			defer func() {
				mu.Lock()
				inside--
				mu.Unlock()
			}()
		}
		fake.ServeHTTP(w, r)
	}))
	defer ts.Close()
	d := NewDockerHTTP(ts.URL, ts.Client())
	var all sync.WaitGroup
	for i, login := range logins {
		all.Go(func() {
			s := spec()
			s.SandboxID, s.LoginVolume = fmt.Sprintf("sbx-%d", i), login
			if _, err := d.Create(context.Background(), s); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	return most
}

// O Docker enche o volume vazio com o que a imagem tem ali, e falha se dois containers fazem
// isso juntos.
func TestSandboxesDaMesmaPessoaNaoEnchemOLoginJuntas(t *testing.T) {
	if n := createsTogether(t, "ra-home-u1", "ra-home-u1"); n != 1 {
		t.Errorf("com o mesmo login, uma de cada vez: %d juntas", n)
	}
	if n := createsTogether(t, "ra-home-u1", "ra-home-u2"); n != 2 {
		t.Errorf("pessoas diferentes não esperam uma pela outra: %d juntas", n)
	}
	if n := createsTogether(t, "", ""); n != 2 {
		t.Errorf("sem login, não há o que esperar: %d juntas", n)
	}
}
