package agentd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"remote-agents/internal/protocol"
)

// ErrSessionNotFound indica que a sessão pedida não existe.
var ErrSessionNotFound = errors.New("sessão não encontrada")

// ErrInvalidSessionName indica um nome de sessão fora do formato aceito.
var ErrInvalidSessionName = errors.New("nome de sessão inválido")

// ErrNoAgentCommand indica uma sessão sem agente: sessões nunca abrem um shell.
var ErrNoAgentCommand = errors.New("a sessão precisa de um agente (comando inicial)")

// ErrAgentMissing indica um agente que não está nesta sandbox: instalado
// depois que ela foi criada, ou fora da imagem do blueprint.
var ErrAgentMissing = errors.New("o agente não está instalado nesta sandbox; crie uma sandbox nova para usá-lo")

// ErrSessionExists indica que já existe uma sessão com o nome pedido.
var ErrSessionExists = errors.New("sessão já existe")

// MCPConfigEnv é a variável de cada sessão com o caminho da configuração do
// Platform MCP no formato do Claude Code.
const MCPConfigEnv = "AGENTD_MCP_CONFIG"

// SessionManager cria, lista e encerra as sessões de uma sandbox.
type SessionManager interface {
	List(ctx context.Context) ([]protocol.SessionInfo, error)
	// Create abre uma sessão; command vazio usa o comando inicial padrão.
	// agent diz qual agente ele é; nil deixa o executável por conta do PATH.
	Create(ctx context.Context, name, command string, agent *protocol.SessionAgent) (string, error)
	Kill(ctx context.Context, name string) error
	// SendInput digita o texto na sessão e tecla Enter.
	SendInput(ctx context.Context, name, text string) error
	// Suggest digita um texto que o dono aceitou, só com o agente à espera de uma
	// instrução; ver TmuxSessions.Suggest.
	Suggest(ctx context.Context, s Suggestion) (delivery string, err error)
	// AttachCommand devolve o comando que anexa um terminal à sessão.
	AttachCommand(name string) []string
	// Watch prepara a entrada de quem só vê; ErrSessionNotFound se ela não existe.
	Watch(ctx context.Context, name string) (Visit, error)
	// Drive prepara a de quem conduz a sessão de outra pessoa, que também digita.
	Drive(ctx context.Context, name string) (Visit, error)
	// ScreenSize é o tamanho atual da tela da sessão.
	ScreenSize(ctx context.Context, name string) (cols, rows uint16, err error)
}

// Runner executa o tmux com os argumentos dados e devolve a saída padrão.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// TmuxSessions implementa SessionManager com sessões tmux num socket próprio,
// isolado de qualquer tmux que o usuário rode por conta própria.
type TmuxSessions struct {
	// Socket é o nome do socket tmux (tmux -L).
	Socket string
	// Dir é o diretório inicial das sessões novas.
	Dir string
	// InitCommand é o agente padrão das sessões (ex.: "claude"). Ele é o
	// programa da sessão: quando termina, a sessão acaba; não existe shell.
	InitCommand string
	// MCPConfig é o arquivo com as ferramentas da plataforma, entregue ao
	// agente quando ele aceita (ver withTools). Vazio não entrega nada.
	MCPConfig string
	// Prepare roda antes de cada sessão abrir e devolve variáveis a mais para ela
	// (GitMarks.Prepare); nil, nenhuma.
	Prepare func(ctx context.Context, session string) []string
	// Variables confere as variáveis antes de cada sessão abrir (Variables.BeforeSession);
	// nil, nada. missing abre a sessão com um aviso.
	Variables func(ctx context.Context) (missing bool, err error)
	// Env, com as variáveis que mudaram depois da partida, é carregado por cada sessão
	// nova; nil, nada.
	Env *EnvFile
	// PreviewLines é quantas linhas não vazias o preview traz.
	PreviewLines int
	// Run substitui a execução do tmux (testes); nil usa o binário real.
	Run Runner
	// LookPath acha o executável do agente antes de abrir a sessão, que sem
	// ele terminaria na hora; nil não confere.
	LookPath func(file string) (string, error)

	busy busyMeter

	mu sync.Mutex
	// created guarda, por nome, o terminal de cada sessão aberta por Create.
	created map[string]string
	// visits são as entradas de quem só vê, por sessão; ver watch.go.
	visits map[string]*visits
	// typing tem um lugar por sessão, de quem está digitando nela.
	typing map[string]chan struct{}
}

