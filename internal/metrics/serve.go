package metrics

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"remote-agents/internal/logging"
)

// TokenEnv é a variável com o token que protege as métricas, igual em todos os
// comandos.
const TokenEnv = "METRICS_TOKEN"

// MinToken é o tamanho mínimo do token.
const MinToken = 16

// ErrOpenAddress recusa um endereço que deixaria as métricas à vista das
// sandboxes, que alcançam o Relay e o proxy de saída pela rede.
var ErrOpenAddress = errors.New("métricas em todas as interfaces exigem " + TokenEnv +
	"; sem ele, escute só no endereço da rede da plataforma")

// Start publica GET /metrics em addr até ctx acabar e devolve o endereço
// aberto. Com addr vazio, o padrão, não abre porta nenhuma e devolve nil.
//
// Esta porta é só das métricas, nunca a do serviço. Em todas as interfaces
// (":9464"), exige token; num endereço específico, ele é opcional.
func (r *Registry) Start(ctx context.Context, addr, token string, log *slog.Logger) (net.Addr, error) {
	if addr == "" {
		return nil, nil
	}
	if token != "" && len(token) < MinToken {
		return nil, fmt.Errorf("%s precisa de ao menos %d caracteres", TokenEnv, MinToken)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("abrindo a porta das métricas: %w", err)
	}
	// Conferido no endereço aberto, e não no texto: um nome também pode levar a
	// todas as interfaces.
	if tcp, ok := ln.Addr().(*net.TCPAddr); token == "" && (!ok || tcp.IP.IsUnspecified()) {
		_ = ln.Close()
		return nil, ErrOpenAddress
	}
	srv := &http.Server{Handler: r.handler(token), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: logging.ServerErrors(log)}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			log.Error("a porta das métricas fechou", "erro", err)
		}
	}()
	log.Info("métricas disponíveis", "endereco", ln.Addr().String(), "token", token != "")
	return ln.Addr(), nil
}

func (r *Registry) handler(token string) http.Handler {
	metrics := promhttp.HandlerFor(r.reg, promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError, MaxRequestsInFlight: 3, Timeout: 15 * time.Second})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, req *http.Request) {
		got, _ := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
		if token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "não autorizado", http.StatusUnauthorized)
			return
		}
		metrics.ServeHTTP(w, req)
	})
	return mux
}
