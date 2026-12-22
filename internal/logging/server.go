package logging

import (
	"log"
	"log/slog"
)

// ServerErrors é o ErrorLog de um http.Server. Sem ele, o pânico de um handler
// sai pelo pacote log, que o slog trata como info: com LOG_LEVEL em warn ou
// error, o motivo de um 500 sumiria.
func ServerErrors(l *slog.Logger) *log.Logger { return slog.NewLogLogger(l.Handler(), slog.LevelError) }
