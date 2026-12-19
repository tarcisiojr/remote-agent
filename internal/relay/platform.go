package relay

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"

	"remote-agents/internal/protocol"
)

// newPlatformProxy repassa as chamadas MCP dos agentes ao control plane.
func (s *Server) newPlatformProxy(raw string) (http.Handler, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, fmt.Errorf("relay: URL do control plane inválida: %q", raw)
	}
	if s.cfg.APIToken == "" {
		return nil, fmt.Errorf("relay: as chamadas ao control plane exigem o token interno")
	}
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.URL.Path, r.Out.URL.RawPath, r.Out.URL.RawQuery = protocol.PlatformMCPPath, "", ""
			// O token do agente não segue adiante; o id da sandbox vem dele
			// (handlePlatform), então um valor enviado pelo agente é descartado.
			r.Out.Header.Set("Authorization", "Bearer "+s.cfg.APIToken)
			r.Out.Header.Del("Cookie")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			s.log.Warn("control plane indisponível para o agente", "erro", err)
			writeError(w, http.StatusBadGateway, "platform_unavailable", "a plataforma não respondeu")
		},
	}, nil
}

// handlePlatform autentica o agente e encaminha a chamada em nome da sandbox dele.
func (s *Server) handlePlatform(w http.ResponseWriter, r *http.Request) {
	id, ok := s.agentSandbox(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	if s.platform == nil {
		writeError(w, http.StatusNotFound, "not_found", "ferramentas da plataforma desligadas")
		return
	}
	r.Header.Set(protocol.SandboxHeader, id)
	s.platform.ServeHTTP(w, r)
}
