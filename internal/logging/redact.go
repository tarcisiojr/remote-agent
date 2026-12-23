package logging

import (
	"log/slog"
	"regexp"
)

// secrets são os formatos de credencial que um erro de terceiro (uma URL, a
// resposta de um servidor) poderia trazer. É a última barreira: quem registra
// continua responsável por não passar segredo nenhum.
var secrets = []struct {
	pattern *regexp.Regexp
	safe    string
}{
	{regexp.MustCompile(`://[^/\s@"']+@`), "://***@"},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9._~+/=-]{16,}`), "$1 ***"},
	{regexp.MustCompile(`(?i)([?&](?:access_token|token|key|secret|client_secret|password|code|signature|sig)=)[^&\s"']+`), "$1***"},
	{regexp.MustCompile(`\b(rat_|rsc_|whsec_|glpat-|gh[pousr]_|github_pat_|hvs\.|sk-ant-)[A-Za-z0-9_.-]{10,}`), "$1***"},
}

// Redact esconde as credenciais reconhecíveis de um texto.
func Redact(text string) string {
	for _, s := range secrets {
		text = s.pattern.ReplaceAllString(text, s.safe)
	}
	return text
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	switch a.Value.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(Redact(a.Value.String()))
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok && err != nil {
			a.Value = slog.StringValue(Redact(err.Error()))
		}
	}
	return a
}
