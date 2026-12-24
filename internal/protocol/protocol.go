// Package protocol define as mensagens trocadas entre o agentd, o Relay e o navegador.
//
// Há dois tipos de conexão WebSocket:
//
//   - Controle (agentd → Relay): mensagens JSON de texto, como Hello e OpenTerminal.
//   - Fluxo de terminal (agentd → Relay ← navegador): frames binários carregam os bytes
//     brutos do terminal nos dois sentidos; frames de texto carregam TerminalControl
//     (por exemplo, redimensionamento) do navegador para o agentd.
//
// O Relay não interpreta o fluxo de terminal: ele só repassa os frames preservando o tipo.
//
// Num fluxo de quem só acompanha (TypeWatchTerminal), o sentido é um só: o agentd
// envia a saída e, a cada mudança, o tamanho da tela (TypeSize). O que vier do outro
// lado é descartado, no Relay e no agentd. O de quem conduz (TypeDriveTerminal) é igual,
// mas os frames binários do outro lado são teclas.
//
// Um fluxo de porta (preview) carrega os bytes de uma conexão TCP da sandbox em
// frames binários, nos dois sentidos, até um dos lados fechar. O do editor da pessoa
// (TypeOpenEditor) é igual, e do outro lado está o servidor SSH do agentd.
//
// Um fluxo de upload usa o mesmo mecanismo: o Relay envia o conteúdo em frames
// binários, termina com UploadControl{Type: TypeEOF} e o agentd responde com
// TypeUploadDone (caminho gravado) ou TypeUploadError.
//
// O de TypeOpenAttachment vai no outro sentido: o agentd manda TypeAttachmentSize, o
// conteúdo e TypeEOF. Sem o TypeEOF, falta uma parte.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Tipos de mensagem do canal de controle.
const (
	// agentd → Relay
	TypeHello    = "hello"
	TypeSessions = "sessions"
	TypeReply    = "reply"
	// TypeToken traz o token novo (Text) da conexão: sem ele, o Relay a fecha
	// quando o anterior vence.
	TypeToken = "token"

	// Relay → agentd
	TypeOpenTerminal = "open_terminal"
	// TypeWatchTerminal abre a sessão para quem só pode ver. O agentd diz que o
	// atende com FeatureWatch.
	TypeWatchTerminal = "watch_terminal"
	// TypeDriveTerminal é o de quem conduz a sessão de outra pessoa: além da saída, as
	// teclas vão para a sessão. Driver é o nome dela, para os commits. O agentd diz que
	// o atende com FeatureDrive.
	TypeDriveTerminal = "drive_terminal"
	TypeCreateSession = "create_session"
	TypeKillSession   = "kill_session"
	TypeOpenUpload    = "open_upload"
	// TypeAttachments lista os anexos de uma sessão, e TypeOpenAttachment abre um fluxo
	// com o conteúdo de um. O agentd diz que os atende com FeatureAttachments.
	TypeAttachments    = "attachments"
	TypeOpenAttachment = "open_attachment"
	TypeSendInput      = "send_input"
	// TypeSuggestInput digita na sessão nascida em SessionCreatedAt um texto que o
	// dono aceitou, só com o agente parado à espera de uma instrução. É uma mensagem
	// própria porque um agentd antigo ignoraria um campo a mais em send_input e
	// digitaria às cegas. O agentd diz que a atende com FeatureSuggest.
	TypeSuggestInput = "suggest_input"
	// TypeOpenPort liga um fluxo a uma porta TCP da sandbox (preview).
	TypeOpenPort = "open_port"
	// TypeOpenEditor liga um fluxo ao servidor SSH do agentd, para o editor da pessoa. O
	// agentd diz que o atende com FeatureEditor.
	TypeOpenEditor = "open_editor"
	// TypeSetEnv grava (ou, com Unset, apaga) uma variável da pessoa na sandbox
	// que já está ligada: as demais chegam na criação.
	TypeSetEnv = "set_env"
	// TypeRefreshEnv pede ao agentd que busque de novo as variáveis da sandbox
	// (AgentVariablesPath): alguma mudou. O agentd diz que o atende com FeatureVariables.
	TypeRefreshEnv = "refresh_env"
	// TypeSessionNote anota numa sessão o que o agente pediu à pessoa pelo
	// Platform MCP: uma pergunta (Text) ou uma variável (EnvName). Vale para
	// qualquer agente, com ou sem hooks próprios.
	TypeSessionNote = "session_note"
	// TypeWorkspace pede o que mudou no workspace: o resumo (Text vazio) ou o
	// diff de um arquivo (Text é o caminho). A resposta vem em Data.
	TypeWorkspace = "workspace"
	// TypeApplyProfile pede ao agentd que busque e aplique o perfil de agora. As
	// sessões abertas continuam com o que leram ao começar.
	TypeApplyProfile = "apply_profile"
)

