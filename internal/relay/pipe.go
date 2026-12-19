package relay

import (
	"context"
	"errors"

	"github.com/coder/websocket"
)

// pipe repassa frames entre a e b, nos dois sentidos e preservando o tipo do frame,
// até que os dois lados terminem. Quando um lado fecha, o outro é fechado de forma
// ordenada (com handshake), em vez de cancelar o contexto: na coder/websocket,
// cancelar o contexto de uma leitura derruba a conexão sem aviso ao par.
// Devolve nil quando o encerramento foi normal.
func pipe(ctx context.Context, a, b *websocket.Conn) error {
	errc := make(chan error, 2)
	go func() { errc <- forward(ctx, a, b) }()
	go func() { errc <- forward(ctx, b, a) }()

	first := <-errc
	<-errc
	if isNormalClose(first) {
		return nil
	}
	return first
}

// forward copia frames de src para dst; ao falhar, fecha a ponta oposta.
func forward(ctx context.Context, src, dst *websocket.Conn) error {
	for {
		typ, data, err := src.Read(ctx)
		if err != nil {
			dst.Close(websocket.StatusNormalClosure, "")
			return err
		}
		if err := dst.Write(ctx, typ, data); err != nil {
			src.Close(websocket.StatusNormalClosure, "")
			return err
		}
	}
}

// isNormalClose informa se err representa um fechamento esperado da conexão.
func isNormalClose(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return true
	}
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return true
	}
	return false
}
