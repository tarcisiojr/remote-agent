package mcpservers

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMask(t *testing.T) {
	m := newMask(map[string]string{
		"Authorization": `Bearer ab"c/d\\efgh`, "X-Chave": "chave-secreta", "X-Curto": "acme",
		"Cookie": "sessao=biscoito-1", "Proxy-Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("ana:senha-da-ana")),
	})
	quoted, _ := json.Marshal(`ab"c/d\\efgh`)
	twice, _ := json.Marshal(string(quoted))
	for in, want := range map[string]string{
		"é Bearer ab\"c/d\\\\efgh.": "é ***.",
		`só ab"c/d\\efgh`:           "só ***",
		string(quoted):              `"***"`,
		string(twice):               `"\"***\""`,
		`ab\"c\/d\\\\efgh`:          "***",
		"ab%22c%2Fd%5C%5Cefgh":      "***",
		`\u0063have-secreta`:        "***",
		"chave-secretchave-secreta": "chave-secret***",
		"a sandbox da acme":         "a sandbox da acme",
		"biscoito-1 senha-da-ana":   "*** ***",
		"ana:senha-da-ana":          "***",
		`chave-secret\u006`:         `chave-secret\u006`,
	} {
		if got := m.text(in); got != want {
			t.Errorf("%q: %q, esperado %q", in, got, want)
		}
	}
	if got, err := m.data([]byte(`{"chave-secreta":[1.50,null,"chave-secreta"]}`)); err != nil || string(got) != `{"***":[1.50,null,"***"]}` {
		t.Errorf("%s %v", got, err)
	}
	if got, err := newMask(map[string]string{"X": "1234567890"}).data([]byte(`[1234567890,12]`)); err != nil || string(got) != `["***",12]` {
		t.Errorf("como número: %s %v", got, err)
	}
	if _, err := m.data([]byte(`{`)); err == nil {
		t.Error("o que não é JSON")
	}
	// Uma resposta feita para demorar não prende a plataforma: o tempo cresce com o tamanho, e
	// não com o quadrado dele. A folga é para a medição de cobertura, que o torna 40 vezes maior.
	start := time.Now()
	m.text(strings.Repeat(`\`, 1<<17) + strings.Repeat("chave-secret", 1<<13))
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("demorou %s", took)
	}
}
