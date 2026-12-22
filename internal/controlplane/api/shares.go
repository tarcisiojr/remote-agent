package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

// Como o servidor fecha a tela de quem acompanha. O texto do fechamento diz o
// motivo.
const (
	// closeAccessEnded é o acesso que acabou: a interface não reconecta.
	closeAccessEnded websocket.StatusCode = 4403
	// closeSessionEnded é a sessão que acabou.
	closeSessionEnded websocket.StatusCode = protocol.StatusSessionNotFound
)

const (
	// viewerReadLimit é o maior frame aceito de quem acompanha, que não tem o que
	// enviar.
	viewerReadLimit = 4 << 10
	// viewerPing descobre quem sumiu sem fechar, para a presença não mentir.
	viewerPing = 30 * time.Second
	// viewerWrite é quanto se espera por um navegador que não lê.
	viewerWrite = 10 * time.Second
)

// shareRoutes expõe os convites para acompanhar uma sessão. Nenhuma aceita token
// de API: quem compartilha e quem vê é uma pessoa no navegador.
func (s *Server) shareRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/sandboxes/{id}/sessions/{name}/shares", summary: "Mostra com quem a sessão está compartilhada", handler: s.handleShares,
			note: "Só para quem é dono da sandbox. Traz também o que a política deixa oferecer.", out: sharing.Overview{},
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/sessions/{name}/shares", summary: "Convida uma pessoa ou um time para acompanhar a sessão", handler: s.handleShare,
			note: "Informe `email` ou `teamId`. Quem recebe vê a tela ao vivo e não digita. Convidar de novo troca o prazo.",
			body: sharing.Request{}, needs: []string{"seconds"}, status: http.StatusCreated, out: sharesBody{},
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/sessions/{name}/shares", summary: "Para de compartilhar a sessão com todos", handler: s.handleStopSharing},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/shares/{shareId}", summary: "Encerra um convite e derruba quem estava vendo por ele", handler: s.handleStopSharing},
		route{pattern: "GET /api/v1/shared-sessions", summary: "Lista as sessões que outras pessoas compartilharam com você", handler: s.handleSharedSessions, list: &sharedList, out: sharing.Received{}},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/terminal", summary: "Acompanha a sessão, só para ver", handler: s.handleWatchSession,
			note:   "WebSocket: a origem do navegador é conferida, e o que ele enviar é descartado. Fecha com 4403 quando o acesso acaba e com 4404 quando a sessão acaba, com o motivo no texto.",
			status: http.StatusSwitchingProtocols,
		},
	)
}

// sharesBody são os convites feitos por um pedido: ao time, um por pessoa.
type sharesBody struct {
	Shares []sharing.Share `json:"shares"`
}

