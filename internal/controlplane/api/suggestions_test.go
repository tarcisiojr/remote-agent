package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/sharing"
)

// typed conta o que a sandbox digitou; refuse é a recusa dela.
type typed struct {
	count  atomic.Int32
	text   atomic.Value
	refuse atomic.Value
}

func (l *liveSession) SuggestInput(_ context.Context, _, _ string, _ time.Time, text string, _ bool) (cp.SuggestionDelivery, error) {
	if code, _ := l.typed.refuse.Load().(string); code != "" {
		return "", &cp.NotTypedError{Code: code}
	}
	l.typed.count.Add(1)
	l.typed.text.Store(text)
	return cp.DeliverySent, nil
}

func TestSugestaoPelaAPI(t *testing.T) {
	s := newSharedScene(t)
	var made sharesBody
	const shares = "/sandboxes/sbx-1/sessions/s1/shares"
	if err := json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, shares, `{"email":"bia@x.com","seconds":3600,"level":"suggest"}`, http.StatusCreated)), &made); err != nil {
		t.Fatal(err)
	}
	mine := "/shared-sessions/" + made.Shares[0].ID + "/suggestions"
	if body := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); !strings.Contains(body, `"canSuggest":true`) {
		t.Errorf("convite: %s", body)
	}
	suggest := func(text string) sharing.Suggestion {
		t.Helper()
		var o sharing.Suggestion
		body, _ := json.Marshal(suggestBody{text})
		if err := json.Unmarshal([]byte(s.call(s.bia, http.MethodPost, mine, string(body), http.StatusCreated)), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	code := func(c *http.Client, method, path, body string, status int, want string) {
		t.Helper()
		if got := s.call(c, method, path, body, status); !strings.Contains(got, `"code":"`+want+`"`) {
			t.Errorf("%s %s: %s, esperado %s", method, path, got, want)
		}
	}
	o := suggest("roda <os> testes\ne pare")
	if o.Text != "Sugestão de Bia: roda <os> testes e pare" {
		t.Errorf("guardada: %+v", o)
	}
	code(s.bia, http.MethodPost, mine, `{"text":"roda <os> testes e pare"}`, http.StatusConflict, "suggestion_repeated")
	for name, text := range map[string]string{"vazio": " ", "invisível": `a\u200bb`, "quebra de protocolo": `a\u001b[201~`, "metade de um caractere": `a\ud800`} {
		if body := s.call(s.bia, http.MethodPost, mine, `{"text":"`+text+`"}`, http.StatusUnprocessableEntity); !strings.Contains(body, "validation_failed") {
			t.Errorf("%s: %s", name, body)
		}
	}
	if body := s.call(s.ana, http.MethodGet, shares, "", http.StatusOK); !strings.Contains(body, o.Digest) || !strings.Contains(body, `"level":"suggest"`) {
		t.Errorf("painel: %s", body)
	}
	if body := s.call(s.ana, http.MethodGet, "/sandboxes/sbx-1", "", http.StatusOK); !strings.Contains(body, `"suggestions":1`) {
		t.Errorf("na lista, para a dona: %s", body)
	}
	if body := s.call(s.bia, http.MethodGet, "/sandboxes/sbx-1", "", http.StatusOK); strings.Contains(body, `"suggestions"`) {
		t.Errorf("na lista, para o time: %s", body)
	}

	answer := "/sandboxes/sbx-1/suggestions/" + o.ID
	yes := `{"digest":"` + o.Digest + `"}`
	code(s.ana, http.MethodPost, answer+"/accept", `{"digest":"x"}`, http.StatusConflict, "suggestion_changed")
	for _, why := range []string{"agent_busy", "agent_waiting", "agent_unknown", "draft"} {
		s.live.typed.refuse.Store(why)
		code(s.ana, http.MethodPost, answer+"/accept", yes, http.StatusConflict, why)
	}
	s.live.typed.refuse.Store("")
	if body := s.call(s.ana, http.MethodPost, answer+"/accept", yes, http.StatusOK); !strings.Contains(body, `"delivery":"sent"`) {
		t.Errorf("aceite: %s", body)
	}
	if got := s.live.typed.text.Load(); got != o.Text {
		t.Errorf("no terminal: %q", got)
	}
	code(s.ana, http.MethodPost, answer+"/accept", yes, http.StatusConflict, "suggestion_answered")
	code(s.ana, http.MethodPost, answer+"/refuse", "", http.StatusConflict, "suggestion_answered")

	second, third := suggest("dois"), suggest("três")
	s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/suggestions/"+second.ID+"/refuse", "", http.StatusNoContent)
	s.call(s.bia, http.MethodDelete, mine+"/"+third.ID, "", http.StatusNoContent)
	for i := range 3 {
		suggest(strings.Repeat("a", i+1))
	}
	code(s.bia, http.MethodPost, mine, `{"text":"demais"}`, http.StatusTooManyRequests, "too_many_suggestions")
	if body := s.call(s.bia, http.MethodGet, mine, "", http.StatusOK); strings.Count(body, `"id":`) != 6 || !strings.Contains(body, `"state":"refused"`) || !strings.Contains(body, `"state":"withdrawn"`) {
		t.Errorf("as da Bia: %s", body)
	}
	// Só ver.
	s.invite()
	code(s.bia, http.MethodPost, mine, `{"text":"x"}`, http.StatusForbidden, "suggest_not_allowed")
	if n := s.live.typed.count.Load(); n != 1 {
		t.Errorf("digitou %d vezes", n)
	}
}
