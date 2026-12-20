package toolhook

import (
	"strings"
	"testing"
)

func parse(t *testing.T, tool, body string) Event {
	t.Helper()
	ev, err := Parse(tool, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestGrafana(t *testing.T) {
	alert := func(status, alerts string) string {
		return `{"status":"` + status + `","title":"[FIRING:1] CPU","groupKey":"{}:{}","externalURL":"https://g.com/","alerts":[` + alerts + `]}`
	}
	const first = `{"status":"firing","startsAt":"2026-01-01T10:00:00Z","generatorURL":"https://g.com/r/1"}`
	const second = `{"status":"firing","startsAt":"2026-01-01T11:00:00Z"}`
	ev := parse(t, Grafana, alert("firing", first))
	if ev.Title != "[FIRING:1] CPU" || ev.URL != "https://g.com/r/1" || ev.Resolved || !strings.Contains(ev.Body, "\n") {
		t.Fatalf("%+v", ev)
	}
	if again := parse(t, Grafana, alert("firing", second+","+first)); again.Key != ev.Key {
		t.Error("um alerta que entra no grupo não abre outra ocorrência")
	}
	if next := parse(t, Grafana, alert("firing", second)); next.Key == ev.Key {
		t.Error("outra ocorrência deveria ter outra chave")
	}
	if !parse(t, Grafana, alert("resolved", "")).Resolved {
		t.Error("resolvido")
	}
}

func TestDatadog(t *testing.T) {
	ev := parse(t, Datadog, `{"id":"1","cycle":"c9","title":"Erro 500","transition":"Triggered","link":"https://app.datadoghq.com/e"}`)
	renotify := parse(t, Datadog, `{"id":"2","cycle":"c9","title":"Erro 500","transition":"Renotify"}`)
	if ev.Title != "Erro 500" || ev.URL == "" || ev.Resolved || ev.Key != renotify.Key {
		t.Fatalf("%+v %+v", ev, renotify)
	}
	if !parse(t, Datadog, `{"id":7,"transition":"Recovered"}`).Resolved {
		t.Error("recuperado")
	}
}

func TestCustom(t *testing.T) {
	ev := parse(t, Custom, `{"id":"abc","subject":"Pedido\n novo","url":"javascript:alert(1)","x":[1]}`)
	if ev.Title != "Pedido novo" || ev.URL != "" || ev.Key == "" {
		t.Fatalf("%+v", ev)
	}
	if ev := parse(t, Custom, strings.Repeat("á", 300)+"\nresto"); len([]rune(ev.Title)) != maxTitle+1 || !strings.HasSuffix(ev.Body, "resto") {
		t.Fatalf("texto puro: %+v", ev)
	}
	if ev := parse(t, Custom, `[1]`); ev.Title != "[1]" {
		t.Fatalf("lista: %+v", ev)
	}
	if ev := parse(t, Custom, `{"a":1}`); ev.Title != "Evento recebido" {
		t.Fatalf("sem campos conhecidos: %+v", ev)
	}
}

func TestInvalidos(t *testing.T) {
	for _, c := range [][2]string{{Grafana, "x"}, {Datadog, "x"}, {Custom, " "}, {Custom, "\xff"}} {
		if _, err := Parse(c[0], []byte(c[1])); err == nil {
			t.Errorf("%v deveria falhar", c)
		}
	}
}
