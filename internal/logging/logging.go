// Package logging monta o registro dos quatro comandos: mesmo formato, mesmo
// nível, o número do pedido em cada linha que ele causou e nenhuma credencial.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Variáveis de ambiente que configuram o registro.
const (
	FormatEnv = "LOG_FORMAT" // text (padrão) ou json
	LevelEnv  = "LOG_LEVEL"  // debug, info (padrão), warn ou error
)

// New cria o registro configurado pelo ambiente. O registro devolvido serve
// sempre: com um valor que não existe, ele usa o padrão e err diz qual foi.
func New(w io.Writer, getenv func(string) string) (*slog.Logger, error) {
	var level slog.Level
	var err error
	switch raw := strings.ToLower(getenv(LevelEnv)); raw {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		err = fmt.Errorf("%s precisa ser debug, info, warn ou error, veio %q", LevelEnv, raw)
	}
	opts := &slog.HandlerOptions{Level: level, ReplaceAttr: redactAttr}
	var handler slog.Handler = slog.NewTextHandler(w, opts)
	switch raw := strings.ToLower(getenv(FormatEnv)); raw {
	case "", "text":
	case "json":
		handler = slog.NewJSONHandler(w, opts)
	default:
		err = fmt.Errorf("%s precisa ser text ou json, veio %q", FormatEnv, raw)
	}
	return slog.New(requestHandler{handler}), err
}

// requestHandler acrescenta a cada linha o número do pedido que está no contexto.
type requestHandler struct{ slog.Handler }

func (h requestHandler) Handle(ctx context.Context, rec slog.Record) error {
	if id := RequestID(ctx); id != "" {
		rec = rec.Clone()
		rec.AddAttrs(slog.String("pedido", id))
	}
	return h.Handler.Handle(ctx, rec)
}

func (h requestHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestHandler) WithGroup(name string) slog.Handler {
	return requestHandler{h.Handler.WithGroup(name)}
}
