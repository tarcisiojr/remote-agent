package api

import (
	"crypto/sha256"
	"encoding/hex"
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
	s.routes(mux,
		route{pattern: "GET /api/v1/themes", summary: "Lista os temas", handler: s.handleListThemes, action: cp.ManageThemes, list: &themeList, out: cp.Theme{}},
		route{
			pattern: "POST /api/v1/themes", summary: "Instala um tema", handler: s.handleInstallTheme, action: cp.ManageThemes,
			note: "O corpo é o manifesto do tema.", body: map[string]any{}, status: http.StatusCreated, out: installedTheme{},
		},
		route{pattern: "PUT /api/v1/themes/active", summary: "Ativa um tema para todos", handler: s.handleActivateTheme, action: cp.ManageThemes, body: themeChoice{}, needs: []string{"id"}},
		route{pattern: "GET /api/v1/themes/{id}/theme.css", summary: "Mostra o CSS de um tema", handler: s.handleThemeCSS, action: cp.ManageThemes, media: "text/css"},
		route{pattern: "DELETE /api/v1/themes/{id}", summary: "Apaga um tema", handler: s.handleDeleteTheme, action: cp.ManageThemes},
	)
}

type installedTheme struct {
	Theme   cp.Theme `json:"theme"`
	Ignored []string `json:"ignored"` // o que o manifesto trouxe e não vale
}

type themeChoice struct {
	ID string `json:"id"` // vazio volta ao tema padrão
}

// writeThemeCSS revalida o manifesto guardado: o CSS só sai do gerador.
func (s *Server) writeThemeCSS(w http.ResponseWriter, r *http.Request, t cp.Theme) {
	css := s.themes.CSS(t)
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
	t, err := s.themes.Active(r.Context())
	if err != nil {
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
	t, err := s.themes.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	s.writeThemeCSS(w, r, t)
}

func (s *Server) handleListThemes(w http.ResponseWriter, r *http.Request) {
	list, err := s.themes.List(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, themeList, list)
}

func (s *Server) handleInstallTheme(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themes.MaxManifestSize+1))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "o manifesto é grande demais")
		return
	}
	t, ignored, err := s.themes.Install(r.Context(), UserFrom(r), raw)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if ignored == nil {
		ignored = []string{}
	}
	writeJSON(w, http.StatusCreated, installedTheme{t, ignored})
}

// handleActivateTheme troca o tema de todos; id vazio volta ao padrão.
func (s *Server) handleActivateTheme(w http.ResponseWriter, r *http.Request) {
	var body themeChoice
	if !DecodeJSON(w, r, &body) {
		return
	}
	if err := s.themes.Activate(r.Context(), UserFrom(r), body.ID); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteTheme(w http.ResponseWriter, r *http.Request) {
	if err := s.themes.Delete(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
