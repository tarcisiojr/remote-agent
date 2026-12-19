package relayclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListEProxy(t *testing.T) {
	var gotPath, gotAuth, gotCookie string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		if r.URL.Path == "/v1/sandboxes" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "sbx-1", "version": "dev"}}})
			return
		}
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusCreated)
	}))
	defer relay.Close()

	c, err := New(relay.URL+"/", "tok")
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.List(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != "sbx-1" || gotAuth != "Bearer tok" {
		t.Fatalf("List = %+v, %v, auth=%q", list, err, gotAuth)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-1/sessions", nil)
	req.Header.Set("Cookie", "ra_session=segredo")
	rec := httptest.NewRecorder()
	c.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || gotPath != "/v1/sandboxes/sbx-1/sessions" || gotAuth != "Bearer tok" || gotCookie != "" {
		t.Fatalf("proxy: %d path=%q auth=%q cookie=%q", rec.Code, gotPath, gotAuth, gotCookie)
	}
}

func TestErros(t *testing.T) {
	if _, err := New("sem-esquema", "t"); err == nil {
		t.Fatal("URL inválida deveria falhar")
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer down.Close()
	c, _ := New(down.URL, "t")
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("status de erro deveria falhar")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) }))
	defer bad.Close()
	c, _ = New(bad.URL, "t")
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("JSON inválido deveria falhar")
	}
	c, _ = New("http://127.0.0.1:1", "t")
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("Relay fora do ar deveria falhar")
	}
}
