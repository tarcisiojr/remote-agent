package relay

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo decide quem digita numa sessão quando o dono dá o controle a outra
// pessoa. Só aqui passam as teclas dos dois: a do dono corta a outra antes de seguir.

// ownerPing é de quanto em quanto tempo, com alguém conduzindo, se confere que o dono
// continua do outro lado, e quanto se espera a resposta. Um computador que dormiu não
// fecha a conexão.
const ownerPing = 10 * time.Second

// driverEnd é por que o Relay cortou quem conduz: o código com que a conexão fecha.
type driverEnd websocket.StatusCode

func (e driverEnd) Error() string {
	if websocket.StatusCode(e) == protocol.StatusOwnerTyped {
		return "o dono digitou"
	}
	return "o dono saiu"
}

// seatKey é uma sessão de uma sandbox.
type seatKey struct{ sandbox, session string }

// seat é quem está numa sessão: as telas do dono e quem conduz.
type seat struct {
	owners map[*websocket.Conn]bool
	driver *driver
}

// driver é a conexão de quem conduz.
type driver struct {
	cancel context.CancelCauseFunc
	mu     sync.Mutex // uma tecla por vez; quem corta espera a que está passando
	ctx    context.Context
}

// send passa uma tecla, se ninguém cortou. O contexto do corte interrompe a que travou.
func (d *driver) send(agent *websocket.Conn, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx.Err() != nil {
		return context.Cause(d.ctx)
	}
	return agent.Write(d.ctx, websocket.MessageBinary, data)
}

// cut acaba com a condução. Quando volta, nenhuma tecla passa mais.
func (d *driver) cut(why error) {
	d.cancel(why)
	d.mu.Lock()
	defer d.mu.Unlock()
}

// seats são as sessões com alguém. O valor zero está pronto para uso.
type seats struct {
	mu sync.Mutex
	at map[seatKey]*seat
}

// sit registra uma tela do dono. leave a esquece e, se era a última, corta quem conduz.
func (s *seats) sit(key seatKey, conn *websocket.Conn) (leave func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at == nil {
		s.at = map[seatKey]*seat{}
	}
	if s.at[key] == nil {
		s.at[key] = &seat{owners: map[*websocket.Conn]bool{}}
	}
	s.at[key].owners[conn] = true
	return func() {
		s.mu.Lock()
		here := s.at[key]
		delete(here.owners, conn)
		var alone *driver
		if len(here.owners) == 0 {
			alone = here.driver
			delete(s.at, key)
		}
		s.mu.Unlock()
		if alone != nil {
			alone.cut(driverEnd(protocol.StatusOwnerLeft))
		}
	}
}

// typed corta quem conduz a sessão, porque o dono digitou.
func (s *seats) typed(key seatKey) {
	s.mu.Lock()
	var d *driver
	if here := s.at[key]; here != nil {
		d, here.driver = here.driver, nil
	}
	s.mu.Unlock()
	if d != nil {
		d.cut(driverEnd(protocol.StatusOwnerTyped))
	}
}

// drive põe alguém no controle, no lugar de quem estivesse. false se o dono não está.
func (s *seats) drive(key seatKey, d *driver) bool {
	s.mu.Lock()
	here := s.at[key]
	if here == nil {
		s.mu.Unlock()
		return false
	}
	old := here.driver
	here.driver = d
	s.mu.Unlock()
	if old != nil {
		old.cut(context.Canceled)
	}
	return true
}

// leave tira d do controle, se ainda é ele.
func (s *seats) leave(key seatKey, d *driver) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if here := s.at[key]; here != nil && here.driver == d {
		here.driver = nil
	}
}

func (s *seats) owners(key seatKey) []*websocket.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*websocket.Conn
	if here := s.at[key]; here != nil {
		for conn := range here.owners {
			out = append(out, conn)
		}
	}
	return out
}

// count diz quantas telas o dono tem em cada sessão da sandbox.
func (s *seats) count(sandboxID string) map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for key, here := range s.at {
		if key.sandbox == sandboxID {
			out[key.session] = len(here.owners)
		}
	}
	return out
}

