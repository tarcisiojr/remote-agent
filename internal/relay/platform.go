package relay

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"remote-agents/internal/agenttoken"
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
			case protocol.AgentVariablesPath:
				path = protocol.PlatformVariablesPath
			case protocol.AgentRenewPath:
				path = protocol.PlatformRenewPath
			}
			if id, ok := strings.CutPrefix(r.In.URL.Path, protocol.AgentMCPServersPath); ok {
				path = protocol.PlatformMCPServersPath + id
			}
			if repo, ok := strings.CutPrefix(r.In.URL.Path, protocol.AgentGitPath); ok {
				path, query = protocol.PlatformGitPath+repo, r.In.URL.RawQuery
				setGitSession(r)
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

// setGitSession informa a sessão do agente que chamou o git, que só tem o
// usuário da credencial para dizê-la. Sem ela, a chamada veio de fora das
// sessões: do próprio agentd ou de um shell aberto na sandbox. O editor no navegador não fala
// por uma sessão do agente, diga o que disser.
func setGitSession(r *httputil.ProxyRequest) {
	r.Out.Header.Del(protocol.SessionHeader)
	if r.In.Header.Get(protocol.EditorHeader) != "" {
		return
	}
	user, _, _ := r.In.BasicAuth()
	if session, ok := strings.CutPrefix(user, protocol.GitSessionPrefix); ok && protocol.ValidID(session) {
		r.Out.Header.Set(protocol.SessionHeader, session)
	}
}

// handlePlatform autentica o agente e encaminha a chamada em nome da sandbox dele. O editor no
// navegador só passa no git, e em nome próprio: é o control plane que sabe de que sandbox ele é.
func (s *Server) handlePlatform(w http.ResponseWriter, r *http.Request) {
	claims, err := s.identify(r)
	editor := err == nil && claims.Kind == agenttoken.Editor
	if editor && !strings.HasPrefix(r.URL.Path, protocol.AgentGitPath) {
		err = errDenied
	}
	if err != nil {
		if errors.Is(err, errDenied) {
			// O git só envia a credencial depois deste cabeçalho.
			w.Header().Set("WWW-Authenticate", `Basic realm="remote-agents"`)
		}
		refuse(w, err)
		return
	}
	if s.platform == nil {
		writeError(w, http.StatusNotFound, "not_found", "ferramentas da plataforma desligadas")
		return
	}
	r.Header.Set(protocol.SandboxHeader, claims.SandboxID)
	r.Header.Del(protocol.EditorHeader)
	if editor {
		r.Header.Set(protocol.EditorHeader, claims.SandboxID)
	}
	if r.URL.Path == protocol.AgentVariablesPath || r.URL.Path == protocol.AgentProfilePath {
		s.ask(w, r, claims)
		return
	}
	s.platform.ServeHTTP(w, r)
}
