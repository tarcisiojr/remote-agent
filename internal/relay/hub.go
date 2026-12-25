package relay

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// ErrSandboxNotFound indica que não há agentd conectado com o id pedido.
var ErrSandboxNotFound = errors.New("sandbox não conectada")

// ErrStreamNotFound indica que não há fluxo pendente com o id pedido.
var ErrStreamNotFound = errors.New("fluxo não encontrado")

// SandboxInfo descreve uma sandbox com agentd conectado e suas sessões.
type SandboxInfo struct {
	ID          string                 `json:"id"`
	Version     string                 `json:"version"`
	ConnectedAt time.Time              `json:"connectedAt"`
	Sessions    []protocol.SessionInfo `json:"sessions"`
	// Reported diz se o agentd já mandou o primeiro relatório desta conexão.
	Reported bool `json:"reported"`
	// Ports são as portas TCP abertas na sandbox, que podem ir ao preview.
	Ports []int `json:"ports,omitempty"`
	// Terminals é quantas telas o dono tem abertas em cada sessão.
	Terminals map[string]int `json:"terminals,omitempty"`
	// Drives diz se o agentd atende quem conduz, e DriveEnds, os controles que o dono
	// tirou, por sessão.
	Drives    bool                         `json:"drives,omitempty"`
	DriveEnds map[string]protocol.DriveEnd `json:"driveEnds,omitempty"`
	// RelayDrives é sempre verdadeiro: um Relay de antes deste recurso não o envia, e o
	// control plane não culpa a sandbox pela falta de Drives.
	RelayDrives bool `json:"relayDrives"`
	// Attachments diz se o agentd separa os anexos por sessão e os mostra.
	Attachments bool `json:"attachments,omitempty"`
	// Variables diz se o agentd busca as variáveis da sandbox.
	Variables bool `json:"variables,omitempty"`
	// Editor diz se o agentd atende o editor da pessoa.
	Editor bool `json:"editor,omitempty"`
	// Editors é quantas conexões de editor estão abertas. Quem conta é o Relay: a sandbox não
	// consegue se manter ligada dizendo que há uma.
	Editors int `json:"editors,omitempty"`
	// EditorSeenAt é quando a última conexão de editor fechou. Um Relay que acabou de subir não
	// sabe se havia uma: vale quando ele viu a sandbox pela primeira vez.
	EditorSeenAt *time.Time `json:"editorSeenAt,omitempty"`
}

// agentSession é a conexão de controle de um agentd.
type agentSession struct {
	info SandboxInfo
	conn *websocket.Conn
	// features são os recursos que o agentd declarou ao conectar.
	features []string
	// expires recebe a nova validade quando o agentd renova o token.
	expires chan time.Time
	// webEditor diz que é o ambiente de um editor no navegador, que não é uma sandbox: fica
	// fora das listas.
	webEditor bool
}

// streamHandoff entrega a conexão de dados do agentd ao handler que pediu o fluxo.
// O handler do agentd espera em done até o uso do fluxo terminar.
type streamHandoff struct {
	conn *websocket.Conn
	done chan struct{}
}

// pendingStream é um fluxo pedido ao agentd e ainda não conectado.
// Quem pediu fecha abandoned quando deixa de esperar, o que libera o
// handler do agentd caso ele chegue tarde.
type pendingStream struct {
	sandboxID string
	handoff   chan streamHandoff
	abandoned chan struct{}
}

// Hub guarda as sandboxes conectadas, os fluxos à espera do agentd e as
// respostas pendentes de comandos. É seguro para uso concorrente.
type Hub struct {
	mu      sync.Mutex
	agents  map[string]*agentSession
	pending map[string]*pendingStream
	replies map[string]chan protocol.ControlMessage
	// streams são os terminais, anexos e previews abertos, por conexão.
	streams map[*websocket.Conn]string
	// editors são as conexões de editor abertas em cada sandbox.
	editors map[string]int
	// editorSeen é o EditorSeenAt de cada sandbox. Não sai daqui quando ela se desconecta: a que
	// reconectasse sem parar se manteria ligada.
	editorSeen map[string]time.Time
	now        func() time.Time
}

// NewHub cria um Hub vazio.
func NewHub() *Hub {
	return &Hub{
		agents:  make(map[string]*agentSession),
		pending: make(map[string]*pendingStream),
		replies: make(map[string]chan protocol.ControlMessage),
		streams: make(map[*websocket.Conn]string),
		editors: make(map[string]int), editorSeen: make(map[string]time.Time), now: time.Now,
	}
}

// register adiciona a sessão; se já existir uma com o mesmo id, a antiga é devolvida
// para que o chamador a encerre (o agentd reconectou).
func (h *Hub) register(s *agentSession) (replaced *agentSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	replaced = h.agents[s.info.ID]
	h.agents[s.info.ID] = s
	if _, seen := h.editorSeen[s.info.ID]; !seen && s.info.Editor {
		h.editorSeen[s.info.ID] = h.now()
	}
	return replaced
}

// unregister remove a sessão apenas se ela ainda for a registrada para o id.
func (h *Hub) unregister(s *agentSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.agents[s.info.ID] == s {
		delete(h.agents, s.info.ID)
	}
}

// openStream registra um fluxo aberto; closed o esquece.
func (h *Hub) openStream(sandboxID string, conn *websocket.Conn) (closed func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.streams[conn] = sandboxID
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.streams, conn)
	}
}

