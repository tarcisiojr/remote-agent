package provider

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

var digestA, digestB = "sha256:" + strings.Repeat("a", 64), "sha256:" + strings.Repeat("b", 64)

// A tag pode ter sido movida por outro build: só o digest que saiu deste vale.
func TestDockerResolveAImagemEAUsaPeloDigest(t *testing.T) {
	reply := `{"Id":"` + digestA + `"}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/remote-agents/blueprint-a:1/json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(ts.Close)
	d, ctx := NewDockerHTTP(ts.URL, ts.Client()), t.Context()
	if got, err := d.ResolveImage(ctx, "remote-agents/blueprint-a:1"); err != nil || got != digestA {
		t.Fatalf("digest: %q %v", got, err)
	}
	if _, err := d.ResolveImage(ctx, digestB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("imagem que não está aqui: %v", err)
	}
	reply = `{"Id":"abc"}`
	if _, err := d.ResolveImage(ctx, "remote-agents/blueprint-a:1"); err == nil {
		t.Fatal("digest ilegível")
	}
	if got := d.ImageRef("remote-agents/blueprint-a:1", digestA); got != digestA {
		t.Fatalf("referência: %s", got)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("disco cheio") }

func TestConstroiAImagemNaRedeDasSandboxes(t *testing.T) {
	fake := newFakeDocker()
	status, output := http.StatusOK, `{"stream":"Step 1/1\n"}{"status":"Pulling"}{"aux":{"ID":"`+digestA+`"}}`
	var query url.Values
	var dockerfile string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/build" {
			fake.ServeHTTP(w, r)
			return
		}
		query = r.URL.Query()
		tr := tar.NewReader(r.Body)
		if h, err := tr.Next(); err == nil && h.Name == "Dockerfile" {
			data, _ := io.ReadAll(tr)
			dockerfile = string(data)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, output)
	}))
	t.Cleanup(ts.Close)
	d := NewDockerHTTP(ts.URL, ts.Client())
	req := BuildRequest{Tag: "bp:1", Dockerfile: "FROM base", Network: "sbx", Proxy: "http://egress:3128", MemoryMB: 1}
	var built Built
	build := func(log io.Writer) (err error) {
		built, err = d.BuildImage(context.Background(), req, log)
		return err
	}

	var log strings.Builder
	if err := build(&log); err != nil || log.String() != "Step 1/1\nPulling\n" || dockerfile != "FROM base" || built.Digest != digestA {
		t.Fatalf("build: %v %q %q", err, log.String(), dockerfile)
	}
	var args map[string]string
	_ = json.Unmarshal([]byte(query["buildargs"][0]), &args)
	if query["networkmode"][0] != "sbx" || query["t"][0] != "bp:1" || query["memory"][0] != "1048576" || args["https_proxy"] != req.Proxy {
		t.Fatalf("opções: %v", query)
	}
	if _, set := query["nocache"]; set {
		t.Fatalf("o build de blueprint aproveita o cache: %v", query)
	}
	check := fake.bodies["POST /containers/create"]
	if check["Image"] != digestA || check["HostConfig"].(map[string]any)["NetworkMode"] != "none" {
		t.Fatalf("conferência: %v", check)
	}

	if err := build(brokenWriter{}); err == nil {
		t.Error("falha ao gravar o log")
	}
	fake.exitCode = 1
	if err := build(io.Discard); err == nil || !strings.Contains(err.Error(), "imagem base") {
		t.Errorf("imagem que não serve: %v", err)
	}
	fake.failPath = "POST /containers/create"
	if err := build(io.Discard); err == nil {
		t.Error("falha ao conferir")
	}
	fake.failPath = ""
	req.Volume, req.NoCache = true, true
	if err := build(io.Discard); err != nil || !fake.has("POST /images/prune") || query.Get("nocache") != "1" {
		t.Errorf("a imagem de um agente não roda para ser conferida, sai sem cache, e a etapa intermediária sai: %v %v", err, query)
	}
	fake.failPath = "POST /images/prune"
	if err := build(io.Discard); err == nil {
		t.Error("falha ao apagar a etapa intermediária")
	}
	req.Volume = false
	for _, out := range []string{`{"error":"apt falhou"}`, `{`, `{"stream":"Successfully built"}`, `{"aux":{"ID":"abc"}}`} {
		output = out
		if err := build(io.Discard); err == nil {
			t.Errorf("saída %q deveria falhar", out)
		}
	}
	status, output = http.StatusBadRequest, `{"message":"dockerfile parse error"}`
	if err := build(io.Discard); err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Errorf("recusa do Docker: %v", err)
	}
	ts.Close()
	if err := build(io.Discard); err == nil {
		t.Error("Docker fora do ar")
	}
	if _, err := NewDockerHTTP("://", http.DefaultClient).BuildImage(context.Background(), req, io.Discard); err == nil {
		t.Error("endereço inválido")
	}
}

func TestApagaImagemSemUso(t *testing.T) {
	status := http.StatusOK
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/images/remote-agents/blueprint-a:1" || r.URL.RawQuery != "" {
			t.Errorf("chamada: %s %s", r.Method, r.URL)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "[]")
	}))
	t.Cleanup(ts.Close)
	d := NewDockerHTTP(ts.URL, ts.Client())
	for code, want := range map[int]error{http.StatusOK: nil, http.StatusConflict: ErrInUse, http.StatusNotFound: ErrNotFound} {
		status = code
		if err := d.RemoveImage(context.Background(), "remote-agents/blueprint-a:1"); !errors.Is(err, want) {
			t.Errorf("%d: %v", code, err)
		}
	}
}

// Outro build no mesmo Docker pode apagar uma imagem no meio da varredura (404) ou
// estar varrendo (409); com a imagem pronta, só o primeiro caso ainda é uma falha.
func TestLimpezaDaEtapaComOutroBuildAoMesmoTempo(t *testing.T) {
	for _, c := range []struct {
		status, misses int
		ok             bool
	}{
		{http.StatusNotFound, 1, true},
		{http.StatusNotFound, pruneAttempts, false},
		{http.StatusConflict, 1, true},
		{http.StatusConflict, pruneAttempts, true},
	} {
		prunes := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/images/prune" {
				if prunes++; prunes <= c.misses {
					w.WriteHeader(c.status)
				}
				return
			}
			_, _ = io.WriteString(w, `{"aux":{"ID":"`+digestA+`"}}`)
		}))
		t.Cleanup(ts.Close)
		_, err := NewDockerHTTP(ts.URL, ts.Client()).BuildImage(context.Background(),
			BuildRequest{Tag: "agente:1", Dockerfile: "FROM base", Volume: true}, io.Discard)
		if (err == nil) != c.ok || prunes != min(c.misses+1, pruneAttempts) {
			t.Errorf("%d respostas %d: %v depois de %d tentativas", c.misses, c.status, err, prunes)
		}
	}
}

// A limpeza apaga as etapas de todas as instalações da instância: feita com outra
// ainda rodando, tira as camadas dela no meio do build.
func TestLimpezaEsperaAUltimaInstalacao(t *testing.T) {
	var mu sync.Mutex
	building, prunes := 0, 0
	arrived, release := make(chan struct{}, 2), map[string]chan struct{}{"rapida:1": make(chan struct{}), "lenta:1": make(chan struct{})}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/images/prune" {
			if prunes++; building > 0 {
				t.Errorf("limpeza com %d instalação em andamento", building)
			}
			return
		}
		building++
		mu.Unlock()
		arrived <- struct{}{}
		<-release[r.URL.Query().Get("t")]
		mu.Lock()
		building--
		if r.URL.Query().Get("t") == "lenta:1" {
			_, _ = io.WriteString(w, `{"error":"a instalação falhou"}`)
			return
		}
		_, _ = io.WriteString(w, `{"aux":{"ID":"`+digestA+`"}}`)
	}))
	t.Cleanup(ts.Close)
	d := NewDockerHTTP(ts.URL, ts.Client())
	install := func(tag string) chan error {
		done := make(chan error, 1)
		go func() {
			_, err := d.BuildImage(context.Background(), BuildRequest{Tag: tag, Dockerfile: "FROM base", Volume: true}, io.Discard)
			done <- err
		}()
		<-arrived
		return done
	}
	quick, slow := install("rapida:1"), install("lenta:1")
	close(release["rapida:1"])
	if err := <-quick; err != nil {
		t.Error(err)
	}
	close(release["lenta:1"])
	if err := <-slow; err == nil {
		t.Error("a instalação que falhou precisa dizer")
	}
	if prunes != 1 {
		t.Errorf("%d limpezas; a última instalação limpa, mesmo se falhou", prunes)
	}
}