// Tipos de mensagem de controle dos fluxos de terminal e upload.
const (
	TypeResize      = "resize"
	TypeSize        = "size" // o tamanho da tela, para quem acompanha
	TypeEOF         = "eof"
	TypeUploadDone  = "upload_done"
	TypeUploadError = "upload_error"
	// TypeAttachmentSize começa o fluxo de TypeOpenAttachment.
	TypeAttachmentSize = "attachment_size"
)

// Recursos que o agentd declara no hello (ControlMessage.Features). Um agentd antigo
// não declara nada: quem depende de um recurso confere antes de pedir.
const (
	// FeatureSessionAgent: a sessão roda a instalação e o login de SessionAgent.
	FeatureSessionAgent = "session-agent"
	// FeatureWatch: atende TypeWatchTerminal. Uma sandbox criada antes nunca o
	// declara: retomá-la não troca a imagem.
	FeatureWatch = "watch"
	// FeatureSuggest: atende TypeSuggestInput. Vale o mesmo para as sandboxes antigas.
	FeatureSuggest = "suggest"
	// FeatureDrive: atende TypeDriveTerminal, e marca os commits de quem conduziu.
	FeatureDrive = "drive"
	// FeatureVariables: busca as variáveis em AgentVariablesPath e atende TypeRefreshEnv.
	FeatureVariables = "variables"
	// FeatureAttachments: grava os anexos por sessão e atende TypeAttachments e
	// TypeOpenAttachment.
	FeatureAttachments = "attachments"
	// FeatureEditor: atende TypeOpenEditor.
	FeatureEditor = "editor"
)

// StatusSessionNotFound é o código WebSocket que fecha o fluxo quando a sessão
// pedida não existe.
const StatusSessionNotFound = 4404

// StatusAttachmentNotFound fecha o fluxo quando o anexo pedido não existe.
const StatusAttachmentNotFound = 4405

// Como o Relay fecha o fluxo de quem conduz: o dono digitou, ou fechou a última tela
// dele na sessão.
const (
	StatusOwnerTyped = 4410
	StatusOwnerLeft  = 4411
)

// DriveEnd é o controle de uma sessão que o Relay viu acabar. A pessoa podia estar
// desconectada na hora: quem o deu precisa saber.
type DriveEnd struct {
	// Control é o id que o control plane deu a ele.
	Control string `json:"control"`
	// OwnerLeft diz que o dono saiu; sem isso, ele digitou.
	OwnerLeft bool `json:"ownerLeft,omitempty"`
}

// maxFeatures limita o que o hello anuncia.
const maxFeatures = 32

// Códigos de erro das respostas do agentd (ControlMessage.ErrorCode).
const (
	ErrCodeSessionExists   = "session_exists"
	ErrCodeSessionNotFound = "session_not_found"
	ErrCodeInvalid         = "invalid"
	ErrCodeInternal        = "internal"
	// Recusas de TypeSuggestInput. Todas garantem que nada foi digitado.
	ErrCodeAgentBusy    = "agent_busy"
	ErrCodeAgentWaiting = "agent_waiting"
	ErrCodeAgentUnknown = "agent_unknown"
	ErrCodeDraft        = "draft"
)

// O que houve com um texto de TypeSuggestInput (ControlMessage.Delivery).
const (
	// DeliverySent chegou, e o agente começou a trabalhar.
	DeliverySent = "sent"
	// DeliveryUnsent está na linha do terminal, sem o Enter.
	DeliveryUnsent = "unsent"
	// DeliveryUnknown não se sabe se chegou.
	DeliveryUnknown = "unknown"
)

