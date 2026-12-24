package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/controlplane/recordings"
	"remote-agents/internal/controlplane/sharing"
)

const recordingPath = "/sandboxes/sbx-1/sessions/s1/recording"

// record começa a gravar como a Ana e devolve o id e a ponta da sandbox.
func (s *sharedScene) record() (id string, screen *websocket.Conn) {
	s.t.Helper()
	var made recordings.Recording
	_ = json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, recordingPath, "", http.StatusCreated)), &made)
	screen = <-s.screens
	s.t.Cleanup(func() { screen.CloseNow() })
	return made.ID, screen
}

func (s *sharedScene) allowRecording() {
	s.t.Helper()
	s.call(s.ops, http.MethodPut, "/organization", `{"name":"Acme","policy":{"recording":{"enabled":true}}}`, http.StatusOK)
}

func (s *sharedScene) hears(viewer *websocket.Conn, want string) {
	s.t.Helper()
	if typ, got, err := viewer.Read(testContext(s.t)); err != nil || typ != websocket.MessageText || string(got) != want {
		s.t.Fatalf("esperava %s: %q %v", want, got, err)
	}
}

func TestGravarPelaAPI(t *testing.T) {
	s := newSharedScene(t)
	s.call(s.ana, http.MethodPost, recordingPath, "", http.StatusForbidden) // de fábrica
	s.allowRecording()
	viewer, watched := s.open(s.invite())
	_ = watched.Write(testContext(t), websocket.MessageBinary, []byte("antes"))
	if _, got, err := viewer.Read(testContext(t)); err != nil || string(got) != "antes" {
		t.Fatalf("%q %v", got, err)
	}
	id, screen := s.record()
	s.hears(viewer, `{"type":"recording","on":true}`)
	s.call(s.ana, http.MethodPost, recordingPath, "", http.StatusConflict)
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); !strings.Contains(got, `"recording":true`) {
		t.Errorf("quem acompanha não sabe pela lista: %s", got)
	}
	if got := s.call(s.ana, http.MethodGet, "/sandboxes/sbx-1", "", http.StatusOK); !strings.Contains(got, `"recording":true`) {
		t.Errorf("a dona não sabe pela sandbox: %s", got)
	}
	if err := screen.Write(testContext(t), websocket.MessageBinary, []byte("conversa \x1b]52;c;eA==\x07fim")); err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(20 * time.Second); strings.Contains(s.call(s.ana, http.MethodGet, recordingPath, "", http.StatusOK), `"bytes":0`) && time.Now().Before(limit); {
		time.Sleep(50 * time.Millisecond)
	}
	s.call(s.ana, http.MethodDelete, recordingPath, "", http.StatusNoContent)
	s.hears(viewer, `{"type":"recording","on":false}`)
	s.call(s.ana, http.MethodDelete, recordingPath, "", http.StatusConflict)

	for path, disposition := range map[string]string{"/content": "", "/download": "attachment"} {
		resp, err := s.ana.Get(s.ts.URL + "/api/v1/recordings/" + id + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		h := resp.Header
		if resp.StatusCode != http.StatusOK || h.Get("Content-Type") != "application/x-asciicast" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") ||
			h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Disposition"), disposition) || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", path, resp.StatusCode, h)
		}
		if got := s.call(s.ana, http.MethodGet, "/recordings/"+id+path, "", http.StatusOK); !strings.Contains(got, `"o","conversa fim"]`) {
			t.Errorf("%s: %s", path, got)
		}
		// Quem acompanhou não ganha a gravação, nem quem administra.
		s.call(s.bia, http.MethodGet, "/recordings/"+id+path, "", http.StatusNotFound)
		s.call(s.ops, http.MethodGet, "/recordings/"+id+path, "", http.StatusNotFound)
	}
	if got := s.call(s.ana, http.MethodGet, "/recordings", "", http.StatusOK); !strings.Contains(got, id) || !strings.Contains(got, `"end":"stopped"`) {
		t.Errorf("a lista da dona: %s", got)
	}
	for _, c := range []*http.Client{s.bia, s.ops} {
		if got := s.call(c, http.MethodGet, "/recordings", "", http.StatusOK); strings.Contains(got, id) {
			t.Errorf("a gravação na lista de outra pessoa: %s", got)
		}
		s.call(c, http.MethodDelete, "/recordings/"+id, "", http.StatusNotFound)
		s.call(c, http.MethodGet, recordingPath, "", http.StatusNotFound)
	}
	if got := s.call(s.ops, http.MethodGet, "/organization/recordings", "", http.StatusOK); !strings.Contains(got, "ana@x.com") || strings.Contains(got, "sbx-1") || strings.Contains(got, "Loja") || strings.Contains(got, id) {
		t.Errorf("para quem administra: %s", got)
	}
	s.call(s.ana, http.MethodGet, "/organization/recordings", "", http.StatusForbidden)

	// Um pedaço que não abre corta a conexão, e não vira uma gravação menor.
	s.call(s.ana, http.MethodDelete, "/recordings/"+id, "", http.StatusNoContent)
	s.call(s.ana, http.MethodGet, "/recordings/"+id+"/content", "", http.StatusNotFound)
	if audit := s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK); strings.Contains(audit, "conversa") || !strings.Contains(audit, "recording.download") {
		t.Errorf("auditoria: %s", audit)
	}
}

