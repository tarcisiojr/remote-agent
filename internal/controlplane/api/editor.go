package api

import (
	"net/http"
	"strings"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/editor"
)

// editorState é o que a página da sessão mostra do editor.
type editorState struct {
	// Allowed e Seconds são as regras: se o editor pode ser usado, e por quanto tempo.
	Allowed  cp.Toggle       `json:"allowed"`
	Seconds  cp.Setting      `json:"seconds"`
	Limit    int             `json:"limit"`
	Accesses []editor.Access `json:"accesses"`
}

type editorExchange struct {
	Code string `json:"code"`
	// Device é o sistema da máquina, como "linux/amd64".
	Device string `json:"device,omitempty"`
}

// editorRoutes expõe o acesso pelo editor. As três primeiras são de quem está no navegador, e
// nenhuma aceita token de API. As outras são do ra-editor, com o código ou a credencial dele.
func (s *Server) editorRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/sandboxes/{id}/editor", summary: "Mostra os editores ligados à sandbox", handler: s.handleEditors,
			note: "Só para quem é dono da sandbox. Diz também se as regras deixam usar o editor.", out: editorState{},
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/editor", summary: "Cria o código que liga um editor à sandbox", handler: s.handleEditorCode,
			note: "Só para quem é dono da sandbox, com ela ligada. O código serve uma vez, em até 5 minutos, e substitui o que ainda não foi usado.", status: http.StatusCreated, out: editor.Code{},
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/editor/{accessId}", summary: "Encerra um acesso de editor e derruba as conexões dele", handler: s.handleEndEditor},
		route{
			pattern: "POST /api/v1/editor/access", summary: "Troca o código pela credencial do editor", handler: s.program(s.handleEditorAccess), ownLogin: true,
			note: "É o `ra-editor` que chama, sem login: vale o código. A credencial só abre a sandbox do código.", body: editorExchange{}, needs: []string{"code"}, status: http.StatusCreated, out: editor.Credential{},
		},
		route{
			pattern: "DELETE /api/v1/editor/access", summary: "Encerra o acesso da credencial", handler: s.program(s.handleLeaveEditor), ownLogin: true,
			note: "É o `ra-editor` que chama, com a credencial em `Authorization: Bearer`.",
		},
		route{
			pattern: "GET /api/v1/editor/connect", summary: "Liga o editor ao servidor SSH da sandbox", handler: s.program(s.handleEditorConnect), ownLogin: true,
			note: "WebSocket com o SSH em quadros binários. É o `ra-editor` que chama, com a credencial em `Authorization: Bearer`.", status: http.StatusSwitchingProtocols,
		},
	)
}

// program atende o ra-editor, que não tem o login da pessoa. Um token de API também não entra.
func (s *Server) program(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.refusedToken(w, r) {
			next(w, r)
		}
	}
}

func (s *Server) handleEditors(w http.ResponseWriter, r *http.Request) {
	user, id := UserFrom(r), r.PathValue("id")
	list, err := s.editor.List(r.Context(), user, id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	sb, err := s.svc.Get(r.Context(), user, cp.ConnectEditor, id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	p, err := s.svc.PolicyFor(r.Context(), sb.TeamID)
	respond(w, http.StatusOK)(editorState{Allowed: p.Sandbox.Editor, Seconds: p.Sandbox.EditorSeconds, Limit: editor.MaxAccesses, Accesses: list}, err)
}

func (s *Server) handleEditorCode(w http.ResponseWriter, r *http.Request) {
	code, err := s.editor.NewCode(r.Context(), UserFrom(r), loginFrom(r).ID, r.PathValue("id"))
	respond(w, http.StatusCreated)(code, err)
}

func (s *Server) handleEndEditor(w http.ResponseWriter, r *http.Request) {
	if err := s.editor.End(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("accessId")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEditorAccess(w http.ResponseWriter, r *http.Request) {
	var req editorExchange
	if !DecodeJSON(w, r, &req) {
		return
	}
	credential, err := s.editor.Exchange(r.Context(), req.Code, req.Device)
	respond(w, http.StatusCreated)(credential, err)
}

func (s *Server) handleLeaveEditor(w http.ResponseWriter, r *http.Request) {
	if err := s.editor.Leave(editorToken(r)); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func editorToken(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

// handleEditorConnect responde a recusa antes de abrir o WebSocket, para o programa dizer o
// motivo à pessoa.
func (s *Server) handleEditorConnect(w http.ResponseWriter, r *http.Request) {
	if !isWebSocket(r) {
		writeError(w, http.StatusUpgradeRequired, "websocket_required", "esta rota só atende WebSocket")
		return
	}
	session, err := s.editor.Open(r.Context(), editorToken(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	client, err := websocket.Accept(w, r, nil) // recusa outra origem: um site não tem o que fazer aqui
	if err != nil {
		session.Drop()
		return
	}
	defer client.CloseNow()
	session.Carry(r.Context(), client)
}
