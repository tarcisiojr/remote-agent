package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

func postJSON(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// O agentd declara ao conectar que separa os agentes de mesmo comando.
func TestAgentdDeclaraQueSeparaOsAgentes(t *testing.T) {
	srv, ts := startRelay(t)
	startAgent(t, srv, ts, newFakeSpawner())
	status, body := postJSON(t, ts.URL+"/v1/sandboxes/sbx-1/sessions", `{"name":"a","requires":["`+protocol.FeatureSessionAgent+`"]}`)
	if status != http.StatusCreated {
		t.Fatalf("sessão que exige o recurso: %d %s", status, body)
	}
}

func TestCriarEEncerrarSessaoPeloRelay(t *testing.T) {
	srv, ts := startRelay(t)
	sessions := startAgent(t, srv, ts, newFakeSpawner())

	status, body := postJSON(t, ts.URL+"/v1/sandboxes/sbx-1/sessions", `{"name":"fix-auth"}`)
	if status != http.StatusCreated || !strings.Contains(body, "fix-auth") {
		t.Fatalf("criar: %d %s", status, body)
	}
	status, body = postJSON(t, ts.URL+"/v1/sandboxes/sbx-1/sessions", `{"name":"fix-auth"}`)
	if status != http.StatusConflict {
		t.Fatalf("criar repetido: %d %s", status, body)
	}

	// Texto digitado numa sessão existente e numa inexistente.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions/fix-auth/input", strings.NewReader(`{"text":"continue"}`))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("input: %v %v", resp, err)
	}
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions/nao-existe/input", strings.NewReader(`{"text":"x"}`))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("input em sessão inexistente: %v %v", resp, err)
	}
	if len(sessions.inputs) != 1 || sessions.inputs[0] != "fix-auth:continue" {
		t.Fatalf("inputs = %v", sessions.inputs)
	}

	// O relatório periódico leva a sessão nova até a lista do Relay.
	waitFor(t, func() bool {
		list := srv.Hub().List()
		return len(list) == 1 && len(list[0].Sessions) == 2
	})

	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/v1/sandboxes/sbx-1/sessions/fix-auth", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("encerrar: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/v1/sandboxes/sbx-1/sessions/fix-auth", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("encerrar de novo: %d", resp.StatusCode)
	}
	waitFor(t, func() bool {
		names, _ := sessions.List(context.Background())
		return len(names) == 1
	})
}

func TestTerminalDeSessaoInexistenteEhRecusado(t *testing.T) {
	srv, ts := startRelay(t)
	startAgent(t, srv, ts, newFakeSpawner())
	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/sessions/nao-existe/terminal", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, _, err = conn.Read(ctx)
	if err == nil {
		t.Fatal("esperava o fechamento do terminal")
	}
}

func TestRelatorioIgnoraFalhaAoListar(t *testing.T) {
	srv, ts := startRelay(t)
	sessions := newFakeSessions("s1")
	sessions.listErr = errors.New("tmux indisponível")
	startAgentWith(t, srv, testConfig(t, ts), sessions, newFakeSpawner())
	time.Sleep(60 * time.Millisecond)
	if list := srv.Hub().List(); len(list) != 1 || len(list[0].Sessions) != 0 {
		t.Fatalf("sem relatório válido, a lista deveria ficar vazia: %+v", list)
	}
}

func TestErrorCode(t *testing.T) {
	tests := map[error]string{
		ErrSessionExists:          protocol.ErrCodeSessionExists,
		ErrSessionNotFound:        protocol.ErrCodeSessionNotFound,
		ErrInvalidSessionName:     protocol.ErrCodeInvalid,
		ErrAgentMissing:           protocol.ErrCodeInvalid,
		errors.New("qualquer um"): protocol.ErrCodeInternal,
	}
	for err, want := range tests {
		if got := errorCode(err); got != want {
			t.Errorf("errorCode(%v) = %q, esperado %q", err, got, want)
		}
	}
}

func uploadFile(t *testing.T, url string, body []byte) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestAnexoGravadoNaSandbox(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), newFakeSpawner())
	content := bytes.Repeat([]byte{0x89, 'P', 'N', 'G'}, 50_000)

	status, body := uploadFile(t, ts.URL+"/v1/sandboxes/sbx-1/uploads?name=print.png", content)
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, body)
	}
	var res struct{ Path string }
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(res.Path) != cfg.AttachmentsDir || !strings.HasSuffix(res.Path, "-print.png") {
		t.Fatalf("caminho inesperado: %s", res.Path)
	}
	got, err := os.ReadFile(res.Path)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("conteúdo gravado difere (%d bytes): %v", len(got), err)
	}
	info, _ := os.Stat(res.Path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("permissão do anexo = %v, esperado 0600", info.Mode().Perm())
	}
}

func TestCreateAttachmentNaoSobrescreve(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	f1, p1, err := createAttachment(dir, "a.txt", now)
	if err != nil {
		t.Fatal(err)
	}
	f1.Close()
	f2, p2, err := createAttachment(dir, "a.txt", now)
	if err != nil {
		t.Fatal(err)
	}
	f2.Close()
	if p1 == p2 || filepath.Base(p2) != "20261219-100000-1-a.txt" {
		t.Fatalf("caminhos: %s, %s", p1, p2)
	}
	if _, _, err := createAttachment(dir, "../fora.txt", now); !errors.Is(err, ErrUploadRejected) {
		t.Fatalf("nome com caminho deveria ser recusado: %v", err)
	}
	blocked := filepath.Join(dir, "arquivo")
	_ = os.WriteFile(blocked, nil, 0o600)
	if _, _, err := createAttachment(filepath.Join(blocked, "sub"), "a.txt", now); err == nil {
		t.Fatal("diretório impossível deveria falhar")
	}
}

func TestIsEOF(t *testing.T) {
	if !isEOF([]byte(`{"type":"eof"}`)) || isEOF([]byte(`{"type":"outro"}`)) || isEOF([]byte(`lixo`)) {
		t.Fatal("isEOF com resultado inesperado")
	}
}
