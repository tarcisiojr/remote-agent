package protocol

import (
	"strings"
	"testing"
)

func TestValidTrailers(t *testing.T) {
	for _, tt := range []struct {
		name     string
		trailers []string
		want     bool
	}{
		{"nenhuma", nil, true},
		{"comuns", []string{"Agent: Claude Code", "Authorized-By: Ana Conceição"}, true},
		{"no limite", []string{"Agent: " + strings.Repeat("é", MaxTrailer-7)}, true},
		{"longa demais", []string{"Agent: " + strings.Repeat("a", MaxTrailer-6)}, false},
		{"duas linhas", []string{"Agent: a\nSigned-off-by: b"}, false},
		{"sem valor", []string{"Agent: "}, false},
		{"sem nome", []string{": a"}, false},
		{"opção", []string{"--amend"}, false},
		{"nome com ponto, que mudaria outra configuração", []string{"a.b: c"}, false},
		{"linhas demais", strings.Split(strings.Repeat("A: b,", MaxTrailers)+"A: b", ","), false},
	} {
		if got := ValidTrailers(tt.trailers); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}