// Limites de anexos e sessões.
const (
	MaxUploadSize      = 25 << 20 // 25 MiB
	MaxFilenameLength  = 255
	MaxSessionsReport  = 200
	MaxPreviewLines    = 5
	MaxPreviewLineSize = 512
	MaxTitleLength     = 120
	MaxCommandSize     = 16 << 10
	MaxInputSize       = 16 << 10
	MaxPortsReport     = 32
	MaxEnvValue        = 8 << 10
)

// Limites de tamanho de terminal aceitos.
const (
	MinTerminalSize     = 1
	MaxTerminalSize     = 1000
	DefaultTerminalCols = 80
	DefaultTerminalRows = 24
)

// ErrInvalidMessage indica uma mensagem malformada ou com campos inválidos.
var ErrInvalidMessage = errors.New("mensagem inválida")

var idPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// SessionInfo descreve uma sessão (tmux) dentro de uma sandbox.
type SessionInfo struct {
	Name string `json:"name"`
	// Title é o assunto da sessão, quando o agente informa um.
	Title string `json:"title,omitempty"`
	// Background indica um agente em segundo plano ainda sem terminal: é
	// preciso criar a sessão de mesmo nome para abri-lo.
	Background   bool      `json:"background,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	LastActivity time.Time `json:"lastActivity"`
	// Attached é o número de terminais conectados à sessão.
	Attached int `json:"attached"`
	// Busy diz que o agente está com um comando rodando, mesmo sem nada novo na
	// tela, como uma compilação silenciosa.
	Busy bool `json:"busy,omitempty"`
	// Preview traz as últimas linhas não vazias da tela da sessão.
	Preview []string `json:"preview"`
	// Alert diz por que a sessão precisa da pessoa; nil se não precisa.
	Alert *SessionAlert `json:"alert,omitempty"`
	// Mode diz se a pessoa abriu a sessão (assisted) ou uma automação
	// (autonomous). Só o control plane preenche: o que a sandbox diz não vale.
	Mode string `json:"mode,omitempty"`
	// Input diz se o agente espera uma instrução (Input*); vazio, não se sabe. É só
	// para a tela: quem digita confere de novo, na hora.
	Input string `json:"input,omitempty"`
	// Suggestions é quantas sugestões esperam o dono. Só o control plane preenche,
	// como Mode.
	Suggestions int `json:"suggestions,omitempty"`
	// Recording diz que a sessão está sendo gravada. Só o control plane preenche, como Mode.
	Recording bool `json:"recording,omitempty"`
}

// O que o agente faz com um texto digitado agora (SessionInfo.Input).
const (
	InputReady   = "ready"   // parado, à espera de uma instrução
	InputBusy    = "busy"    // trabalhando
	InputWaiting = "waiting" // pede uma resposta: o Enter responderia por ela
)

// ValidInput confere o que uma sessão diz em Input.
func ValidInput(state string) bool {
	switch state {
	case "", InputReady, InputBusy, InputWaiting:
		return true
	}
	return false
}

// Motivos de alerta de uma sessão.
const (
	AlertApproval = "approval" // pede permissão para usar uma ferramenta
	AlertQuestion = "question"
	AlertPlan     = "plan" // espera a aprovação de um plano
	AlertError    = "error"
	AlertDone     = "done" // terminou e espera a próxima instrução
)

// SessionAlert é o aviso do agente de que a sessão precisa da pessoa.
type SessionAlert struct {
	Kind string    `json:"kind"`
	Text string    `json:"text,omitempty"`
	At   time.Time `json:"at"`
}

// ValidAlertKind confere o motivo de um alerta.
func ValidAlertKind(kind string) bool {
	switch kind {
	case AlertApproval, AlertQuestion, AlertPlan, AlertError, AlertDone:
		return true
	}
	return false
}

// ControlMessage é a mensagem JSON do canal de controle entre agentd e Relay.
type ControlMessage struct {
	Type      string `json:"type"`
	SandboxID string `json:"sandboxId,omitempty"`
	Version   string `json:"version,omitempty"`
	StreamID  string `json:"streamId,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	Session   string `json:"session,omitempty"`
	Command   string `json:"command,omitempty"`
	// Features, em hello, são os recursos que o agentd conhece (Feature*).
	Features []string `json:"features,omitempty"`
	// Agent, em create_session, é o agente que roda o comando.
	Agent     *SessionAgent `json:"agent,omitempty"`
	Text      string        `json:"text,omitempty"`
	Sessions  []SessionInfo `json:"sessions,omitempty"`
	Filename  string        `json:"filename,omitempty"`
	Size      int64         `json:"size,omitempty"`
	Error     string        `json:"error,omitempty"`
	ErrorCode string        `json:"errorCode,omitempty"`
	Cols      uint16        `json:"cols,omitempty"`
	Rows      uint16        `json:"rows,omitempty"`
	// Port é a porta de um fluxo de preview.
	Port int `json:"port,omitempty"`
	// Ports, no relatório de sessões, são as portas TCP abertas na sandbox.
	Ports []int `json:"ports,omitempty"`
	// EnvName é a variável de set_env; o valor vai em Text.
	EnvName string `json:"envName,omitempty"`
	Unset   bool   `json:"unset,omitempty"`
	// Trailers são as linhas que identificam o agente nos commits da sessão
	// criada; ver ValidTrailers.
	Trailers []string `json:"trailers,omitempty"`
	// Driver é quem conduz, em TypeDriveTerminal; ver DrivenBy.
	Driver string `json:"driver,omitempty"`
	// Data é a resposta de workspace e o pedido e a resposta de browser, em JSON; até
	// MaxWorkspaceData.
	Data json.RawMessage `json:"data,omitempty"`
	// SessionCreatedAt, em suggest_input e nos pedidos de anexos, diz qual das sessões que
	// já tiveram este nome. LineEmpty é a palavra do dono de que a linha está vazia, e
	// Delivery, a resposta: os dois são de suggest_input.
	SessionCreatedAt time.Time `json:"sessionCreatedAt,omitzero"`
	LineEmpty        bool      `json:"lineEmpty,omitempty"`
	Delivery         string    `json:"delivery,omitempty"`
}

