package controlplane

import (
	"strings"
	"testing"
)

func TestPerguntaEmMarkdownEResumoDaAuditoria(t *testing.T) {
	if got := (Question{Text: "Qual?", Options: []string{"A", "B"}}).Markdown(); got != "Qual?\n\n1. A\n2. B" {
		t.Fatalf("markdown: %q", got)
	}
	if got := (Question{Text: "Qual?"}).Markdown(); got != "Qual?" {
		t.Fatalf("sem opções: %q", got)
	}
	long := auditLine(strings.Repeat("á ", 150))
	if !strings.HasSuffix(long, "…") || len([]rune(long)) != maxAuditDetail {
		t.Fatalf("resumo: %d %q", len([]rune(long)), long)
	}
}
