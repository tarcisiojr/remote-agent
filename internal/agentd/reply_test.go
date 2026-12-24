package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

func TestRespostaDoAgente(t *testing.T) {
	c, fake := hooksIn(t.TempDir())
	ctx := context.Background()
	for _, name := range []string{"outro", "s1"} {
		command := "claude --model opus"
		if name == "outro" {
			command = "opencode"
		}
		if _, err := c.Create(ctx, name, command, nil); err != nil {
			t.Fatal(err)
		}
	}
	passed := ""
	answer := c.WithReplies(func(_ context.Context, path string) (json.RawMessage, error) {
		passed = path
		return json.RawMessage(`{}`), nil
	})
	ask := func(session string) (protocol.Reply, error) {
		t.Helper()
		raw, err := answer(ctx, protocol.ReplyPath(session))
		var r protocol.Reply
		if err == nil {
			err = json.Unmarshal(raw, &r)
		}
		return r, err
	}
	for _, name := range []string{"s1", "outro", "sumiu"} {
		if _, err := ask(name); !errors.Is(err, ErrNoReply) {
			t.Errorf("%s: %v", name, err)
		}
	}
	notify(t, fake, "Stop", `{"last_assistant_message":"Feito.\n\nMudei dois arquivos."}`)
	r, err := ask("s1")
	if err != nil || r.Text != "Feito.\n\nMudei dois arquivos." || r.Truncated {
		t.Fatalf("%+v %v", r, err)
	}
	list, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Name == "s1" && (s.Alert == nil || !s.Alert.At.Equal(r.At)) {
			t.Errorf("a data liga a resposta ao alerta: %+v %v", s.Alert, r.At)
		}
	}
	// A de um turno não fica para o seguinte.
	notify(t, fake, "UserPromptSubmit", `{"prompt":"mais"}`)
	if _, err := ask("s1"); !errors.Is(err, ErrNoReply) {
		t.Errorf("trabalhando: %v", err)
	}
	notify(t, fake, "Stop", `{"last_assistant_message":"`+strings.Repeat("é", protocol.MaxReply)+`"}`)
	if r, err := ask("s1"); err != nil || !r.Truncated || len(r.Text) > protocol.MaxReply || strings.Trim(r.Text, "é") != "" {
		t.Errorf("cortada sem partir um caractere: %d %v", len(r.Text), err)
	}
	// O que não é um pedido de resposta segue para o workspace.
	for _, path := range []string{"", "main.go", "remote-agents:reply/../x", protocol.TrialPath} {
		if _, err := answer(ctx, path); err != nil || passed != path {
			t.Errorf("%q: %q %v", path, passed, err)
		}
	}
}