// SessionAgent diz ao agentd qual agente a sessão abre. O comando não basta: dois
// agentes podem ter o mesmo. Um agentd sem FeatureSessionAgent ignora o campo e
// segue o PATH.
type SessionAgent struct {
	ID string `json:"id"`
	// Base é o agente da plataforma de que este herda a integração.
	Base string `json:"base,omitempty"`
	// Installed diz que ele tem instalação própria (AgentsDir/<id>): só ela vale.
	Installed bool `json:"installed,omitempty"`
	// StateEnv é a variável que aponta a pasta de login do agente, StateDir.
	StateEnv string `json:"stateEnv,omitempty"`
	StateDir string `json:"stateDir,omitempty"`
}

// Validate confere o que vira caminho e variável de ambiente da sessão.
func (a SessionAgent) Validate() error {
	switch {
	case !ValidID(a.ID), a.Base != "" && !ValidID(a.Base):
		return fmt.Errorf("%w: agente %q", ErrInvalidMessage, a.ID)
	case a.StateEnv == "" && a.StateDir == "":
		return nil
	case !envName.MatchString(a.StateEnv), !path.IsAbs(a.StateDir), path.Clean(a.StateDir) != a.StateDir:
		return fmt.Errorf("%w: pasta de login do agente %q", ErrInvalidMessage, a.ID)
	}
	return nil
}

// Limites do pedido de workspace: a resposta cabe num frame do canal de
// controle (1 MiB), e o caminho é o de um arquivo do repositório.
const (
	MaxWorkspaceData = 768 << 10
	MaxWorkspacePath = 1024
)

// NewWorkspace pede o resumo das mudanças (path vazio) ou o diff do arquivo.
func NewWorkspace(requestID, path string) ControlMessage {
	return ControlMessage{Type: TypeWorkspace, RequestID: requestID, Text: path}
}

// UploadControl é a mensagem JSON de controle dentro de um fluxo de anexo.
type UploadControl struct {
	Type    string `json:"type"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message,omitempty"`
	// Size vem em TypeAttachmentSize, antes do conteúdo.
	Size int64 `json:"size,omitempty"`
}

