// Package toolhook lê os webhooks de ferramentas de monitoramento e de
// qualquer outra que envie um evento por HTTP.
package toolhook

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// Ferramentas reconhecidas.
const (
	Grafana = "grafana"
	Datadog = "datadog"
	Custom  = "custom"
)

// maxTitle limita o título mostrado na lista de tarefas.
const maxTitle = 200

// Event é o que a automação precisa de um evento.
type Event struct {
	// Key identifica o evento: reenvios e lembretes dele trazem a mesma chave.
	Key   string
	Title string
	URL   string
	// Body é o conteúdo entregue ao agente.
	Body string
	// Resolved indica um aviso de que o problema acabou.
	Resolved bool
}

// Parse interpreta o corpo enviado pela ferramenta.
func Parse(tool string, body []byte) (Event, error) {
	if !utf8.Valid(body) || len(bytes.TrimSpace(body)) == 0 {
		return Event{}, errors.New("o corpo do webhook deve ser um texto ou JSON em UTF-8")
	}
	var ev Event
	var err error
	switch tool {
	case Grafana:
		ev, err = parseGrafana(body)
	case Datadog:
		ev, err = parseDatadog(body)
	default:
		ev = parseCustom(body)
	}
	if err != nil {
		return Event{}, err
	}
	ev.Title = cleanTitle(ev.Title)
	ev.URL = webURL(ev.URL)
	ev.Key = hash(cmp.Or(ev.Key, string(body)))
	return ev, nil
}

func parseGrafana(body []byte) (Event, error) {
	var p struct {
		Status      string `json:"status"`
		Title       string `json:"title"`
		GroupKey    string `json:"groupKey"`
		ExternalURL string `json:"externalURL"`
		Alerts      []struct {
			Status       string `json:"status"`
			StartsAt     string `json:"startsAt"`
			GeneratorURL string `json:"generatorURL"`
		} `json:"alerts"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return Event{}, fmt.Errorf("webhook do Grafana inválido: %w", err)
	}
	ev := Event{Title: cmp.Or(p.Title, "Alerta do Grafana"), URL: p.ExternalURL, Body: indent(body), Resolved: p.Status == "resolved"}
	// O grupo é sempre o mesmo; o início do alerta mais antigo separa uma
	// ocorrência da seguinte e não muda nos lembretes.
	var starts []string
	for _, a := range p.Alerts {
		if a.Status == "firing" {
			starts = append(starts, a.StartsAt)
			ev.URL = cmp.Or(a.GeneratorURL, ev.URL)
		}
	}
	if len(starts) > 0 {
		ev.Key = p.GroupKey + "|" + slices.Min(starts)
	}
	return ev, nil
}

// parseDatadog lê o payload que a interface manda copiar e, na falta dele, o padrão.
func parseDatadog(body []byte) (Event, error) {
	var p struct {
		ID         any    `json:"id"`
		Cycle      string `json:"cycle"`
		Transition string `json:"transition"`
		Title      string `json:"title"`
		Link       string `json:"link"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return Event{}, fmt.Errorf("webhook do Datadog inválido: %w", err)
	}
	key := p.Cycle
	if key == "" && p.ID != nil {
		key = fmt.Sprint(p.ID)
	}
	return Event{
		Key: key, Title: cmp.Or(p.Title, "Alerta do Datadog"), URL: p.Link, Body: indent(body),
		Resolved: strings.EqualFold(p.Transition, "Recovered"),
	}, nil
}

// parseCustom aceita qualquer corpo e aproveita os campos de nomes comuns.
func parseCustom(body []byte) Event {
	var fields map[string]any
	if json.Unmarshal(body, &fields) != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(string(body)), "\n")
		return Event{Title: first, Body: string(body)}
	}
	pick := func(names ...string) string {
		for _, n := range names {
			if s, ok := fields[n].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		return ""
	}
	return Event{
		Key:   pick("key", "id", "uuid"),
		Title: cmp.Or(pick("title", "subject", "name", "summary", "message"), "Evento recebido"),
		URL:   pick("url", "link", "html_url"),
		Body:  indent(body),
	}
}

func indent(body []byte) string {
	var out bytes.Buffer
	if json.Indent(&out, body, "", "  ") != nil {
		return string(body)
	}
	return out.String()
}

func cleanTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxTitle {
		return string(r[:maxTitle]) + "…"
	}
	return s
}

// webURL só deixa passar endereços da web: o link vira um href na interface.
func webURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return u.String()
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