// paneFormat identifica o terminal de uma sessão. O pid entra porque o tmux
// pode trocar o programa de um terminal mantendo os ids.
const paneFormat = "#{session_id},#{pane_id},#{pane_pid}"

const listFormat = "#{session_name}\t#{session_created}\t#{session_activity}\t#{session_attached}\t" + paneFormat

func (t *TmuxSessions) run(ctx context.Context, args ...string) ([]byte, error) {
	full := append([]string{"-L", t.Socket}, args...)
	if t.Run != nil {
		return t.Run(ctx, full...)
	}
	cmd := exec.CommandContext(ctx, "tmux", full...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// List devolve as sessões com atividade e preview. Sem servidor tmux, não há
// sessões. Só entram as abertas por Create e que ainda mostram o agente: uma
// sessão feita direto no tmux poderia dar um shell a quem a abrisse.
func (t *TmuxSessions) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	out, err := t.run(ctx, "list-sessions", "-F", listFormat)
	if err != nil {
		if noServer(err) {
			return []protocol.SessionInfo{}, nil
		}
		return nil, err
	}
	sessions := parseSessionList(out, func(name, pane string) bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		return pane != "" && t.created[name] == pane
	})
	if err := t.discountVisits(ctx, sessions); err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].Preview = t.preview(ctx, sessions[i].Name)
	}
	t.markBusy(sessions)
	return sessions, nil
}

// markBusy marca as sessões com um comando rodando. A que acabou de um conta o
// tempo sem uso a partir do fim dele.
func (t *TmuxSessions) markBusy(sessions []protocol.SessionInfo) {
	t.mu.Lock()
	if t.busy.root == "" {
		t.busy.root = "/proc"
	}
	roots := make(map[string]int, len(sessions))
	for _, s := range sessions {
		pane := t.created[s.Name]
		if pid, err := strconv.Atoi(pane[strings.LastIndexByte(pane, ',')+1:]); err == nil {
			roots[s.Name] = pid
		}
	}
	t.mu.Unlock()
	busy := t.busy.busy(roots)
	last := t.busy.until(busy, time.Now().UTC().Truncate(time.Second))
	for i := range sessions {
		s := &sessions[i]
		if s.Busy = busy[s.Name]; !s.Busy && last[s.Name].After(s.LastActivity) {
			s.LastActivity = last[s.Name]
		}
	}
}

// preview captura a tela da sessão; falhas viram preview vazio (a sessão pode ter acabado).
func (t *TmuxSessions) preview(ctx context.Context, name string) []string {
	out, err := t.run(ctx, "capture-pane", "-p", "-J", "-t", "="+name+":")
	if err != nil {
		return []string{}
	}
	return lastLines(string(out), t.previewLines())
}

func (t *TmuxSessions) previewLines() int {
	if t.PreviewLines <= 0 || t.PreviewLines > protocol.MaxPreviewLines {
		return 3
	}
	return t.PreviewLines
}