// Attachment é um anexo que está na sandbox.
type Attachment struct {
	// ID é o nome do arquivo gravado, com a data na frente; Name, o que a pessoa enviou.
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Size int64     `json:"size"`
	At   time.Time `json:"at"`
}

// MaxAttachments é quantos anexos TypeAttachments traz, os mais novos.
const MaxAttachments = 200

// TerminalControl é a mensagem JSON de controle dentro de um fluxo de terminal.
type TerminalControl struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// RecordingControl é a mensagem JSON, no mesmo fluxo, que avisa quem acompanha ou conduz uma
// sessão de que ela está sendo gravada (On) ou deixou de ser. Quem a envia é o control plane.
type RecordingControl struct {
	Type string `json:"type"` // ControlRecording
	On   bool   `json:"on"`
}

// ControlRecording é o tipo de RecordingControl.
const ControlRecording = "recording"

// ValidID informa se id é um identificador aceito (formato de rótulo DNS, até 63 caracteres).
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

// BackgroundPrefix começa o nome das sessões em segundo plano do agente.
const BackgroundPrefix = "bg-"

var backgroundPattern = regexp.MustCompile(`^bg-([0-9a-f]{8})$`)

// BackgroundID extrai o id do agente do nome de uma sessão em segundo plano.
func BackgroundID(session string) (string, bool) {
	m := backgroundPattern.FindStringSubmatch(session)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// ValidSize informa se cols e rows estão dentro dos limites aceitos.
func ValidSize(cols, rows uint16) bool {
	return cols >= MinTerminalSize && cols <= MaxTerminalSize &&
		rows >= MinTerminalSize && rows <= MaxTerminalSize
}

// NewHello cria a mensagem de apresentação enviada pelo agentd ao conectar, com os
// recursos que ele conhece.
func NewHello(sandboxID, version string, features ...string) ControlMessage {
	return ControlMessage{Type: TypeHello, SandboxID: sandboxID, Version: version, Features: features}
}

// ValidFilename informa se name é um nome de arquivo simples aceito para anexos
// (sem separadores de caminho, sem caracteres de controle, sem "." ou "..").
func ValidFilename(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > MaxFilenameLength {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return strings.TrimSpace(name) != ""
}

// VisibleName troca o que não se vê num nome de arquivo por um símbolo: um caractere de
// direção faria "nota-<inversão>fdp.exe" parecer um PDF.
func VisibleName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || Invisible(r) {
			return utf8.RuneError
		}
		return r
	}, name)
}

// Invisible diz se r, que não é de controle nem de formatação, ainda assim não se vê, ou
// cada programa mostra de um jeito.
func Invisible(r rune) bool {
	switch r {
	case '\u034f', '\u115f', '\u1160', '\u17b4', '\u17b5', '\u2028', '\u2029', '\u2800', '\u3164', '\uffa0', '\U00016fe4', '\U0001d159', utf8.RuneError:
		return true
	}
	return unicode.In(r, unicode.Variation_Selector, unicode.Co, unicode.Cn)
}

// NewOpenTerminal cria o pedido do Relay para o agentd abrir um terminal na sessão.
func NewOpenTerminal(streamID, session string, cols, rows uint16) ControlMessage {
	return ControlMessage{Type: TypeOpenTerminal, StreamID: streamID, Session: session, Cols: cols, Rows: rows}
}

// NewWatchTerminal pede a saída da sessão, para quem só acompanha.
func NewWatchTerminal(streamID, session string) ControlMessage {
	return ControlMessage{Type: TypeWatchTerminal, StreamID: streamID, Session: session}
}

// NewDriveTerminal pede a sessão para driver a conduzir.
func NewDriveTerminal(streamID, session, driver string) ControlMessage {
	return ControlMessage{Type: TypeDriveTerminal, StreamID: streamID, Session: session, Driver: driver}
}

// NewCreateSession pede ao agentd uma nova sessão; name vazio deixa o agentd
// escolher e command vazio usa o comando inicial padrão da sandbox. Sem agent, o
// executável é o primeiro do PATH. trailers são as linhas que identificam o
// agente nos commits da sessão.
func NewCreateSession(requestID, name, command string, agent *SessionAgent, trailers []string) ControlMessage {
	return ControlMessage{Type: TypeCreateSession, RequestID: requestID, Session: name, Command: command, Agent: agent, Trailers: trailers}
}

