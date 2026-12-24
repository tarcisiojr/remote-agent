package relay

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// Quem fecha a página no meio do pedido não derruba a conexão da sandbox, que é de todos.
func TestDesistirDoPedidoNaoDerrubaASandbox(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	go func() {
		for {
			if _, _, err := s.control.Read(s.ctx); err != nil {
				return
			}
		}
	}()
	agent, err := s.srv.hub.agent("sbx-1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 500 {
		ctx, cancel := context.WithCancel(s.ctx)
		go func() {
			time.Sleep(time.Duration(i%50) * time.Microsecond)
			cancel()
		}()
		msg := protocol.NewOpenTerminal("0123456789abcdef0123456789abcdef", "s1", 80, 24)
		if _, err := s.srv.hub.requestStream(ctx, "sbx-1", msg); err == nil {
			s.srv.hub.cancelStream(msg.StreamID)
		}
		<-ctx.Done()
	}
	if err := wsjson.Write(s.ctx, agent.conn, protocol.ControlMessage{}); err != nil {
		t.Errorf("a conexão da sandbox caiu: %v, %v", err, websocket.CloseStatus(err))
	}
}