// Create abre uma sessão desanexada cujo programa é o agente (command ou,
// se vazio, InitCommand). Sem nome, escolhe o próximo "sN" livre. Não há
// shell por trás: ao sair do agente, a sessão termina.
func (t *TmuxSessions) Create(ctx context.Context, name, command string, agent *protocol.SessionAgent) (string, error) {
	program := command
	if program == "" {
		program = t.InitCommand
	}
	if strings.TrimSpace(program) == "" {
		return "", ErrNoAgentCommand
	}
	if t.LookPath != nil {
		if !t.installed(strings.Fields(agentLine(program, agent))[0]) {
			return "", fmt.Errorf("%w: %s", ErrAgentMissing, strings.Fields(program)[0])
		}
	}
	existing, err := t.List(ctx)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = nextSessionName(existing)
	}
	if !protocol.ValidID(name) {
		return "", fmt.Errorf("%w: %q", ErrInvalidSessionName, name)
	}
	for _, s := range existing {
		if s.Name == name {
			return "", fmt.Errorf("%w: %s", ErrSessionExists, name)
		}
	}
	missing := false
	if t.Variables != nil {
		if missing, err = t.Variables(ctx); err != nil {
			return "", err
		}
	}
	// A sessão se identifica nas chamadas ao Platform MCP (SessionEnv vai no
	// cabeçalho), para os pedidos do agente virarem alerta dela.
	args := []string{"new-session", "-d", "-P", "-F", paneFormat, "-s", name, "-x", "200", "-y", "50",
		"-e", protocol.SessionEnv + "=" + name}
	if t.MCPConfig != "" {
		// Um launcher do Claude Code repassa a configuração com --mcp-config.
		args = append(args, "-e", MCPConfigEnv+"="+t.MCPConfig)
	}
	line := keepFailure(agentLine(withTools(program, t.MCPConfig), agent))
	if t.Prepare != nil {
		line = withGitBin(line)
		for _, v := range t.Prepare(ctx, name) {
			args = append(args, "-e", v)
		}
	}
	for _, v := range agentEnviron(agent) {
		args = append(args, "-e", v)
	}
	if t.Dir != "" {
		args = append(args, "-c", t.Dir)
	}
	// O tmux usa o default-shell (bash, ver tmux.conf) só para interpretar a
	// linha; quando o agente termina, a janela e a sessão fecham.
	// Por fora de withGitBin: o git que marca os commits fica à frente do PATH.
	line = withAgentPath(line, agent)
	if t.Env != nil {
		line = t.Env.Load(line)
	}
	if missing {
		line = missingVariables + line
	}
	args = append(args, line)
	pane, err := t.run(ctx, args...)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate session") { // feita por fora: não aparece na lista
			err = fmt.Errorf("%w: %s", ErrSessionExists, name)
		}
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.created == nil {
		t.created = map[string]string{}
	}
	t.created[name] = strings.TrimSpace(string(pane))
	return name, nil
}

// missingVariables avisa no terminal, antes de o agente tomar a tela. SECONDS volta a zero
// para keepFailure não contar a espera.
const missingVariables = `printf '%s\n' 'A plataforma não respondeu: esta sessão abre sem as variáveis do time.' ` +
	`'Se precisar delas, abra outra em instantes.'; sleep 4; SECONDS=0; `

// Um agente que sai com erro, ou logo ao abrir, deixa a mensagem dele na tela
// por failureHold; antes, a sessão fechava e o motivo se perdia.
const (
	failureQuick = 5 // segundos: sair antes disso conta como não ter aberto
	failureHold  = 10 * time.Minute
	failureText  = "[O agente terminou"
)

// agentEnded diz se a última linha da tela é a que keepFailure deixa: o Enter ali
// fecha a sessão. Se o próprio agente a escrever, só deixa de receber sugestões.
func agentEnded(preview []string) bool {
	return len(preview) > 0 && strings.HasPrefix(preview[len(preview)-1], failureText)
}

// keepFailure acrescenta à linha do agente a espera pelo Enter quando ele
// termina com erro ou em menos de failureQuick segundos. Continua sem shell: a
// linha só lê a entrada (ou espera o prazo) e acaba. Um agente fechado pela
// pessoa depois de usado sai com zero e a sessão fecha na hora, como antes.
func keepFailure(line string) string {
	return fmt.Sprintf(`%s; code=$?; if [ "$code" -ne 0 ] || [ "$SECONDS" -lt %d ]; then `+
		`printf '\n\033[J%s (código %%s). Pressione Enter para fechar a sessão.]\n' "$code"; `+ // \033[J: o que ele desenhou abaixo
		`read -r -t %d _; fi`, line, failureQuick, failureText, int(failureHold.Seconds()))
}

func (t *TmuxSessions) installed(binary string) bool {
	_, err := t.LookPath(binary)
	return err == nil
}

// enterDelay separa o texto digitado do Enter.
const enterDelay = 400 * time.Millisecond

