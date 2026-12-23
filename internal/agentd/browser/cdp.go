package browser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"remote-agents/internal/protocol"
)

// errClosed é a conversa com o navegador interrompida: ele fechou ou caiu.
var errClosed = errors.New("o navegador fechou")

// maxFrame limita uma mensagem do navegador: um print grande em base64 cabe com folga.
const maxFrame = 64 << 20

// conn fala o protocolo de depuração do Chromium por um par de pipes, que só este
// processo tem: nenhuma porta abre na sandbox. Cada mensagem é um JSON terminado em NUL.
type conn struct {
	// out são as mensagens a escrever. Quem as manda desiste no prazo dele, mesmo com o
	// navegador sem ler o pipe.
	out chan []byte
	// onEvent recebe os eventos, em ordem, na goroutine que lê: não pode chamar call.
	onEvent func(session, method string, params json.RawMessage)

	mu      sync.Mutex
	next    int
	waiting map[int]chan message
	done    chan struct{}
}

type message struct {
	ID      int             `json:"id,omitempty"`
	Session string          `json:"sessionId,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *protocolError  `json:"error,omitempty"`
}

// protocolError é a recusa do navegador a um comando.
type protocolError struct {
	Message string `json:"message"`
}

func (e *protocolError) Error() string { return "navegador: " + e.Message }

func newConn(r io.Reader, w io.WriteCloser, onEvent func(session, method string, params json.RawMessage)) *conn {
	c := &conn{out: make(chan []byte), onEvent: onEvent, waiting: map[int]chan message{}, done: make(chan struct{})}
	go c.read(r)
	go c.write(w)
	return c
}

// write escreve uma mensagem por vez. Um pipe cheio a prende até o navegador ler ou sair.
func (c *conn) write(w io.Writer) {
	for {
		select {
		case data := <-c.out:
			if _, err := w.Write(data); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *conn) read(r io.Reader) {
	defer close(c.done)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxFrame)
	scanner.Split(func(data []byte, _ bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, 0); i >= 0 {
			return i + 1, data[:i], nil
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		var m message
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		if m.ID == 0 {
			c.onEvent(m.Session, m.Method, m.Params)
			continue
		}
		c.mu.Lock()
		reply := c.waiting[m.ID]
		delete(c.waiting, m.ID)
		c.mu.Unlock()
		if reply != nil {
			reply <- m
		}
	}
}

// send manda o comando e devolve por onde vem a resposta.
func (c *conn) send(ctx context.Context, session, method string, params any) (int, <-chan message, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, nil, err
	}
	reply := make(chan message, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.waiting[id] = reply
	c.mu.Unlock()
	data, err := json.Marshal(message{ID: id, Session: session, Method: method, Params: raw})
	if err == nil {
		select {
		case c.out <- append(data, 0):
			return id, reply, nil
		case <-c.done:
			err = errClosed
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	c.forget(id)
	return 0, nil, err
}

func (c *conn) forget(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.waiting, id)
}

// post manda um comando cuja resposta não interessa, sem prender quem lê os eventos.
func (c *conn) post(session, method string, params any) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), protocol.BrowserTimeout)
		defer cancel()
		if id, _, err := c.send(ctx, session, method, params); err == nil {
			c.forget(id)
		}
	}()
}

// call manda o comando e espera a resposta, que grava em out (nil a ignora).
func (c *conn) call(ctx context.Context, session, method string, params, out any) error {
	id, reply, err := c.send(ctx, session, method, params)
	if err != nil {
		return err
	}
	select {
	case m := <-reply:
		if m.Error != nil {
			return m.Error
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(m.Result, out)
	case <-c.done:
		return errClosed
	case <-ctx.Done():
		c.forget(id)
		return ctx.Err()
	}
}
