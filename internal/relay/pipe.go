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
// Devolve nil quando o encerramento foi normal. from, se houver, acompanha
// a ponta a.
func pipe(ctx context.Context, a, b *websocket.Conn, from *tap) error {
	errc := make(chan error, 2)
	go func() { errc <- forward(ctx, a, b, from) }()
	go func() { errc <- forward(ctx, b, a, nil) }()

	first := <-errc
	<-errc
	if isNormalClose(first) {
		return nil
	}
	return first
}

// tap acompanha o que vem de uma ponta.
type tap struct {
	// frame vê cada frame antes de ele seguir, e diz se ele segue.
	frame func(websocket.MessageType, []byte) bool
	// gone diz que não vem mais nada, sem esperar a outra ponta se despedir.
	gone func()
}

// forward copia frames de src para dst; ao falhar, fecha a ponta oposta.
func forward(ctx context.Context, src, dst *websocket.Conn, from *tap) error {
	if from == nil {
		from = &tap{frame: func(websocket.MessageType, []byte) bool { return true }, gone: func() {}}
	}
	for {
		typ, data, err := src.Read(ctx)
		if err != nil {
			from.gone()
			dst.Close(websocket.StatusNormalClosure, "")
			return err
		}
		if !from.frame(typ, data) {
			continue
		}
		if err := dst.Write(ctx, typ, data); err != nil {
			from.gone()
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
