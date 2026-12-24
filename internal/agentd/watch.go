package agentd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// sizeInterval é de quanto em quanto tempo quem acompanha recebe a mudança de
// tamanho da tela; watchReadLimit é o que se aceita receber dele, só para
// descartar.
const (
	sizeInterval   = time.Second
	watchReadLimit = 4 << 10
)

// Visit é a entrada de outra pessoa numa sessão.
type Visit struct {
	Command    []string
	Cols, Rows uint16
	// Entered avisa que o terminal já mostra a sessão, e Left, que ele fechou.
	Entered, Left func()
}

// visits são as entradas numa sessão. O tmux conta a chegada de um cliente como
// uso, mesmo o que só lê; sem o desconto, reconectar bastaria para a sandbox
// nunca ser suspensa por falta de uso.
type visits struct {
	// before é o último uso de verdade, e from e to, quando as entradas o
	// encobriram. Enquanto open houver uma pela metade, não há fim.
	before, from, to time.Time
	open             int
}

// hides diz se a atividade at é só a entrada de quem vê. O tmux conta em segundos.
func (v *visits) hides(at time.Time) bool {
	return !at.Before(v.from) && (v.open > 0 || !at.After(v.to))
}

// Watch prepara um cliente que não digita e não muda o tamanho da tela de quem
// está usando a sessão.
//
// O TERM é um que não recebe a área de transferência (OSC 52): o que a pessoa
// copia na sessão não chega a quem vê. -T devolve as cores que ele perderia.
func (t *TmuxSessions) Watch(ctx context.Context, name string) (Visit, error) {
	v, activity, err := t.enter(ctx, name, "read-only,ignore-size")
	if err != nil {
		return Visit{}, err
	}
	done := t.visit(name, activity)
	v.Entered, v.Left = done, done
	return v, nil
}

// Drive é o Watch de quem também digita. Ele conta como uso da sessão.
func (t *TmuxSessions) Drive(ctx context.Context, name string) (Visit, error) {
	v, _, err := t.enter(ctx, name, "ignore-size")
	v.Entered, v.Left = func() {}, func() {}
	return v, err
}

// enter confere a sessão e monta o cliente com as opções flags. Diz também quando ela
// foi usada por último.
func (t *TmuxSessions) enter(ctx context.Context, name, flags string) (Visit, time.Time, error) {
	t.mu.Lock()
	pane := t.created[name]
	t.mu.Unlock()
	if pane == "" {
		return Visit{}, time.Time{}, fmt.Errorf("%w: %s", ErrSessionNotFound, name)
	}
	fields, err := t.describe(ctx, name, paneFormat+"\t#{session_activity}\t"+sizeFormat)
	if err != nil {
		return Visit{}, time.Time{}, err
	}
	if len(fields) != 5 || fields[0] != pane {
		return Visit{}, time.Time{}, fmt.Errorf("%w: %s", ErrSessionNotFound, name)
	}
	cols, rows, err := parseScreenSize(fields[2:])
	if err != nil {
		return Visit{}, time.Time{}, err
	}
	return Visit{
		Command: []string{
			"env", "TERM=screen-256color", "tmux", "-L", t.Socket, "-T", "RGB,strikethrough",
			"attach-session", "-f", flags, "-t", "=" + name,
		},
		Cols: cols, Rows: rows,
	}, unixTime(fields[1]), nil
}

// visit anota uma entrada e devolve como dizer que ela terminou; repetir não faz nada.
func (t *TmuxSessions) visit(name string, activity time.Time) (entered func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.visits == nil {
		t.visits = map[string]*visits{}
	}
	v := t.visits[name]
	if v == nil || !v.hides(activity) {
		open := 0
		if v != nil {
			open = v.open
		}
		v = &visits{before: activity, from: time.Now().Truncate(time.Second), open: open}
		t.visits[name] = v
	}
	v.open++
	done := false
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if v := t.visits[name]; !done && v != nil {
			done = true
			v.open--
			v.to = time.Now()
		}
	}
}

// discountVisits tira da lista o efeito de quem só vê: ele não é um terminal
// conectado nem uso da sessão.
func (t *TmuxSessions) discountVisits(ctx context.Context, sessions []protocol.SessionInfo) error {
	t.mu.Lock()
	visited := len(t.visits) > 0
	t.mu.Unlock()
	if !visited {
		return nil
	}
	out, err := t.run(ctx, "list-clients", "-F", "#{client_readonly}\t#{session_name}")
	if err != nil && !noServer(err) {
		return err
	}
	watching := map[string]int{}
	for line := range strings.Lines(string(out)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "1\t"); ok {
			watching[name]++
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	kept := map[string]*visits{}
	for i := range sessions {
		s := &sessions[i]
		s.Attached = max(0, s.Attached-watching[s.Name])
		v := t.visits[s.Name]
		if v == nil {
			continue
		}
		hidden := v.hides(s.LastActivity)
		if hidden {
			s.LastActivity = v.before
		}
		if hidden || v.open > 0 || watching[s.Name] > 0 {
			kept[s.Name] = v
		}
	}
	t.visits = kept
	return nil
}

// sizeFormat é o tamanho da janela e quantas linhas a barra do tmux ocupa.
const sizeFormat = "#{window_width}\t#{window_height}\t#{status}"

// ScreenSize é o tamanho que um cliente precisa ter para ver a janela inteira.
func (t *TmuxSessions) ScreenSize(ctx context.Context, name string) (cols, rows uint16, err error) {
	fields, err := t.describe(ctx, name, sizeFormat)
	if err != nil {
		return 0, 0, err
	}
	return parseScreenSize(fields)
}

func (t *TmuxSessions) describe(ctx context.Context, name, format string) ([]string, error) {
	out, err := t.run(ctx, "display-message", "-p", "-t", "="+name+":", format)
	if err != nil {
		if strings.Contains(err.Error(), "can't find") || noServer(err) {
			return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, name)
		}
		return nil, err
	}
	return strings.Split(strings.TrimSpace(string(out)), "\t"), nil
}