// openEditor conta uma conexão de editor; closed a desconta.
func (h *Hub) openEditor(sandboxID string) (closed func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.editors[sandboxID]++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.editors[sandboxID]--; h.editors[sandboxID] == 0 {
			delete(h.editors, sandboxID)
			h.editorSeen[sandboxID] = h.now()
		}
	}
}

// disconnect derruba a conexão e os fluxos da sandbox. Não espera o outro lado
// se despedir: quem foi revogado não decide quando sair.
func (h *Hub) disconnect(sandboxID string) {
	h.mu.Lock()
	var conns []*websocket.Conn
	if a := h.agents[sandboxID]; a != nil {
		conns = append(conns, a.conn)
	}
	for conn, id := range h.streams {
		if id == sandboxID {
			conns = append(conns, conn)
		}
	}
	h.mu.Unlock()
	for _, conn := range conns {
		_ = conn.CloseNow()
	}
}

// updateSessions guarda o último relatório de sessões e portas do agentd.
func (h *Hub) updateSessions(s *agentSession, sessions []protocol.SessionInfo, ports []int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s.info.Sessions, s.info.Ports, s.info.Reported = sessions, ports, true
}

// List devolve as sandboxes conectadas, ordenadas por id.
func (h *Hub) List() []SandboxInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]SandboxInfo, 0, len(h.agents))
	for _, s := range h.agents {
		if s.webEditor {
			continue
		}
		info := s.info
		info.Sessions = append([]protocol.SessionInfo{}, s.info.Sessions...)
		info.Ports = append([]int(nil), s.info.Ports...)
		info.Editors = h.editors[info.ID]
		if seen, ok := h.editorSeen[info.ID]; ok {
			info.EditorSeenAt = &seen
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count diz quantas sandboxes estão conectadas.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, s := range h.agents {
		if !s.webEditor {
			n++
		}
	}
	return n
}

// Has informa se há agentd conectado para a sandbox.
func (h *Hub) Has(sandboxID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.agents[sandboxID]
	return ok
}

func (h *Hub) agent(sandboxID string) (*agentSession, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	a, ok := h.agents[sandboxID]
	if !ok {
		return nil, ErrSandboxNotFound
	}
	return a, nil
}

// tellLimit é até quando uma mensagem espera a sandbox recebê-la.
const tellLimit = 10 * time.Second

// tell manda uma mensagem ao agentd. O prazo é dela, e não de quem pediu: um contexto que
// acaba no meio da escrita fecha a conexão, que é de todos os que usam a sandbox.
func (a *agentSession) tell(ctx context.Context, msg protocol.ControlMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tellLimit)
	defer cancel()
	return wsjson.Write(ctx, a.conn, msg)
}

// requestStream reserva o fluxo msg.StreamID e envia o pedido ao agentd.
// O chamador deve fechar abandoned do fluxo devolvido quando parar de esperar.
func (h *Hub) requestStream(ctx context.Context, sandboxID string, msg protocol.ControlMessage) (*pendingStream, error) {
	agent, err := h.agent(sandboxID)
	if err != nil {
		return nil, err
	}
	ps := &pendingStream{sandboxID: sandboxID, handoff: make(chan streamHandoff), abandoned: make(chan struct{})}
	h.mu.Lock()
	h.pending[msg.StreamID] = ps
	h.mu.Unlock()

	if err := agent.tell(ctx, msg); err != nil {
		h.cancelStream(msg.StreamID)
		return nil, err
	}
	return ps, nil
}

// takeStream remove e devolve o fluxo pendente, desde que ele tenha sido pedido
// à sandbox informada (uma sandbox não pode pegar o fluxo de outra).
func (h *Hub) takeStream(streamID, sandboxID string) (*pendingStream, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ps, ok := h.pending[streamID]
	if !ok || ps.sandboxID != sandboxID {
		return nil, ErrStreamNotFound
	}
	delete(h.pending, streamID)
	return ps, nil
}

// cancelStream descarta um fluxo pendente que não será mais usado.
func (h *Hub) cancelStream(streamID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.pending, streamID)
}

// call envia um comando ao agentd e espera a resposta com o mesmo RequestID.
func (h *Hub) call(ctx context.Context, sandboxID string, msg protocol.ControlMessage) (protocol.ControlMessage, error) {
	agent, err := h.agent(sandboxID)
	if err != nil {
		return protocol.ControlMessage{}, err
	}
	ch := make(chan protocol.ControlMessage, 1)
	h.mu.Lock()
	h.replies[msg.RequestID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.replies, msg.RequestID)
		h.mu.Unlock()
	}()

	if err := agent.tell(ctx, msg); err != nil {
		return protocol.ControlMessage{}, err
	}
	select {
	case reply := <-ch:
		return reply, nil
	case <-ctx.Done():
		return protocol.ControlMessage{}, ctx.Err()
	}
}

// deliverReply entrega uma resposta do agentd a quem a espera.
// Devolve false se ninguém espera (resposta atrasada ou desconhecida).
func (h *Hub) deliverReply(msg protocol.ControlMessage) bool {
	h.mu.Lock()
	ch, ok := h.replies[msg.RequestID]
	h.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- msg:
		return true
	default:
		return false
	}
}
