package api

import (
	"context"
	"encoding/json"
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
	// closeUnsupported é a sandbox de antes deste recurso: tentar de novo não
	// adianta.
	closeUnsupported websocket.StatusCode = 4409
	// closeControlEnded é o controle que acabou, com o convite em vigor: quem conduzia
	// volta a só ver.
	closeControlEnded websocket.StatusCode = 4410
	// closeFull é gente ou janela demais: tentar sozinha não adianta, alguém
	// precisa sair.
	closeFull websocket.StatusCode = 4429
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
			note: "Só para quem é dono da sandbox. Traz também o que a política deixa oferecer e as sugestões que esperam resposta.", out: sharing.Overview{},
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/sessions/{name}/shares", summary: "Convida uma pessoa ou um time para acompanhar a sessão", handler: s.handleShare,
			note: "Informe `email` ou `teamId`. Quem recebe vê a tela ao vivo e não digita; com `level` igual a `suggest`, também escreve sugestões, que só chegam ao agente se o dono aceitar. Sem `level`, só vê. O convite ao time não alcança quem administra a plataforma, que só entra convidado pelo e-mail. Convidar de novo troca o prazo e o nível. `seconds` só pode faltar com o `email` de quem já tem um convite em vigor: o prazo fica como está.",
			body: sharing.Request{}, status: http.StatusCreated, out: sharesBody{},
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/sessions/{name}/shares", summary: "Para de compartilhar a sessão com todos", handler: s.handleStopSharing},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/shares/{shareId}", summary: "Encerra um convite e derruba quem estava vendo por ele", handler: s.handleStopSharing},
		route{pattern: "GET /api/v1/shared-sessions", summary: "Lista as sessões que outras pessoas compartilharam com você", handler: s.handleSharedSessions, list: &sharedList, out: sharing.Received{}},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/terminal", summary: "Acompanha a sessão, só para ver", handler: s.handleWatchSession,
			note:   "WebSocket: a origem do navegador é conferida, e o que ele enviar é descartado. Fecha com 4403 quando o acesso acaba, 4404 quando a sessão acaba, 4409 se a sandbox é antiga demais e 4429 se já há gente ou janela demais, com o motivo no texto.",
			status: http.StatusSwitchingProtocols,
		},
	)
	s.partRoutes(mux)
	s.suggestionRoutes(mux)
	s.controlRoutes(mux)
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
	signedIn := s.signedIn(r)
	watch, err := s.sharing.Open(r.Context(), UserFrom(r), r.PathValue("id"), signedIn)
	if err == nil {
		defer watch.Close()
	}
	viewer, ok := s.acceptGuest(w, r, viewerReadLimit, err)
	if !ok {
		return
	}
	defer viewer.CloseNow()
	// O contexto do pedido só acaba depois do fechamento: cancelá-lo antes
	// derrubaria a conexão sem o motivo.
	ctx, gone := context.WithCancel(r.Context())
	defer gone()
	screen, err := s.relay.Watch(watch, watch.SandboxID, watch.Session)
	if err != nil {
		if why, ended := errors.AsType[sharing.Reason](context.Cause(watch)); ended { // acabou enquanto abria
			viewer.Close(closeFor(why))
			return
		}
		viewer.Close(watchRefused(err))
		return
	}
	defer screen.CloseNow()
	viewer.Close(s.show(ctx, guest{Watch: watch, opened: watch.Opened, ended: s.screenEnded, understands: understandsRecording(r)}, viewer, screen))
}

// signedIn devolve como conferir se o login do pedido ainda vale.
func (s *Server) signedIn(r *http.Request) func(context.Context) error {
	user, login := UserFrom(r), loginFrom(r)
	return func(ctx context.Context) error { return s.sessions.Check(ctx, user.ID, login.ID) }
}