// handleDrive liga à sessão a pessoa que o dono deixou no controle. Quem decide se ela
// pode é o control plane, o único que chama esta rota; o Relay cuida do que só ele vê:
// o dono estar na sessão, e digitar.
func (s *Server) handleDrive(w http.ResponseWriter, r *http.Request) {
	sandboxID, session, name := r.PathValue("id"), r.PathValue("name"), r.URL.Query().Get("driver")
	streamID := ids.Hex(16)
	msg := protocol.NewDriveTerminal(streamID, session, name)
	if err := msg.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "sessão ou nome de quem conduz inválido")
		return
	}
	if !s.requires(w, sandboxID, protocol.FeatureDrive) {
		return
	}
	key := seatKey{sandboxID, session}
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	d := &driver{ctx: ctx, cancel: cancel}
	if !s.seats.drive(key, d) {
		writeError(w, http.StatusConflict, codeOwnerAway, "o dono não está com a sessão aberta")
		return
	}
	defer s.seats.leave(key, d)

	viewer, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake de quem conduz recusado", "erro", err)
		return
	}
	defer viewer.CloseNow()
	viewer.SetReadLimit(streamReadLimit)
	// O contexto do pedido, e não o do corte: cancelá-lo derrubaria a conexão sem o motivo.
	defer func() {
		if end, ok := context.Cause(ctx).(driverEnd); ok {
			viewer.Close(websocket.StatusCode(end), "")
		}
	}()

	ps, err := s.hub.requestStream(ctx, sandboxID, msg)
	if err != nil {
		if ctx.Err() == nil {
			viewer.Close(websocket.StatusTryAgainLater, "sandbox indisponível")
		}
		return
	}
	defer s.hub.cancelStream(streamID)
	defer close(ps.abandoned)
	agent, err := s.awaitStream(ctx, ps)
	if err != nil {
		if ctx.Err() == nil {
			viewer.Close(websocket.StatusTryAgainLater, "a sandbox não respondeu a tempo")
		}
		return
	}
	defer close(agent.done)

	s.terminals.Add(1)
	defer s.terminals.Add(-1)
	s.log.InfoContext(r.Context(), "condução aberta", "sandbox", sandboxID, "sessao", session)
	go s.checkOwner(ctx, key)
	err = s.showDriver(r.Context(), d, viewer, agent.conn)
	s.log.InfoContext(r.Context(), "condução encerrada", "sandbox", sandboxID, "sessao", session, "motivo", err)
}

// showDriver copia a tela para quem conduz e as teclas dele para a sessão, até um dos
// lados acabar ou alguém cortar. Um frame de texto mudaria o tamanho da tela, que é do
// dono: não passa.
func (s *Server) showDriver(ctx context.Context, d *driver, viewer, agent *websocket.Conn) error {
	go func() {
		for {
			typ, data, err := viewer.Read(ctx)
			if err == nil && typ == websocket.MessageBinary {
				err = d.send(agent, data)
			}
			if err != nil {
				d.cancel(err)
				return
			}
		}
	}()
	for {
		typ, data, err := agent.Read(d.ctx)
		if d.ctx.Err() != nil {
			return context.Cause(d.ctx)
		}
		if err != nil {
			code := websocket.CloseStatus(err)
			switch code {
			case websocket.StatusNormalClosure, protocol.StatusSessionNotFound:
			default: // caiu sem se despedir, ou o tmux não abriu
				code = websocket.StatusTryAgainLater
			}
			viewer.Close(code, "")
			return err
		}
		if err := viewer.Write(ctx, typ, data); err != nil {
			return err
		}
	}
}

// checkOwner derruba as telas do dono que não respondem, enquanto alguém conduz: sem
// nenhuma, o controle cai.
func (s *Server) checkOwner(ctx context.Context, key seatKey) {
	tick := time.NewTicker(s.cfg.OwnerPing)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for _, conn := range s.seats.owners(key) {
			go func() {
				ping, done := context.WithTimeout(ctx, s.cfg.OwnerPing)
				defer done()
				if conn.Ping(ping) != nil && ctx.Err() == nil {
					_ = conn.CloseNow()
				}
			}()
		}
	}
}
