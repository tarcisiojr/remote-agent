package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRespostaQueNaoViraJSONEhErro(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusOK, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal_error") {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
}