// acceptGuest aceita o WebSocket de quem foi convidado. err é o que impediu de abrir a
// sessão: o convite que não existe responde como tal, e o que não dá agora fecha a
// conexão com o motivo.
func (s *Server) acceptGuest(w http.ResponseWriter, r *http.Request, limit int64, err error) (viewer *websocket.Conn, ok bool) {
	notNow, invited := errors.AsType[sharing.Reason](err)
	if err != nil && !invited {
		writeDomainError(w, err)
		return nil, false
	}
	if !isWebSocket(r) {
		writeError(w, http.StatusUpgradeRequired, "upgrade_required", "esta rota é um WebSocket")
		return nil, false
	}
	// User já conferiu a origem.
	viewer, err = websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake de quem acompanha recusado", "erro", err)
		return nil, false
	}
	viewer.SetReadLimit(limit)
	// Só depois de aceitar: a página não lê a resposta de um WebSocket recusado, e
	// tentaria de novo sem saber por que não abriu.
	if invited {
		viewer.Close(closeFor(notNow))
		return nil, false
	}
	return viewer, true
}

// watchRefused diz como fechar quando o Relay não abriu a tela.
func watchRefused(err error) (websocket.StatusCode, string) {
	var refused interface{ HTTPStatus() int }
	if errors.As(err, &refused) && refused.HTTPStatus() == http.StatusConflict {
		return closeUnsupported, "A sandbox é de antes deste recurso. Peça uma sessão em uma sandbox nova."
	}
	return websocket.StatusTryAgainLater, "A sandbox não está respondendo."
}

// guest é quem está na sessão de outra pessoa.
type guest struct {
	*sharing.Watch
	// opened diz que a tela apareceu, e ended, como fechar quando o fim vem da sandbox.
	opened func()
	ended  func(ctx context.Context, watch *sharing.Watch, err error) (websocket.StatusCode, string)
	// typed recebe as teclas de quem conduz. Sem ele, o que o navegador manda só mostra
	// que a pessoa está lá.
	typed func(data []byte) error
	// understands diz que a página mostra o aviso da gravação.
	understands bool
}

// understandsRecording é a página dizer, ao abrir, que mostra o aviso da gravação.
func understandsRecording(r *http.Request) bool { return r.URL.Query().Get("notices") == "recording" }

// show copia a tela para quem vê até um dos lados acabar, e diz como fechar.
func (s *Server) show(ctx context.Context, watch guest, viewer, screen *websocket.Conn) (websocket.StatusCode, string) {
	seeing, stop := context.WithCancelCause(watch)
	defer stop(nil)
	// Antes da primeira tela: ninguém vê uma sessão gravada sem saber.
	if err := s.sharing.Listen(watch.Watch, watch.understands, func(on bool) error {
		notice, _ := json.Marshal(protocol.RecordingControl{Type: protocol.ControlRecording, On: on}) // não falha
		write, done := context.WithTimeout(ctx, viewerWrite)
		defer done()
		return viewer.Write(write, websocket.MessageText, notice)
	}); err != nil {
		why, _ := errors.AsType[sharing.Reason](err)
		return closeFor(why)
	}
	go func() {
		defer stop(context.Canceled)
		for {
			typ, data, err := viewer.Read(ctx)
			if err != nil {
				return
			}
			// Uma tecla que não passou não fecha nada: o fim do controle, ou o da tela,
			// chega com o motivo.
			if watch.typed != nil && typ == websocket.MessageBinary && watch.typed(data) != nil {
				watch.typed = nil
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
			return watch.ended(ctx, watch.Watch, err)
		}
		if err != nil || seeing.Err() != nil {
			break
		}
		watch.opened()
		write, done := context.WithTimeout(ctx, viewerWrite)
		err = viewer.Write(write, typ, data)
		done()
		if err != nil {
			break
		}
	}
	if why, ended := errors.AsType[sharing.Reason](context.Cause(watch)); ended {
		return closeFor(why)
	}
	return websocket.StatusNormalClosure, ""
}

// closeFor diz como fechar pelo motivo.
func closeFor(why sharing.Reason) (websocket.StatusCode, string) {
	if why.OnlyControl() {
		return closeControlEnded, string(why)
	}
	switch why {
	case sharing.Unavailable, sharing.NotTold:
		return websocket.StatusTryAgainLater, string(why)
	case sharing.SessionEnded:
		return closeSessionEnded, string(why)
	case sharing.TooManyWindows, sharing.Full:
		return closeFull, string(why)
	}
	return closeAccessEnded, string(why)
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
