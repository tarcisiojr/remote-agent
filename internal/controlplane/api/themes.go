package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/themes"
)

// Themes instala, pré-visualiza e ativa os temas da empresa.
type Themes struct{}

// Register adiciona as rotas. O tema ativo é público: a tela de login o usa.
func (Themes) Register(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("GET /api/theme.css", s.handleActiveThemeCSS)
	mux.HandleFunc("GET /api/branding", s.handleBranding)
	mux.Handle("GET /api/v1/themes", s.User(s.Admin(s.handleListThemes)))
	mux.Handle("POST /api/v1/themes", s.User(s.Admin(s.handleInstallTheme)))
	mux.Handle("PUT /api/v1/themes/active", s.User(s.Admin(s.handleActivateTheme)))
	mux.Handle("GET /api/v1/themes/{id}/theme.css", s.User(s.Admin(s.handleThemeCSS)))
	mux.Handle("DELETE /api/v1/themes/{id}", s.User(s.Admin(s.handleDeleteTheme)))
}

// writeThemeCSS revalida o manifesto guardado: o CSS só sai do gerador.
func (s *Server) writeThemeCSS(w http.ResponseWriter, r *http.Request, t cp.Theme) {
	css := ""
	if len(t.Manifest) > 0 {
		parsed, err := themes.Parse(t.Manifest)
		if err != nil {
			s.log.Error("tema guardado não passa mais na validação; usando o padrão", "tema", t.ID, "erro", err)
		} else {
			css = parsed.CSS()
		}
	}
	sum := sha256.Sum256([]byte(css))
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = io.WriteString(w, css)
}

// activeTheme devolve o tema ativo; o valor zero é o tema padrão.
func (s *Server) activeTheme(w http.ResponseWriter, r *http.Request) (cp.Theme, bool) {
	t, err := s.store.ActiveTheme(r.Context())
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		writeDomainError(w, err)
		return cp.Theme{}, false
	}
	return t, true
}

func (s *Server) handleActiveThemeCSS(w http.ResponseWriter, r *http.Request) {
	if t, ok := s.activeTheme(w, r); ok {
		s.writeThemeCSS(w, r, t)
	}
}

func (s *Server) handleBranding(w http.ResponseWriter, r *http.Request) {
	if t, ok := s.activeTheme(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]string{"productName": t.ProductName})
	}
}

func (s *Server) handleThemeCSS(w http.ResponseWriter, r *http.Request) {
	t, err := s.store.GetTheme(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	s.writeThemeCSS(w, r, t)
}

func (s *Server) handleListThemes(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListThemes(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) handleInstallTheme(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themes.MaxManifestSize+1))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "o manifesto é grande demais")
		return
	}
	parsed, err := themes.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_theme", err.Error())
		return
	}
	id := make([]byte, 4)
	if _, err := rand.Read(id); err != nil {
		writeDomainError(w, err)
		return
	}
	user := UserFrom(r)
	t := cp.Theme{
		ID: "thm-" + hex.EncodeToString(id), Name: parsed.Name, Title: parsed.Title, Version: parsed.Version,
		ProductName: parsed.ProductName, Manifest: raw, CreatedBy: user.ID, CreatedAt: s.now().UTC(),
	}
	if err := s.store.CreateTheme(r.Context(), t); err != nil {
		writeDomainError(w, err)
		return
	}
	s.svc.Audit(r.Context(), user, "theme.install", t.ID, t.Name+" "+t.Version)
	ignored := parsed.Ignored
	if ignored == nil {
		ignored = []string{}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"theme": t, "ignored": ignored})
}

// handleActivateTheme troca o tema de todos; id vazio volta ao padrão.
func (s *Server) handleActivateTheme(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	if err := s.store.ActivateTheme(r.Context(), body.ID); err != nil {
		writeDomainError(w, err)
		return
	}
	s.svc.Audit(r.Context(), UserFrom(r), "theme.activate", body.ID, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteTheme(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteTheme(r.Context(), id); err != nil {
		writeDomainError(w, err)
		return
	}
	s.svc.Audit(r.Context(), UserFrom(r), "theme.delete", id, "")
	w.WriteHeader(http.StatusNoContent)
}
