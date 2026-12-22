package relay

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
)

// newPlatformProxy repassa ao control plane as chamadas MCP e o git dos
// agentes, os pedidos de perfil e a renovação do agentd.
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
			path, query := protocol.PlatformMCPPath, ""
			switch r.In.URL.Path {
			case protocol.AgentProfilePath:
				path = protocol.PlatformProfilePath
			case protocol.AgentRenewPath:
				path = protocol.PlatformRenewPath
			}
			if repo, ok := strings.CutPrefix(r.In.URL.Path, protocol.AgentGitPath); ok {
				path, query = protocol.PlatformGitPath+repo, r.In.URL.RawQuery
			}
			r.Out.URL.Path, r.Out.URL.RawPath, r.Out.URL.RawQuery = path, "", query
			// O token do agente não segue adiante; o id da sandbox vem dele
			// (handlePlatform), então um valor enviado pelo agente é descartado.
			r.Out.Header.Set("Authorization", "Bearer "+s.cfg.APIToken)
			r.Out.Header.Del("Cookie")
			logging.Propagate(r.In.Context(), r.Out.Header)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.WarnContext(r.Context(), "control plane indisponível para o agente", "erro", err)
			writeError(w, http.StatusBadGateway, "platform_unavailable", "a plataforma não respondeu")
		},
	}, nil
}

// handlePlatform autentica o agente e encaminha a chamada em nome da sandbox dele.
func (s *Server) handlePlatform(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.identify(r)
	if !ok {
		// O git só envia a credencial depois deste cabeçalho.
		w.Header().Set("WWW-Authenticate", `Basic realm="remote-agents"`)
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	if s.platform == nil {
		writeError(w, http.StatusNotFound, "not_found", "ferramentas da plataforma desligadas")
		return
	}
	r.Header.Set(protocol.SandboxHeader, claims.SandboxID)
	s.platform.ServeHTTP(w, r)
}