func (s *Server) handleShares(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.sharing.Overview(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name")))
}

func (s *Server) handleShare(w http.ResponseWriter, r *http.Request) {
	var req sharing.Request
	if !DecodeJSON(w, r, &req) {
		return
	}
	made, err := s.sharing.Share(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name"), req)
	respond(w, http.StatusCreated)(sharesBody{made}, err)
}

func (s *Server) handleStopSharing(w http.ResponseWriter, r *http.Request) {
	which := cp.ShareFilter{ID: r.PathValue("shareId"), Session: r.PathValue("name")}
	if err := s.sharing.Stop(r.Context(), UserFrom(r), r.PathValue("id"), which); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSharedSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.sharing.Received(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, sharedList, list)
}

// handleWatchSession liga o navegador de quem foi convidado à tela da sessão. A
// sandbox e a sessão vêm do convite, nunca do pedido.
func (s *Server) handleWatchSession(w http.ResponseWriter, r *http.Request) {
	login, err := r.Cookie(sessionCookie)
	if err != nil { // User já o exigiu
		writeDomainError(w, cp.ErrNotFound)
		return
	}
	watch, err := s.sharing.Open(r.Context(), UserFrom(r), r.PathValue("id"), func(ctx context.Context) error {
		_, err := s.sessions.User(ctx, login.Value)
		return err
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	defer watch.Close()
	if !isWebSocket(r) {
		writeError(w, http.StatusUpgradeRequired, "upgrade_required", "esta rota é um WebSocket")
		return
	}
	screen, err := s.relay.Watch(watch, watch.SandboxID, watch.Session)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	defer screen.CloseNow()
	// User já conferiu a origem.
	viewer, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake de quem acompanha recusado", "erro", err)
		return
	}
	defer viewer.CloseNow()
	viewer.SetReadLimit(viewerReadLimit)
	// O contexto do pedido só acaba depois do fechamento: cancelá-lo antes
	// derrubaria a conexão sem o motivo.
	ctx, gone := context.WithCancel(r.Context())
	defer gone()
	code, why := s.show(ctx, watch, viewer, screen)
	viewer.Close(code, why)
}

// writeWatchError repassa a recusa do Relay que a pessoa pode entender.
func writeWatchError(w http.ResponseWriter, err error) {
	var refused interface{ HTTPStatus() int }
	if errors.As(err, &refused) && refused.HTTPStatus() == http.StatusConflict {
		writeError(w, http.StatusConflict, "watch_unsupported", "a sandbox é de antes do acompanhamento de sessões; peça ao dono para abrir uma nova")
		return
	}
	writeError(w, http.StatusBadGateway, "relay_error", "a sandbox não está respondendo; tente de novo")
}

// show copia a tela para quem vê até um dos lados acabar, e diz como fechar.
// Nada vai no outro sentido: o que o navegador manda só mostra que ele está lá.
func (s *Server) show(ctx context.Context, watch *sharing.Watch, viewer, screen *websocket.Conn) (websocket.StatusCode, string) {
	seeing, stop := context.WithCancelCause(watch)
	defer stop(nil)
	go func() {
		defer stop(context.Canceled)
		for {
			if _, _, err := viewer.Read(ctx); err != nil {
				return
			}
		}
	}()
	go func() {
		tick := time.NewTicker(viewerPing)
		defer tick.Stop()
		for {
			select {
			case <-seeing.Done():
				return
			case <-tick.C:
			}
			ping, done := context.WithTimeout(ctx, viewerWrite)
			err := viewer.Ping(ping)
			done()
			if err != nil {
				stop(context.Canceled)
				return
			}
		}
	}()
	for {
		typ, data, err := screen.Read(seeing)
		if err != nil && seeing.Err() == nil {
			return s.screenEnded(ctx, watch, err)
		}
		if err != nil || seeing.Err() != nil {
			break
		}
		write, done := context.WithTimeout(ctx, viewerWrite)
		err = viewer.Write(write, typ, data)
		done()
		if err != nil {
			break
		}
	}
	switch why, ended := errors.AsType[sharing.Reason](context.Cause(watch)); {
	case !ended:
		return websocket.StatusNormalClosure, ""
	case why == sharing.Unavailable:
		return websocket.StatusTryAgainLater, string(why)
	case why == sharing.SessionEnded:
		return closeSessionEnded, string(why)
	default:
		return closeAccessEnded, string(why)
	}
}

// screenEnded trata o fim que veio da sandbox. A sessão que acabou leva os
// convites dela; a conexão que caiu, não.
func (s *Server) screenEnded(ctx context.Context, watch *sharing.Watch, err error) (websocket.StatusCode, string) {
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, protocol.StatusSessionNotFound:
		if err := s.sharing.EndSession(ctx, watch.SandboxID, watch.Session); err != nil {
			s.log.WarnContext(ctx, "os convites da sessão encerrada não foram apagados", "sandbox", watch.SandboxID, "erro", err)
		}
		return closeSessionEnded, string(sharing.SessionEnded)
	}
	return websocket.StatusTryAgainLater, "A conexão com a sandbox caiu."
}