// NewSendInput pede ao agentd que digite text (seguido de Enter) na sessão.
func NewSendInput(requestID, session, text string) ControlMessage {
	return ControlMessage{Type: TypeSendInput, RequestID: requestID, Session: session, Text: text}
}

// NewSuggestInput pede ao agentd que digite text, se o agente espera uma instrução na
// sessão nascida em born.
func NewSuggestInput(requestID, session string, born time.Time, text string, lineEmpty bool) ControlMessage {
	return ControlMessage{Type: TypeSuggestInput, RequestID: requestID, Session: session, SessionCreatedAt: born, Text: text, LineEmpty: lineEmpty}
}

// NewKillSession pede ao agentd que encerre uma sessão.
func NewKillSession(requestID, name string) ControlMessage {
	return ControlMessage{Type: TypeKillSession, RequestID: requestID, Session: name}
}

// NewOpenUpload pede ao agentd que abra um fluxo para receber um anexo. session é
// aquela em que a pessoa o anexou; vazia, ele fica sem sessão.
func NewOpenUpload(streamID, session, filename string, size int64) ControlMessage {
	return ControlMessage{Type: TypeOpenUpload, StreamID: streamID, Session: session, Filename: filename, Size: size}
}

// NewAttachments pede os anexos enviados na sessão nascida em born.
func NewAttachments(requestID, session string, born time.Time) ControlMessage {
	return ControlMessage{Type: TypeAttachments, RequestID: requestID, Session: session, SessionCreatedAt: born}
}

// NewOpenAttachment pede o conteúdo de um deles.
func NewOpenAttachment(streamID, session string, born time.Time, id string) ControlMessage {
	return ControlMessage{Type: TypeOpenAttachment, StreamID: streamID, Session: session, SessionCreatedAt: born, Filename: id}
}

// NewSessions cria o relatório de sessões enviado pelo agentd.
func NewSessions(sessions []SessionInfo) ControlMessage {
	return ControlMessage{Type: TypeSessions, Sessions: sessions}
}

// NewToken apresenta o token novo na conexão que já está aberta.
func NewToken(token string) ControlMessage { return ControlMessage{Type: TypeToken, Text: token} }

// maxToken limita o token apresentado por NewToken.
const maxToken = 512

// NewOpenPort pede ao agentd que ligue o fluxo à porta TCP da sandbox.
func NewOpenPort(streamID string, port int) ControlMessage {
	return ControlMessage{Type: TypeOpenPort, StreamID: streamID, Port: port}
}

// NewOpenEditor pede ao agentd que atenda por SSH o editor da pessoa.
func NewOpenEditor(streamID string) ControlMessage {
	return ControlMessage{Type: TypeOpenEditor, StreamID: streamID}
}

// NewSetEnv pede ao agentd que grave a variável.
func NewSetEnv(requestID, name, value string) ControlMessage {
	return ControlMessage{Type: TypeSetEnv, RequestID: requestID, EnvName: name, Text: value}
}

// NewSessionNote anota na sessão uma pergunta ou a variável que ela espera.
func NewSessionNote(requestID, session, text, want string) ControlMessage {
	return ControlMessage{Type: TypeSessionNote, RequestID: requestID, Session: session, Text: text, EnvName: want}
}

// NewApplyProfile pede que a sandbox aplique o perfil de agora.
func NewApplyProfile(requestID string) ControlMessage {
	return ControlMessage{Type: TypeApplyProfile, RequestID: requestID}
}

// NewRefreshEnv pede que a sandbox busque as variáveis de agora.
func NewRefreshEnv(requestID string) ControlMessage {
	return ControlMessage{Type: TypeRefreshEnv, RequestID: requestID}
}

// MaxNoteText limita o texto de uma anotação, que vira o texto do alerta.
const MaxNoteText = 1024

// NewUnsetEnv pede ao agentd que apague a variável.
func NewUnsetEnv(requestID, name string) ControlMessage {
	return ControlMessage{Type: TypeSetEnv, RequestID: requestID, EnvName: name, Unset: true}
}

