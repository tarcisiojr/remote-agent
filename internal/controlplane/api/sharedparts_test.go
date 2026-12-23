package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

// files são os anexos da s1: "a.html", inteiro, e "grande.bin", que para depois do primeiro
// pedaço se stall está ligado.
type files struct {
	stall  atomic.Bool
	closed atomic.Int32
	err    atomic.Pointer[error]
}

const (
	page    = "<script>alert(1)</script>"
	bigFile = 20 << 20
)

func (l *liveSession) Attachments(context.Context, string, string, time.Time) ([]protocol.Attachment, error) {
	return []protocol.Attachment{{ID: "a.html", Name: "a.html", Size: int64(len(page))}}, nil
}

func (l *liveSession) OpenAttachment(ctx context.Context, _, _ string, _ time.Time, id string) (cp.AttachmentFile, error) {
	if failed := l.files.err.Load(); failed != nil {
		return cp.AttachmentFile{}, *failed
	}
	switch id {
	case "a.html":
		return cp.AttachmentFile{Body: &sandboxFile{Reader: strings.NewReader(page), files: &l.files}, Size: int64(len(page))}, nil
	case "grande.bin":
		first := io.Reader(bytes.NewReader(make([]byte, bigFile)))
		if l.files.stall.Load() {
			first = io.MultiReader(bytes.NewReader(make([]byte, downloadChunk)), waiting{ctx})
		}
		return cp.AttachmentFile{Body: &sandboxFile{Reader: first, files: &l.files}, Size: bigFile}, nil
	}
	return cp.AttachmentFile{}, cp.ErrNotFound
}

type sandboxFile struct {
	io.Reader
	files *files
}

func (f *sandboxFile) Close() error { f.files.closed.Add(1); return nil }

// waiting é a sandbox que demora: só responde quando a leitura é cancelada.
type waiting struct{ ctx context.Context }

func (w waiting) Read([]byte) (int, error) { <-w.ctx.Done(); return 0, w.ctx.Err() }

// partsScene é a sessão compartilhada com a Bia, com as duas partes abertas.
func partsScene(t *testing.T) (*sharedScene, string) {
	t.Helper()
	s := newSharedScene(t)
	s.svc.UseWorkspace(workspaceStub{})
	s.offer(cp.Sharing{Attachments: new(true)})
	id := s.invite()
	s.show(id, true, true, http.StatusNoContent)
	return s, id
}

func (s *sharedScene) offer(rules cp.Sharing) {
	s.t.Helper()
	if err := s.store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: rules}}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sharedScene) show(id string, changes, files bool, want int) string {
	s.t.Helper()
	body, _ := json.Marshal(sharing.AccessRequest{ShareID: id, Changes: &changes, Attachments: &files})
	return s.call(s.ana, http.MethodPut, "/sandboxes/sbx-1/sessions/s1/shares/access", string(body), want)
}

