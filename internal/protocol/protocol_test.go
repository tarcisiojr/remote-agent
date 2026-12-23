package protocol

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidID(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{"simples", "sandbox-1", true},
		{"um caractere", "a", true},
		{"63 caracteres", strings.Repeat("a", 63), true},
		{"vazio", "", false},
		{"maiúsculas", "Sandbox", false},
		{"hífen no início", "-abc", false},
		{"hífen no fim", "abc-", false},
		{"64 caracteres", strings.Repeat("a", 64), false},
		{"caractere especial", "abc/def", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidID(tt.id); got != tt.want {
				t.Errorf("ValidID(%q) = %v, esperado %v", tt.id, got, tt.want)
			}
		})
	}
}

func TestControlMessageValidate(t *testing.T) {
	tests := []struct {
		name    string
		msg     ControlMessage
		wantErr bool
	}{
		{"hello válido", NewHello("sbx-1", "dev"), false},
		{"hello sem id", NewHello("", "dev"), true},
		{"open_terminal válido", NewOpenTerminal("abc123", "s1", 80, 24), false},
		{"open_terminal com stream inválido", NewOpenTerminal("ABC", "s1", 80, 24), true},
		{"open_terminal com tamanho zero", NewOpenTerminal("abc", "s1", 0, 24), true},
		{"open_terminal grande demais", NewOpenTerminal("abc", "s1", 80, 1001), true},
		{"hello com recursos", NewHello("sbx-1", "dev", FeatureWatch), false},
		{"hello com recursos demais", NewHello("sbx-1", "dev", make([]string, maxFeatures+1)...), true},
		{"watch_terminal válido", NewWatchTerminal("abc123", "s1"), false},
		{"watch_terminal com stream inválido", NewWatchTerminal("ABC", "s1"), true},
		{"watch_terminal sem sessão", NewWatchTerminal("abc", ""), true},
		{"suggest_input válido", NewSuggestInput("r1", "s1", time.Now(), "Sugestão de Bia: x", true), false},
		{"suggest_input sem texto", NewSuggestInput("r1", "s1", time.Now(), "", false), true},
		{"suggest_input grande demais", NewSuggestInput("r1", "s1", time.Now(), strings.Repeat("a", MaxInputSize+1), false), true},
		{"suggest_input sem sessão", NewSuggestInput("r1", "", time.Now(), "x", false), true},
		{"sessão à espera de instrução", NewSessions([]SessionInfo{{Name: "s1", Input: InputReady}}), false},
		{"sessão em estado inventado", NewSessions([]SessionInfo{{Name: "s1", Input: "livre"}}), true},
		{"tipo desconhecido", ControlMessage{Type: "xyz"}, true},
		{"open_port válido", NewOpenPort("abc", 8090), false},
		{"open_port sem porta", NewOpenPort("abc", 0), true},
		{"open_port acima de 65535", NewOpenPort("abc", 65536), true},
		{"open_port sem fluxo", NewOpenPort("", 80), true},
		{"set_env válido", NewSetEnv("r1", "STRIPE_KEY", "sk 'x'"), false},
		{"pergunta anotada", NewSessionNote("r1", "s1", "Posso apagar?", ""), false},
		{"variável anotada", NewSessionNote("r1", "s1", "Pede a variável X", "X"), false},
		{"anotação vazia", NewSessionNote("r1", "s1", "", ""), true},
		{"anotação sem sessão", NewSessionNote("r1", "", "a", ""), true},
		{"anotação sem pedido", NewSessionNote("", "s1", "a", ""), true},
		{"anotação longa", NewSessionNote("r1", "s1", strings.Repeat("a", MaxNoteText+1), ""), true},
		{"anotação com variável inválida", NewSessionNote("r1", "s1", "a", "A-B"), true},
		{"refresh_env válido", NewRefreshEnv("r1"), false},
		{"refresh_env sem pedido", NewRefreshEnv(""), true},
		{"set_env vazio", NewSetEnv("r1", "VAZIA", ""), false},
		{"unset_env válido", NewUnsetEnv("r1", "STRIPE_KEY"), false},
		{"set_env sem pedido", NewSetEnv("", "A", "1"), true},
		{"set_env nome de shell inválido", NewSetEnv("r1", "A-B", "1"), true},
		{"set_env nome com comando", NewSetEnv("r1", "A;rm", "1"), true},
		{"set_env grande", NewSetEnv("r1", "A", strings.Repeat("x", MaxEnvValue+1)), true},
		{"unset com valor", ControlMessage{Type: TypeSetEnv, RequestID: "r1", EnvName: "A", Text: "1", Unset: true}, true},
		{"portas abertas", ControlMessage{Type: TypeSessions, Ports: []int{80, 5173}}, false},
		{"porta inválida no relatório", ControlMessage{Type: TypeSessions, Ports: []int{80, 0}}, true},
		{"portas demais", ControlMessage{Type: TypeSessions, Ports: make([]int, MaxPortsReport+1)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.msg.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() erro = %v, esperava erro = %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("erro deveria envolver ErrInvalidMessage: %v", err)
			}
		})
	}
}

