package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestRegistroEmJSONComONumeroDoPedido(t *testing.T) {
	var out bytes.Buffer
	log, err := New(&out, env(map[string]string{FormatEnv: "json", LevelEnv: "warn"}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithRequestID(context.Background(), "p-1")
	log.InfoContext(ctx, "abaixo do nível")
	log.With("sandbox", "sbx-1").WarnContext(ctx, "falhou", "erro", errors.New("sem espaço"))
	var line map[string]any
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatalf("uma linha de JSON: %v em %q", err, out.String())
	}
	for key, want := range map[string]any{"msg": "falhou", "level": "WARN", "pedido": "p-1", "sandbox": "sbx-1", "erro": "sem espaço"} {
		if line[key] != want {
			t.Errorf("%s = %v, esperava %v", key, line[key], want)
		}
	}
}

func TestPadraoETextoNoNivelInfo(t *testing.T) {
	var out bytes.Buffer
	log, err := New(&out, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	log.Debug("detalhe")
	log.WithGroup("g").Info("subiu", "porta", 1)
	if got := out.String(); strings.Contains(got, "detalhe") || strings.Contains(got, "pedido") || !strings.Contains(got, "msg=subiu g.porta=1") {
		t.Fatalf("saída: %q", got)
	}
}

func TestNiveisEValoresInvalidos(t *testing.T) {
	for raw, want := range map[string]slog.Level{"debug": slog.LevelDebug, "INFO": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError} {
		log, err := New(&bytes.Buffer{}, env(map[string]string{LevelEnv: raw, FormatEnv: "text"}))
		if err != nil || !log.Enabled(context.Background(), want) || log.Enabled(context.Background(), want-1) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for name, value := range map[string]string{LevelEnv: "tudo", FormatEnv: "xml"} {
		var out bytes.Buffer
		log, err := New(&out, env(map[string]string{name: value}))
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: %v", name, value, err)
		}
		// Mesmo assim serve, para registrar o próprio erro.
		if log.Info("x"); out.Len() == 0 {
			t.Errorf("%s inválido deixou o registro mudo", name)
		}
	}
}

func TestCredenciaisNaoVaoParaOsRegistros(t *testing.T) {
	secret := strings.Repeat("exemplo-", 3) + "0"
	for _, text := range []string{
		"clonando https://oauth2:" + secret + "@git.example.com/a/b",
		`Post "https://chat.example.com/v1/spaces?key=` + secret + `&token=` + secret + `": EOF`,
		"cabeçalho Authorization: Bearer " + secret,
		"Basic " + secret,
		"token glpat-" + secret + " recusado",
		"token rat_" + secret + " recusado",
		"segredo whsec_" + secret,
		"ghp_" + strings.ReplaceAll(secret, "-", ""),
	} {
		var out bytes.Buffer
		log, _ := New(&out, env(nil))
		log.Warn(text, "erro", errors.New(text), "texto", text)
		if strings.Contains(out.String(), secret) || strings.Contains(out.String(), strings.ReplaceAll(secret, "-", "")) {
			t.Errorf("vazou: %s", out.String())
		}
	}
	plain := "GET https://git.example.com/a/b?page=2: 404, basic auth ligado"
	if got := Redact(plain); got != plain {
		t.Errorf("texto sem segredo mudou: %q", got)
	}
}

func TestNumeroDoPedido(t *testing.T) {
	const mine = "0b9f1b1e-6f0a-4f5e-9c3b-2f8f0f1f2a3b"
	var got string
	h := Identify(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = RequestID(r.Context()) }))
	for sent, same := range map[string]bool{mine: true, "": false, "x\nmsg=forjada": false, mine + "0": false} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set(RequestIDHeader, sent)
		h.ServeHTTP(httptest.NewRecorder(), r)
		if !uuidPattern.MatchString(got) || (got == mine) != same {
			t.Errorf("enviado %q, usado %q", sent, got)
		}
	}
	header := http.Header{}
	Propagate(context.Background(), header)
	if len(header) != 0 {
		t.Errorf("fora de um pedido nada segue: %v", header)
	}
	Propagate(WithRequestID(context.Background(), mine), header)
	if header.Get(RequestIDHeader) != mine {
		t.Errorf("cabeçalho: %v", header)
	}
}
