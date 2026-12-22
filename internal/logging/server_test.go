package logging

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanicoApareceNoNivelError(t *testing.T) {
	var out bytes.Buffer
	log, err := New(&out, env(map[string]string{LevelEnv: "error", FormatEnv: "json"}))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("motivo do pânico") }))
	ts.Config.ErrorLog = ServerErrors(log)
	ts.Start()
	if resp, err := http.Get(ts.URL); err == nil {
		resp.Body.Close()
	}
	ts.Close() // espera a conexão acabar, já com o registro escrito
	if got := out.String(); !strings.Contains(got, "motivo do pânico") || !strings.Contains(got, `"level":"ERROR"`) {
		t.Errorf("registro: %q", got)
	}
}