// Quem abre a sessão já gravada é avisado antes da primeira tela, e a gravação que não pode
// avisar alguém o desconecta.
func TestAvisoAntesDaPrimeiraTela(t *testing.T) {
	s := newSharedScene(t)
	s.allowRecording()
	share := s.invite()
	s.record()
	viewer, screen := s.open(share)
	_ = screen.Write(testContext(t), websocket.MessageBinary, []byte("tela"))
	s.hears(viewer, `{"type":"recording","on":true}`)
	if _, got, err := viewer.Read(testContext(t)); err != nil || string(got) != "tela" {
		t.Errorf("%q %v", got, err)
	}
	// Encerrar a sessão para a gravação, e a regra que muda também.
	s.call(s.ops, http.MethodPut, "/organization", `{"name":"Acme","policy":{"recording":{"enabled":false}}}`, http.StatusOK)
	s.hears(viewer, `{"type":"recording","on":false}`)
	if got := s.call(s.ana, http.MethodGet, recordingPath, "", http.StatusOK); !strings.Contains(got, `"end":"not_allowed"`) {
		t.Errorf("a regra desligada não parou a gravação: %s", got)
	}
	if untold, _ := closeFor(sharing.NotTold); untold == closeAccessEnded {
		t.Error("quem não foi avisado precisa poder abrir de novo")
	}
}

// Uma página de antes do aviso o ignoraria: só vê a sessão, ou a conduz, enquanto ela não é
// gravada.
func TestPaginaAntigaSaiDaSessaoGravada(t *testing.T) {
	s, share, _ := newDrivable(t)
	s.call(s.ops, http.MethodPut, "/organization", `{"name":"Acme","policy":{"maintainersEdit":false,"sharing":{"drive":true},"recording":{"enabled":true}}}`, http.StatusOK)
	s.give(share, http.StatusOK)
	for _, channel := range []string{"terminal", "control"} {
		old, _, err := websocket.Dial(testContext(t), s.ts.URL+"/api/v1/shared-sessions/"+share+"/"+channel, &websocket.DialOptions{HTTPClient: s.bia, HTTPHeader: http.Header{"Origin": {localUI}}})
		if err != nil {
			t.Fatal(err)
		}
		defer old.CloseNow()
		screen := <-s.screens
		defer screen.CloseNow()
		_ = screen.Write(testContext(t), websocket.MessageBinary, []byte("tela"))
		if _, got, err := old.Read(testContext(t)); err != nil || string(got) != "tela" {
			t.Fatalf("%s: %q %v", channel, got, err)
		}
		s.record()
		s.closed(old, closeAccessEnded, string(sharing.OldPage))
		s.call(s.ana, http.MethodDelete, recordingPath, "", http.StatusNoContent)
	}
}
