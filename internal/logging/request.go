package logging

import (
	"context"
	"net/http"
	"regexp"

	"remote-agents/internal/ids"
)

// RequestIDHeader identifica o pedido na resposta, nos registros e entre os
// serviços da plataforma.
const RequestIDHeader = "X-Request-Id"

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

type requestKey struct{}

// WithRequestID devolve um contexto cujas linhas de registro levam o número.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

// RequestID é o número do pedido do contexto; vazio fora de um pedido.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

// Identify dá a cada pedido um número: o de quem chamou, se for um UUID, ou um
// novo. O que chega em outro formato é descartado, porque iria para os registros.
func Identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(RequestIDHeader)
		if !uuidPattern.MatchString(id) {
			id = ids.UUID()
		}
		next.ServeHTTP(w, r.WithContext(WithRequestID(r.Context(), id)))
	})
}

// Propagate leva o número do pedido a outro serviço da plataforma.
func Propagate(ctx context.Context, header http.Header) {
	if id := RequestID(ctx); id != "" {
		header.Set(RequestIDHeader, id)
	}
}
