package agentd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

// receiveFrom recebe um anexo de um Relay que envia o que send mandar.
func receiveFrom(t *testing.T, dir string, msg protocol.ControlMessage, send func(context.Context, *websocket.Conn)) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send(ctx, conn)
		_, _, _ = conn.Read(ctx) // até o outro lado terminar
	}))
	defer ts.Close()
	conn, _, err := websocket.Dial(ctx, wsBase(ts), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	return receiveUpload(ctx, conn, dir, msg)
}

func frames(parts ...string) func(context.Context, *websocket.Conn) {
	return func(ctx context.Context, conn *websocket.Conn) {
		for _, p := range parts {
			_ = conn.Write(ctx, websocket.MessageBinary, []byte(p))
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"`+protocol.TypeEOF+`"}`))
	}
}

func TestAnexoEmPartesEGravadoInteiro(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "anexos")
	path, err := receiveFrom(t, dir, protocol.NewOpenUpload("s", "", "notas.txt", 8), frames("bom ", "dia\n"))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "bom dia\n" {
		t.Fatalf("conteúdo: %q", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("permissão: %v", info.Mode())
	}
}

func TestAnexoQueNaoRespeitaOAnunciadoNaoFicaNoDisco(t *testing.T) {
	for name, send := range map[string]func(context.Context, *websocket.Conn){
		"maior que o anunciado": frames("mais que oito bytes"),
		"menor que o anunciado": frames("curto"),
		"controle desconhecido": func(ctx context.Context, conn *websocket.Conn) {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"outro"}`))
		},
	} {
		dir := t.TempDir()
		if _, err := receiveFrom(t, dir, protocol.NewOpenUpload("s", "", "notas.txt", 8), send); !errors.Is(err, ErrUploadRejected) {
			t.Errorf("%s: %v", name, err)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("%s: sobrou %v", name, left)
		}
	}
	dir := t.TempDir()
	_, err := receiveFrom(t, dir, protocol.NewOpenUpload("s", "", "notas.txt", 8), func(_ context.Context, conn *websocket.Conn) { conn.CloseNow() })
	if left, _ := os.ReadDir(dir); err == nil || len(left) != 0 {
		t.Errorf("conexão que cai no meio: %v, sobrou %v", err, left)
	}
}

func TestNomeDoAnexo(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, name := range []string{"", "../fora.txt", "a/b.txt"} {
		if _, _, err := createAttachment(dir, name, now); !errors.Is(err, ErrUploadRejected) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for i := range maxNameAttempts {
		f, path, err := createAttachment(dir, "a.txt", now)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		if want := filepath.Join(dir, "20260102-030405-1-a.txt"); i == 1 && path != want {
			t.Fatalf("o segundo no mesmo segundo ganha um contador: %s", path)
		}
	}
	if _, _, err := createAttachment(dir, "a.txt", now); !errors.Is(err, ErrUploadRejected) {
		t.Errorf("nomes esgotados: %v", err)
	}
	file := filepath.Join(dir, "20260102-030405-a.txt")
	if _, _, err := createAttachment(file, "a.txt", now); err == nil {
		t.Error("a pasta de anexos é um arquivo: deveria falhar")
	}
}