func parseScreenSize(fields []string) (cols, rows uint16, err error) {
	if len(fields) == 3 {
		w, errW := strconv.ParseUint(fields[0], 10, 16)
		h, errH := strconv.ParseUint(fields[1], 10, 16)
		bar, errBar := strconv.ParseUint(fields[2], 10, 8)
		if fields[2] == "on" {
			bar = 1
		} else if errBar != nil {
			bar = 0
		}
		if errW == nil && errH == nil && protocol.ValidSize(uint16(w), uint16(h+bar)) {
			return uint16(w), uint16(h + bar), nil
		}
	}
	return 0, 0, fmt.Errorf("agentd: tamanho de tela inesperado: %q", fields)
}

// serveWatch envia a tela da sessão a quem só vê, até um dos lados terminar.
func (a *Agent) serveWatch(ctx context.Context, msg protocol.ControlMessage) error {
	return a.serveVisit(ctx, msg, a.sessions.Watch, watchReadLimit, nil)
}

// serveDrive é o serveWatch de quem conduz: as teclas vão para a sessão. A primeira
// marca os commits da sandbox, que passam a dizer quem mais a conduziu. O que parece
// resposta do terminal não marca, e por isso também não segue.
func (a *Agent) serveDrive(ctx context.Context, msg protocol.ControlMessage) error {
	marked := false
	return a.serveVisit(ctx, msg, a.sessions.Drive, streamReadLimit, func(term Terminal, data []byte) error {
		if len(data) == 0 || protocol.AutomaticInput(data) {
			return nil
		}
		if !marked && a.cfg.OnDriver != nil {
			a.cfg.OnDriver(msg.Driver)
			marked = true
		}
		if a.cfg.OnInput != nil {
			a.cfg.OnInput(msg.Session, data)
		}
		_, err := term.Write(data)
		return err
	})
}

// serveVisit mostra a sessão a outra pessoa. typed recebe as teclas dela; nil as descarta.
func (a *Agent) serveVisit(ctx context.Context, msg protocol.ControlMessage, enter func(context.Context, string) (Visit, error), limit int64, typed func(Terminal, []byte) error) error {
	conn, err := a.dial(ctx, "/v1/agent/streams/"+msg.StreamID, dialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(limit)

	visit, err := enter(ctx, msg.Session)
	if err != nil {
		conn.Close(StatusSessionNotFound, "sessão não encontrada")
		return err
	}
	defer visit.Left()
	term, err := a.spawner.Spawn(visit.Command, visit.Cols, visit.Rows)
	if err != nil {
		conn.Close(websocket.StatusInternalError, "falha ao iniciar o terminal")
		return err
	}
	defer term.Close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	size := protocol.TerminalControl{Type: protocol.TypeSize, Cols: visit.Cols, Rows: visit.Rows}
	if err := wsjson.Write(ctx, conn, size); err != nil {
		return err
	}
	go a.followSize(ctx, conn, term, msg.Session, size)
	go func() {
		_ = copyTerminalToConn(ctx, &firstRead{Terminal: term, seen: visit.Entered}, conn)
		conn.Close(websocket.StatusNormalClosure, "")
	}()
	// De quem só vê, ler apenas mostra quando ele foi embora. O tamanho da tela é o do
	// dono: um frame de texto não muda nada.
	for {
		typ, data, err := conn.Read(ctx)
		if err == nil && typed != nil && typ == websocket.MessageBinary {
			err = typed(term, data)
		}
		if err != nil {
			if isExpectedEnd(err) {
				return nil
			}
			return err
		}
	}
}

// followSize mantém o terminal de quem vê do tamanho da tela de quem usa. Sozinho
// na sessão, um cliente menor que ela a encolheria.
func (a *Agent) followSize(ctx context.Context, conn *websocket.Conn, term Terminal, session string, last protocol.TerminalControl) {
	tick := time.NewTicker(sizeInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		cols, rows, err := a.sessions.ScreenSize(ctx, session)
		if err != nil || cols == last.Cols && rows == last.Rows {
			continue // a sessão que acabou fecha o terminal sozinha
		}
		last.Cols, last.Rows = cols, rows
		// O tamanho vai antes: o que o tmux redesenhar já cabe na tela de quem vê.
		if wsjson.Write(ctx, conn, last) != nil || term.Resize(cols, rows) != nil {
			return
		}
	}
}

// firstRead avisa quando o terminal mostra algo pela primeira vez.
type firstRead struct {
	Terminal
	seen func()
}

func (f *firstRead) Read(p []byte) (int, error) {
	n, err := f.Terminal.Read(p)
	f.seen()
	return n, err
}