// download começa a baixar como a Bia.
func (s *sharedScene) download(id, file string) *http.Response {
	s.t.Helper()
	req, _ := http.NewRequestWithContext(testContext(s.t), http.MethodGet, s.ts.URL+"/api/v1/shared-sessions/"+id+"/attachments/"+file, nil)
	if file == "grande.bin" {
		req.Header.Set(streamed, "1")
	}
	resp, err := s.bia.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestPartesDoConvitePelaAPI(t *testing.T) {
	s := newSharedScene(t)
	s.svc.UseWorkspace(workspaceStub{})
	id := s.invite()
	base := "/shared-sessions/" + id
	for _, path := range []string{"/changes", "/changes?path=a.go", "/attachments", "/attachments/a.html"} {
		if got := s.call(s.bia, http.MethodGet, base+path, "", http.StatusForbidden); !strings.Contains(got, "access_not_given") {
			t.Errorf("%s, sem a permissão: %s", path, got)
		}
	}
	// Os anexos vêm desligados pela organização.
	if got := s.show(id, true, true, http.StatusForbidden); !strings.Contains(got, "access_not_offered") {
		t.Errorf("sem a política: %s", got)
	}
	s.offer(cp.Sharing{Attachments: new(true)})
	s.show(id, true, true, http.StatusNoContent)
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); !strings.Contains(got, `"canSeeChanges":true`) || !strings.Contains(got, `"canSeeAttachments":true`) {
		t.Errorf("recebidas: %s", got)
	}
	s.call(s.bia, http.MethodGet, base+"/changes", "", http.StatusOK)
	if got := s.call(s.bia, http.MethodGet, base+"/attachments", "", http.StatusOK); !strings.Contains(got, `"id":"a.html"`) {
		t.Errorf("anexos: %s", got)
	}
	s.call(s.bia, http.MethodGet, base+"/attachments/nao.txt", "", http.StatusNotFound)
	// Quem audita vê que houve o download, e não de qual arquivo.
	resp := s.download(id, "a.html")
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != page {
		t.Errorf("anexo: %q %v", body, err)
	}
	for name, want := range map[string]string{
		"Content-Type": "application/octet-stream", "Content-Disposition": "attachment; filename=a.html", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox", "Cache-Control": "no-store", "Cross-Origin-Resource-Policy": "same-origin",
	} {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if audit := s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK); !strings.Contains(audit, "session.attachment_download") || !strings.Contains(audit, "acesso=anexos") || strings.Contains(audit, "a.html") {
		t.Errorf("auditoria: %s", audit)
	}
	// Só leitura: as rotas do dono continuam fechadas, e as da convidada não aceitam mais nada.
	for _, call := range []string{"GET /sandboxes/sbx-1/changes", "POST /sandboxes/sbx-1/uploads?name=x&session=s1", "POST /sandboxes/sbx-1/previews"} {
		method, path, _ := strings.Cut(call, " ")
		s.call(s.bia, method, path, `{"port":3000}`, http.StatusNotFound)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		for _, path := range []string{"/changes", "/attachments", "/attachments/a.html"} {
			if status, got := do(t, s.bia, method, s.ts.URL+"/api/v1"+base+path, "{}", csrf); status != http.StatusMethodNotAllowed && status != http.StatusNotFound {
				t.Errorf("%s %s: %d %s", method, path, status, got)
			}
		}
	}
}

// O fim do acesso interrompe o download que já começou, com a sandbox parada ou com o
// navegador que não lê, e quem baixa vê uma falha, e não um arquivo curto.
func TestFimDoAcessoInterrompeODownload(t *testing.T) {
	for name, stall := range map[string]bool{"a sandbox demora": true, "o navegador não lê": false} {
		for how, end := range map[string]func(s *sharedScene, id string){
			"tirar a permissão": func(s *sharedScene, id string) { s.show(id, true, false, http.StatusNoContent) },
			"encerrar o convite": func(s *sharedScene, id string) {
				s.call(s.ana, http.MethodDelete, "/sandboxes/sbx-1/shares/"+id, "", http.StatusNoContent)
			},
		} {
			t.Run(name+", "+how, func(t *testing.T) {
				s, id := partsScene(t)
				s.live.files.stall.Store(stall)
				resp := s.download(id, "grande.bin")
				if _, err := io.ReadFull(resp.Body, make([]byte, 1<<10)); err != nil {
					t.Fatal(err)
				}
				end(s, id)
				for limit := time.Now().Add(5 * time.Second); s.live.files.closed.Load() == 0; time.Sleep(5 * time.Millisecond) {
					if time.Now().After(limit) {
						t.Fatal("o servidor continua lendo o anexo")
					}
				}
				if n, err := io.Copy(io.Discard, resp.Body); err == nil {
					t.Errorf("terminou bem depois de %d bytes", n)
				}
			})
		}
	}
}

func TestMotivoDeNaoLer(t *testing.T) {
	for want, c := range map[string]struct {
		err    error
		status int
	}{
		"access_ended":       {sharing.Revoked, http.StatusForbidden},
		"access_unconfirmed": {sharing.Unavailable, http.StatusServiceUnavailable},
		"too_many_reads":     {sharing.TooManyReads, http.StatusTooManyRequests},
	} {
		s, id := partsScene(t)
		s.live.files.err.Store(&c.err)
		rec := s.download(id, "a.html")
		_ = rec.Body.Close()
		if rec.StatusCode != http.StatusConflict { // o que a sandbox diz não vira motivo
			t.Errorf("%s: %d", want, rec.StatusCode)
		}
		w := httptest.NewRecorder()
		writeGuestError(w, c.err)
		if w.Code != c.status || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), c.err.Error()) {
			t.Errorf("%s: %d %s", want, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	writeGuestError(w, errors.Join(cp.ErrNotFound))
	if w.Code != http.StatusNotFound {
		t.Errorf("o resto segue a regra de sempre: %d", w.Code)
	}
}