// startTyping espera a vez de digitar na sessão: dois textos ao mesmo tempo se
// misturariam na linha. Quem recebe done nil não a teve.
func (t *TmuxSessions) startTyping(ctx context.Context, name string) (done func(), err error) {
	t.mu.Lock()
	if t.typing == nil {
		t.typing = map[string]chan struct{}{}
	}
	turn := t.typing[name]
	if turn == nil {
		turn = make(chan struct{}, 1)
		t.typing[name] = turn
	}
	t.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SendInput digita o texto literal (sem interpretar nomes de teclas) e tecla Enter.
func (t *TmuxSessions) SendInput(ctx context.Context, name, text string) error {
	done, err := t.startTyping(ctx, name)
	if err != nil {
		return err
	}
	defer done()
	sessions, err := t.List(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(sessions, func(s protocol.SessionInfo) bool { return s.Name == name }) {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, name)
	}
	target := "=" + name + ":"
	if _, err := t.run(ctx, "send-keys", "-t", target, "-l", text); err != nil {
		return err
	}
	// Junto com o texto, o agente leria o Enter como quebra de linha de um texto colado.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(enterDelay):
	}
	_, err = t.run(ctx, "send-keys", "-t", target, "Enter")
	return err
}

// Kill encerra a sessão e todos os processos dela.
func (t *TmuxSessions) Kill(ctx context.Context, name string) error {
	if _, err := t.run(ctx, "kill-session", "-t", "="+name); err != nil {
		if strings.Contains(err.Error(), "can't find session") || noServer(err) {
			return fmt.Errorf("%w: %s", ErrSessionNotFound, name)
		}
		return err
	}
	return nil
}

// AttachCommand anexa um cliente tmux à sessão (correspondência exata do nome).
func (t *TmuxSessions) AttachCommand(name string) []string {
	return []string{"tmux", "-L", t.Socket, "attach-session", "-t", "=" + name}
}

// parseSessionList interpreta a saída de list-sessions no formato listFormat,
// mantendo só as sessões aceitas por ours.
func parseSessionList(out []byte, ours func(name, pane string) bool) []protocol.SessionInfo {
	sessions := []protocol.SessionInfo{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 5 || !protocol.ValidID(fields[0]) || !ours(fields[0], fields[4]) {
			continue
		}
		attached, _ := strconv.Atoi(fields[3])
		sessions = append(sessions, protocol.SessionInfo{
			Name:         fields[0],
			CreatedAt:    unixTime(fields[1]),
			LastActivity: unixTime(fields[2]),
			Attached:     attached,
		})
	}
	return sessions
}

func unixTime(raw string) time.Time {
	secs, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(secs, 0).UTC()
}

// lastLines devolve as últimas n linhas com conteúdo legível, sem espaços à
// direita e truncadas. Linhas de decoração (bordas, separadores, barras de
// progresso, prompts vazios) são descartadas: no preview, só ocupam espaço.
func lastLines(screen string, n int) []string {
	lines := strings.Split(screen, "\n")
	out := make([]string, 0, n)
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		line := strings.TrimRight(lines[i], " \t\r")
		if !meaningfulLine(line) {
			continue
		}
		if len(line) > protocol.MaxPreviewLineSize {
			line = truncateUTF8(line, protocol.MaxPreviewLineSize)
		}
		out = append(out, line)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// meaningfulLine exige ao menos 3 letras ou dígitos e que eles sejam pelo menos
// 30% dos caracteres visíveis da linha.
func meaningfulLine(line string) bool {
	var visible, alnum int
	for _, r := range line {
		if unicode.IsSpace(r) {
			continue
		}
		visible++
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			alnum++
		}
	}
	return alnum >= 3 && alnum*10 >= visible*3
}

// truncateUTF8 corta s em até max bytes sem quebrar um caractere multibyte.
func truncateUTF8(s string, max int) string {
	for max > 0 && max < len(s) && !isRuneStart(s[max]) {
		max--
	}
	return s[:max]
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// nextSessionName escolhe "s1", "s2"… o primeiro que não estiver em uso.
func nextSessionName(existing []protocol.SessionInfo) string {
	used := make(map[string]bool, len(existing))
	for _, s := range existing {
		used[s.Name] = true
	}
	for i := 1; ; i++ {
		name := "s" + strconv.Itoa(i)
		if !used[name] {
			return name
		}
	}
}

// noServer reconhece o erro do tmux quando ainda não há servidor no socket.
func noServer(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "no server running") || strings.Contains(msg, "error connecting to")
}