func TestTerminalControlValidate(t *testing.T) {
	tests := []struct {
		name    string
		ctl     TerminalControl
		wantErr bool
	}{
		{"resize válido", TerminalControl{Type: TypeResize, Cols: 120, Rows: 40}, false},
		{"resize inválido", TerminalControl{Type: TypeResize, Cols: 0, Rows: 40}, true},
		{"tipo desconhecido", TerminalControl{Type: "paste"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.ctl.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() erro = %v, esperava erro = %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidFilename(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"print.png", true},
		{"relatório final.pdf", true},
		{"", false},
		{".", false},
		{"..", false},
		{"   ", false},
		{"a/b.png", false},
		{`a\b.png`, false},
		{"tab\there", false},
		{strings.Repeat("a", 256), false},
	}
	for _, tt := range tests {
		if got := ValidFilename(tt.name); got != tt.want {
			t.Errorf("ValidFilename(%q) = %v, esperado %v", tt.name, got, tt.want)
		}
	}
}

func TestValidateNovasMensagens(t *testing.T) {
	many := make([]SessionInfo, MaxSessionsReport+1)
	for i := range many {
		many[i].Name = "s"
	}
	tests := []struct {
		name    string
		msg     ControlMessage
		wantErr bool
	}{
		{"create sem nome", NewCreateSession("r1", "", "", nil, nil), false},
		{"create com nome", NewCreateSession("r1", "fix-auth", "claude", nil, nil), false},
		{"create com nome inválido", NewCreateSession("r1", "Fix", "", nil, nil), true},
		{"create com agente", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "acme", Base: "claude", StateEnv: "ACME_HOME", StateDir: "/login/acme"}, nil), false},
		{"create com agente sem login", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "acme"}, nil), false},
		{"create com agente fora da pasta", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "../x"}, nil), true},
		{"create com base inválida", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "acme", Base: "../x"}, nil), true},
		{"create com variável inválida", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "acme", StateEnv: "A=B", StateDir: "/x"}, nil), true},
		{"create com variável sem pasta", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "acme", StateEnv: "ACME_HOME"}, nil), true},
		{"create com pasta que sobe", NewCreateSession("r1", "", "acme", &SessionAgent{ID: "acme", StateEnv: "ACME_HOME", StateDir: "/login/../x"}, nil), true},
		{"create com marca", NewCreateSession("r1", "", "", nil, []string{"Agent: Claude Code"}), false},
		{"create com marca inválida", NewCreateSession("r1", "", "", nil, []string{"Agent: a\nOutra: b"}), true},
		{"create sem requestId", NewCreateSession("", "", "", nil, nil), true},
		{"kill válido", NewKillSession("r1", "s1"), false},
		{"kill sem sessão", NewKillSession("r1", ""), true},
		{"kill sem requestId", NewKillSession("", "s1"), true},
		{"upload válido", NewOpenUpload("abc", "", "print.png", 10), false},
		{"upload sem stream", NewOpenUpload("", "", "print.png", 10), true},
		{"upload com nome inválido", NewOpenUpload("abc", "", "../x", 10), true},
		{"upload vazio", NewOpenUpload("abc", "", "a.png", 0), true},
		{"upload grande demais", NewOpenUpload("abc", "", "a.png", MaxUploadSize+1), true},
		{"upload numa sessão", NewOpenUpload("abc", "s1", "a.png", 10), false},
		{"upload em sessão inválida", NewOpenUpload("abc", "../s1", "a.png", 10), true},
		{"anexos", NewAttachments("r1", "s1", time.Unix(1, 0)), false},
		{"anexos sem requestId", NewAttachments("", "s1", time.Unix(1, 0)), true},
		{"anexos sem sessão", NewAttachments("r1", "", time.Unix(1, 0)), true},
		{"anexos sem o início", NewAttachments("r1", "s1", time.Time{}), true},
		{"abrir anexo", NewOpenAttachment("abc", "s1", time.Unix(1, 0), "a.png"), false},
		{"abrir anexo sem stream", NewOpenAttachment("", "s1", time.Unix(1, 0), "a.png"), true},
		{"abrir anexo fora da pasta", NewOpenAttachment("abc", "s1", time.Unix(1, 0), "../a"), true},
		{"sessions válido", NewSessions([]SessionInfo{{Name: "s1", Preview: []string{"x"}}}), false},
		{"sessions com nome inválido", NewSessions([]SessionInfo{{Name: "S1"}}), true},
		{"sessions demais", NewSessions(many), true},
		{"sessions com alerta", NewSessions([]SessionInfo{{Name: "s1", Alert: &SessionAlert{Kind: AlertDone}}}), false},
		{"sessions com alerta desconhecido", NewSessions([]SessionInfo{{Name: "s1", Alert: &SessionAlert{Kind: "x"}}}), true},
		{"sessions com preview grande", NewSessions([]SessionInfo{{Name: "s1", Preview: make([]string, MaxPreviewLines+1)}}), true},
		{"reply válido", NewReply("r1", "s1", ""), false},
		{"reply sem requestId", NewReply("", "s1", "erro"), true},
		{"open_terminal sem sessão", NewOpenTerminal("abc", "", 80, 24), true},
		{"create com comando grande", NewCreateSession("r1", "", strings.Repeat("x", MaxCommandSize+1), nil, nil), true},
		{"send_input válido", NewSendInput("r1", "s1", "continue"), false},
		{"send_input vazio", NewSendInput("r1", "s1", ""), true},
		{"send_input sem sessão", NewSendInput("r1", "", "x"), true},
		{"send_input sem requestId", NewSendInput("", "s1", "x"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.msg.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() erro = %v, esperava erro = %v", err, tt.wantErr)
			}
		})
	}
}

func TestPedidoDeWorkspace(t *testing.T) {
	for msg, ok := range map[*ControlMessage]bool{
		ptr(NewWorkspace("r1", "")):                                                true,
		ptr(NewWorkspace("r1", "src/a.go")):                                        true,
		ptr(NewWorkspace("r1", "a\nb")):                                            false,
		ptr(NewWorkspace("r1", strings.Repeat("a", MaxWorkspacePath+1))):           false,
		ptr(NewWorkspace("", "a")):                                                 false,
		{Type: TypeReply, RequestID: "r1", Data: make([]byte, MaxWorkspaceData+1)}: false,
	} {
		if err := msg.Validate(); (err == nil) != ok {
			t.Errorf("%s %q: %v", msg.Type, msg.Text, err)
		}
	}
}

func ptr(m ControlMessage) *ControlMessage { return &m }