// envName é o formato aceito pelo shell: o agentd escreve export NOME=...
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// ValidPort informa se port é uma porta TCP.
func ValidPort(port int) bool { return port >= 1 && port <= 65535 }

// NewReply cria a resposta do agentd a um pedido; errMsg vazio indica sucesso.
func NewReply(requestID, session, errMsg string) ControlMessage {
	return ControlMessage{Type: TypeReply, RequestID: requestID, Session: session, Error: errMsg}
}

// Validate verifica se a mensagem de controle é coerente com o seu tipo.
func (m ControlMessage) Validate() error {
	switch m.Type {
	case TypeHello:
		if len(m.Features) > maxFeatures {
			return fmt.Errorf("%w: recursos", ErrInvalidMessage)
		}
		return requireID("sandboxId", m.SandboxID)
	case TypeToken:
		if m.Text == "" || len(m.Text) > maxToken {
			return fmt.Errorf("%w: token", ErrInvalidMessage)
		}
	case TypeOpenTerminal:
		if err := requireID("streamId", m.StreamID); err != nil {
			return err
		}
		if err := requireID("session", m.Session); err != nil {
			return err
		}
		if !ValidSize(m.Cols, m.Rows) {
			return fmt.Errorf("%w: tamanho %dx%d", ErrInvalidMessage, m.Cols, m.Rows)
		}
	case TypeWatchTerminal, TypeDriveTerminal:
		if m.Type == TypeDriveTerminal && !ValidTrailers([]string{DrivenBy(m.Driver)}) {
			return fmt.Errorf("%w: driver %q", ErrInvalidMessage, m.Driver)
		}
		if err := requireID("streamId", m.StreamID); err != nil {
			return err
		}
		return requireID("session", m.Session)
	case TypeCreateSession:
		if m.Session != "" && !ValidID(m.Session) {
			return fmt.Errorf("%w: session %q", ErrInvalidMessage, m.Session)
		}
		if len(m.Command) > MaxCommandSize {
			return fmt.Errorf("%w: comando grande demais", ErrInvalidMessage)
		}
		if !ValidTrailers(m.Trailers) {
			return fmt.Errorf("%w: marca dos commits", ErrInvalidMessage)
		}
		if m.Agent != nil {
			if err := m.Agent.Validate(); err != nil {
				return err
			}
		}
		return requireID("requestId", m.RequestID)
	case TypeSendInput, TypeSuggestInput:
		if err := requireID("requestId", m.RequestID); err != nil {
			return err
		}
		if m.Text == "" || len(m.Text) > MaxInputSize {
			return fmt.Errorf("%w: texto vazio ou grande demais", ErrInvalidMessage)
		}
		return requireID("session", m.Session)
	case TypeKillSession:
		if err := requireID("requestId", m.RequestID); err != nil {
			return err
		}
		return requireID("session", m.Session)
	case TypeOpenUpload:
		return validateUpload(m)
	case TypeAttachments:
		if err := requireID("requestId", m.RequestID); err != nil {
			return err
		}
		return requireSession(m)
	case TypeOpenAttachment:
		if err := requireID("streamId", m.StreamID); err != nil {
			return err
		}
		if !ValidFilename(m.Filename) {
			return fmt.Errorf("%w: filename %q", ErrInvalidMessage, m.Filename)
		}
		return requireSession(m)
	case TypeOpenPort:
		if !ValidPort(m.Port) {
			return fmt.Errorf("%w: porta %d", ErrInvalidMessage, m.Port)
		}
		return requireID("streamId", m.StreamID)
	case TypeOpenEditor:
		return requireID("streamId", m.StreamID)
	case TypeSetEnv:
		if !envName.MatchString(m.EnvName) || len(m.Text) > MaxEnvValue || (m.Unset && m.Text != "") {
			return fmt.Errorf("%w: variável", ErrInvalidMessage)
		}
		return requireID("requestId", m.RequestID)
	case TypeSessionNote:
		if (m.Text == "" && m.EnvName == "") || len(m.Text) > MaxNoteText || (m.EnvName != "" && !envName.MatchString(m.EnvName)) {
			return fmt.Errorf("%w: anotação", ErrInvalidMessage)
		}
		if err := requireID("session", m.Session); err != nil {
			return err
		}
		return requireID("requestId", m.RequestID)
	case TypeSessions:
		if !validPorts(m.Ports) {
			return fmt.Errorf("%w: portas", ErrInvalidMessage)
		}
		return validateSessions(m.Sessions)
	case TypeWorkspace:
		if len(m.Text) > MaxWorkspacePath || strings.ContainsFunc(m.Text, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return fmt.Errorf("%w: caminho", ErrInvalidMessage)
		}
		return requireID("requestId", m.RequestID)
	case TypeApplyProfile, TypeRefreshEnv:
		return requireID("requestId", m.RequestID)
	case TypeBrowser:
		if m.Session != "" && !ValidID(m.Session) {
			return fmt.Errorf("%w: session %q", ErrInvalidMessage, m.Session)
		}
		if _, err := m.Browser(); err != nil {
			return err
		}
		return requireID("requestId", m.RequestID)
	case TypeReply:
		if len(m.Data) > MaxWorkspaceData {
			return fmt.Errorf("%w: resposta grande demais", ErrInvalidMessage)
		}
		return requireID("requestId", m.RequestID)
	default:
		return fmt.Errorf("%w: tipo %q desconhecido", ErrInvalidMessage, m.Type)
	}
	return nil
}

