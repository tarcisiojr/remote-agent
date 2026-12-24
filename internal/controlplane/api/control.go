package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/coder/websocket"

	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

// driverReadLimit é o maior frame de quem conduz: uma colagem vem inteira num só.
const driverReadLimit = 1 << 20

// controlRoutes expõe o controle de uma sessão compartilhada: o dono o dá e o retoma, e
// quem o recebeu digita. Nenhuma aceita token de API.
func (s *Server) controlRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "POST /api/v1/sandboxes/{id}/shares/{shareId}/control", summary: "Dá a quem acompanha o controle da sessão, ou renova o prazo", handler: s.handleGiveControl,
			note: "Quem conduz digita com a conta, os segredos e as permissões de quem é dono da sandbox. Vem desligado: a organização o liga em `sharing.drive`. Uma pessoa por vez na sandbox, e só com o dono e ela na sessão. Responde 403 `drive_not_allowed` se a política não deixa, e 409 com `drive_taken`, `owner_away`, `guest_away`, `sandbox_outdated` (a sandbox é de antes deste recurso), `platform_updating` (o Relay ainda é de uma versão anterior: tente em alguns minutos) ou `session_unconfirmed`. O controle acaba se quem é dono passa `sharing.driveIdleSeconds` sem usar a plataforma: `POST /me/login/activity` conta como uso.",
			body: sharing.ControlRequest{}, needs: []string{"seconds"}, out: sharing.Control{},
		},
		route{
			pattern: "DELETE /api/v1/sandboxes/{id}/shares/{shareId}/control", summary: "Retoma o controle da sessão", handler: s.handleTakeControl,
			note: "Corta quem digitava na hora. O que já chegou à sessão não se desfaz. A pessoa continua acompanhando. Digitar no terminal faz o mesmo.",
		},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/control", summary: "Conduz a sessão que o dono deixou no seu controle", handler: s.handleDriveSession,
			note:   "WebSocket: a origem do navegador é conferida, e os frames binários são as teclas. Os de texto são descartados. Fecha com 4410 quando só o controle acaba, e com os códigos de quem acompanha nos outros casos, com o motivo no texto.",
			status: http.StatusSwitchingProtocols,
		},
		route{pattern: "DELETE /api/v1/shared-sessions/{id}/control", summary: "Devolve o controle da sessão ao dono", handler: s.handleReturnControl},
	)
}

func (s *Server) handleGiveControl(w http.ResponseWriter, r *http.Request) {
	var req sharing.ControlRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusOK)(s.sharing.GiveControl(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("shareId"), req))
}

func (s *Server) handleTakeControl(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.sharing.TakeControl(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("shareId")))
}

func (s *Server) handleReturnControl(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.sharing.ReturnControl(r.Context(), UserFrom(r), r.PathValue("id")))
}

// relayEnds é o que as recusas do Relay dizem do controle.
var relayEnds = map[string]sharing.Reason{
	sharing.OwnerAway: sharing.OwnerLeft, "owner_typed": sharing.ControlTaken, sharing.SandboxOutdated: sharing.ControlOutdated,
}

// handleDriveSession liga o navegador de quem conduz à sessão. Como em
// handleWatchSession, a sandbox e a sessão vêm do convite.
func (s *Server) handleDriveSession(w http.ResponseWriter, r *http.Request) {
	signedIn := s.signedIn(r)
	user := UserFrom(r)
	drive, err := s.sharing.OpenDrive(r.Context(), user, r.PathValue("id"), signedIn)
	if err == nil {
		defer drive.Close()
	}
	viewer, ok := s.acceptGuest(w, r, driverReadLimit, err)
	if !ok {
		return
	}
	defer viewer.CloseNow()
	ctx, gone := context.WithCancel(r.Context())
	defer gone()
	screen, err := s.relay.Drive(drive, drive.SandboxID, drive.Session, drive.ID(), authorship.DriverName(user.Name))
	if err != nil {
		if why, ended := errors.AsType[sharing.Reason](context.Cause(drive)); ended {
			viewer.Close(closeFor(why))
			return
		}
		var refused interface{ ErrorCode() string }
		if errors.As(err, &refused) {
			// Só o controle acaba: a pessoa volta a ver a sessão, com o motivo.
			if why, ok := relayEnds[refused.ErrorCode()]; ok {
				drive.Ended(why)
				viewer.Close(closeFor(why))
				return
			}
			// Sem código, é a rota que o Relay de uma versão anterior não tem. O controle
			// continua: a pessoa volta a ver e pode assumir de novo.
			var status interface{ HTTPStatus() int }
			if refused.ErrorCode() == "" && errors.As(err, &status) && status.HTTPStatus() == http.StatusNotFound {
				viewer.Close(closeControlEnded, "A plataforma está sendo atualizada. Tente em alguns minutos.")
				return
			}
		}
		viewer.Close(watchRefused(err))
		return
	}
	defer screen.CloseNow()
	viewer.Close(s.show(ctx, guest{
		Watch: drive.Watch, opened: drive.Started, understands: understandsRecording(r),
		typed: func(data []byte) error {
			return drive.Type(data, func(ctx context.Context) error {
				ctx, done := context.WithTimeout(ctx, viewerWrite)
				defer done()
				return screen.Write(ctx, websocket.MessageBinary, data)
			})
		},
		ended: func(ctx context.Context, watch *sharing.Watch, err error) (websocket.StatusCode, string) {
			why := sharing.ControlTaken
			switch websocket.CloseStatus(err) {
			case protocol.StatusOwnerTyped:
			case protocol.StatusOwnerLeft:
				why = sharing.OwnerLeft
			default:
				return s.screenEnded(ctx, watch, err)
			}
			drive.Ended(why)
			return closeFor(why)
		},
	}, viewer, screen))
}
