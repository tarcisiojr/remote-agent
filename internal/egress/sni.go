package egress

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"time"
)

const helloTimeout = 10 * time.Second

var errHelloRead = errors.New("saudação TLS lida")

// helloConn entrega ao leitor de TLS só o que o cliente mandou, guarda uma
// cópia e não deixa nada ser respondido.
type helloConn struct {
	net.Conn
	src io.Reader
}

func (c helloConn) Read(b []byte) (int, error)  { return c.src.Read(b) }
func (c helloConn) Write(b []byte) (int, error) { return len(b), nil }

// serverName lê o começo da conexão e devolve o nome pedido no TLS, com os
// bytes já consumidos, que precisam seguir para o destino. Sem TLS ou sem nome,
// devolve vazio.
func serverName(conn net.Conn, src io.Reader) (string, []byte) {
	var seen bytes.Buffer
	name := ""
	_ = conn.SetReadDeadline(time.Now().Add(helloTimeout))
	_ = tls.Server(helloConn{conn, io.TeeReader(src, &seen)}, &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			name = hello.ServerName
			return nil, errHelloRead // já temos o nome: a negociação é com o destino
		},
	}).Handshake()
	_ = conn.SetReadDeadline(time.Time{})
	return name, seen.Bytes()
}