func validPorts(ports []int) bool {
	if len(ports) > MaxPortsReport {
		return false
	}
	for _, p := range ports {
		if !ValidPort(p) {
			return false
		}
	}
	return true
}

func requireID(field, value string) error {
	if !ValidID(value) {
		return fmt.Errorf("%w: %s %q", ErrInvalidMessage, field, value)
	}
	return nil
}

// requireSession exige a sessão e quando ela nasceu.
func requireSession(m ControlMessage) error {
	if m.SessionCreatedAt.IsZero() {
		return fmt.Errorf("%w: início da sessão", ErrInvalidMessage)
	}
	return requireID("session", m.Session)
}

func validateUpload(m ControlMessage) error {
	if m.Session != "" && !ValidID(m.Session) {
		return fmt.Errorf("%w: session %q", ErrInvalidMessage, m.Session)
	}
	if err := requireID("streamId", m.StreamID); err != nil {
		return err
	}
	if !ValidFilename(m.Filename) {
		return fmt.Errorf("%w: filename %q", ErrInvalidMessage, m.Filename)
	}
	if m.Size <= 0 || m.Size > MaxUploadSize {
		return fmt.Errorf("%w: tamanho de anexo %d", ErrInvalidMessage, m.Size)
	}
	return nil
}

func validateSessions(sessions []SessionInfo) error {
	if len(sessions) > MaxSessionsReport {
		return fmt.Errorf("%w: %d sessões excede o limite", ErrInvalidMessage, len(sessions))
	}
	for _, s := range sessions {
		if err := requireID("session", s.Name); err != nil {
			return err
		}
		if utf8.RuneCountInString(s.Title) > MaxTitleLength {
			return fmt.Errorf("%w: título de %q grande demais", ErrInvalidMessage, s.Name)
		}
		if s.Alert != nil && (!ValidAlertKind(s.Alert.Kind) || utf8.RuneCountInString(s.Alert.Text) > MaxTitleLength) {
			return fmt.Errorf("%w: alerta de %q inválido", ErrInvalidMessage, s.Name)
		}
		if !ValidInput(s.Input) {
			return fmt.Errorf("%w: estado de %q inválido", ErrInvalidMessage, s.Name)
		}
		if len(s.Preview) > MaxPreviewLines {
			return fmt.Errorf("%w: preview de %q grande demais", ErrInvalidMessage, s.Name)
		}
	}
	return nil
}

// Validate verifica se a mensagem de controle do terminal é suportada e coerente.
func (c TerminalControl) Validate() error {
	if c.Type != TypeResize {
		return fmt.Errorf("%w: tipo %q desconhecido", ErrInvalidMessage, c.Type)
	}
	if !ValidSize(c.Cols, c.Rows) {
		return fmt.Errorf("%w: tamanho %dx%d", ErrInvalidMessage, c.Cols, c.Rows)
	}
	return nil
}
