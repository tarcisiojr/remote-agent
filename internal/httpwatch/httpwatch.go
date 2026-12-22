// Package httpwatch acompanha os pedidos HTTP de um servidor para as métricas e
// os registros, sem guardar nada que venha de quem chamou.
package httpwatch

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// Exchange é um pedido atendido.
type Exchange struct {
	Method string
	// Route é o padrão da rota, como "/api/v1/sandboxes/{id}": nunca o caminho
	// pedido, que tem ids. Vazia se nenhuma rota atendeu.
	Route  string
	Status int
	Took   time.Duration
	// Upgraded diz que o pedido virou um WebSocket: a duração é a da conexão.
	Upgraded bool
}

// statusClientGone marca o pedido que quem chamou abandonou: a falha que ele
// causa não é do servidor.
const statusClientGone = 499

// Observer recebe cada pedido atendido.
type Observer func(Exchange)

// Watch avisa observe e registra cada pedido que next atende. next precisa ser
// quem escolhe a rota (o ServeMux): ela é lida do pedido que ele recebeu. Falha
// do servidor vira aviso; o resto só aparece no nível debug.
func Watch(next http.Handler, log *slog.Logger, observe Observer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		finished := false
		defer func() {
			e := Exchange{Method: r.Method, Route: routeOf(r.Pattern), Status: rec.status, Took: time.Since(start), Upgraded: rec.upgraded}
			if e.Status == 0 {
				e.Status = http.StatusOK
			}
			if !finished && e.Status < http.StatusInternalServerError {
				// O handler entrou em pânico. Se já tinha respondido (o proxy que
				// perde a origem no meio), a resposta chegou cortada a quem pediu.
				e.Status = http.StatusInternalServerError
			}
			if e.Status >= http.StatusInternalServerError && errors.Is(r.Context().Err(), context.Canceled) {
				e.Status = statusClientGone
			}
			if observe != nil {
				observe(e)
			}
			level := slog.LevelDebug
			if e.Status >= http.StatusInternalServerError {
				level = slog.LevelWarn
			}
			log.Log(r.Context(), level, "pedido atendido", "metodo", e.Method, "rota", e.Route, "status", e.Status, "ms", e.Took.Milliseconds())
		}()
		next.ServeHTTP(rec, r)
		finished = true
	})
}

// routeOf tira o método do padrão ("GET /api/v1/me" → "/api/v1/me").
func routeOf(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		return path
	}
	return pattern
}

// recorder guarda o status da resposta sem esconder o que o servidor oferece:
// WebSocket e respostas em fluxo continuam funcionando.
type recorder struct {
	http.ResponseWriter
	status   int
	upgraded bool
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && (status >= http.StatusOK || status == http.StatusSwitchingProtocols) {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap deixa o http.ResponseController alcançar o original.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) Flush() { _ = http.NewResponseController(r.ResponseWriter).Flush() }

func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buf, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil {
		r.upgraded = true
		if r.status == 0 {
			r.status = http.StatusSwitchingProtocols
		}
	}
	return conn, buf, err
}
