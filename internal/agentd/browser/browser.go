// Package browser é o navegador da sandbox: um Chromium sem tela que o agente usa pela
// plataforma para ver e testar a aplicação. O control plane pede cada ação pelo Relay,
// e este pacote a executa.
//
// Cada sessão do agente tem a página dela, com cookies e armazenamento à parte. O
// navegador abre na primeira ação, com um perfil vazio, e fecha quando ninguém o usa ou
// quando a memória da sandbox está no fim.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

const (
	// memoryToOpen é a folga para abrir o navegador, e memoryToKeep, a que ele precisa
	// deixar para o agente: abaixo dela, fecha.
	memoryToOpen = 512 << 20
	memoryToKeep = 128 << 20
	// maxPages é quantas páginas ficam abertas ao mesmo tempo; a mais parada dá lugar.
	maxPages = 4
	// pageWait é quanto o navegador tem para abrir uma página vazia. O que passa disso está
	// preso, e dá lugar a outro.
	pageWait = 8 * time.Second

	defaultWidth  = 1280
	defaultHeight = 800
)

// pageKey separa as páginas de uma sessão do agente. As de fora ficam num contexto que
// não alcança o localhost: sem isso, um site aberto pelo agente chamaria os serviços da
// sandbox pelo navegador.
type pageKey struct {
	session string
	remote  bool
}

// Error é uma recusa que o agente lê, com o código do protocolo.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

func failed(format string, args ...any) error {
	return &Error{Code: protocol.ErrCodeBrowser, Message: fmt.Sprintf(format, args...)}
}

// Browser é o navegador da sandbox. Preencha os campos exportados antes de usar.
type Browser struct {
	// Dir é onde ele está montado (protocol.BrowserDir).
	Dir string
	// Proxy é o proxy de saída da sandbox.
	Proxy string
	Log   *slog.Logger
	// Free mede a memória que resta; nil lê a do sistema.
	Free func() (int64, bool)
	// Idle é quanto ele fica aberto sem uso (padrão: 10 minutos), e Watch, de quanto em
	// quanto a memória é conferida (padrão: meio segundo).
	Idle, Watch time.Duration
	// PageWait é quanto ele tem para abrir uma página vazia (padrão: 8 segundos).
	PageWait time.Duration

	once     sync.Once
	starting gate // quem abre o navegador ou uma página
	mu       sync.Mutex
	proc     *process
	pages    map[pageKey]*page
	used     time.Time
	// closed diz por que o navegador fechou sozinho, para contar a quem o usava.
	closed map[string]string
}

// Installed diz se a sandbox tem o navegador.
func (b *Browser) Installed() bool {
	info, err := os.Stat(filepath.Join(b.Dir, binary))
	return err == nil && info.Mode().IsRegular()
}

// Answer executa o pedido na página da sessão e devolve um protocol.BrowserReply.
func (b *Browser) Answer(ctx context.Context, session string, req protocol.BrowserRequest) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, protocol.BrowserTimeout)
	defer cancel()
	reply, err := b.do(ctx, session, req)
	if err != nil {
		return nil, b.explain(session, err)
	}
	return fit(reply)
}

// fit corta o que vem da página até a resposta caber no canal: o JSON escapa o texto.
func fit(reply protocol.BrowserReply) (json.RawMessage, error) {
	for {
		data, err := json.Marshal(reply)
		if err != nil || len(data) <= protocol.MaxWorkspaceData {
			return data, err
		}
		reply.Text, reply.Truncated = string([]rune(reply.Text)[:len([]rune(reply.Text))/2]), true
		reply.Elements, reply.Logs = reply.Elements[:len(reply.Elements)/2], reply.Logs[len(reply.Logs)/2:]
	}
}

// explain troca as falhas do navegador por mensagens que dizem ao agente o que fazer.
func (b *Browser) explain(session string, err error) error {
	var known *Error
	switch {
	case errors.As(err, &known):
		return err
	case errors.Is(err, errClosed):
		b.mu.Lock()
		defer b.mu.Unlock()
		if why := b.closed[session]; why != "" {
			delete(b.closed, session)
			return &Error{Code: protocol.ErrCodeBrowserMemory, Message: why}
		}
		return failed("o navegador fechou no meio da ação; abra a página de novo")
	case errors.Is(err, context.DeadlineExceeded):
		return failed("a página não respondeu a tempo; abra-a de novo")
	}
	return failed("o navegador falhou: %v", err)
}

func (b *Browser) do(ctx context.Context, session string, req protocol.BrowserRequest) (protocol.BrowserReply, error) {
	p, err := b.page(ctx, session, req)
	if err != nil {
		return protocol.BrowserReply{}, err
	}
	if p.acting.enter(ctx) != nil { // o prazo foi embora na fila, e não por culpa da página
		return protocol.BrowserReply{}, failed("outra ação desta página demorou a terminar; tente de novo")
	}
	defer p.acting.leave()
	if p.crashed() { // travou com a ação que estava na frente
		return protocol.BrowserReply{}, errStuck
	}
	return p.do(ctx, req)
}

// page devolve a página da sessão: a do endereço, se o pedido é abrir um, ou a última
// usada. Abrir a cria, com o navegador se preciso.
func (b *Browser) page(ctx context.Context, session string, req protocol.BrowserRequest) (*page, error) {
	open := req.Action == protocol.BrowserOpen
	key := pageKey{session, open && !isLocal(req.URL)}
	if b.opening().enter(ctx) != nil {
		return nil, failed("o navegador ainda está abrindo outra página; tente de novo")
	}
	defer b.starting.leave()
	b.mu.Lock()
	b.used = time.Now()
	p, proc, why := b.pages[key], b.proc, b.closed[session]
	if other := b.pages[pageKey{session, true}]; !open && other != nil && (p == nil || other.lastUse().After(p.lastUse())) {
		p = other
	}
	b.mu.Unlock()
	switch {
	case p != nil && !p.crashed():
		p.touch()
		return p, nil
	case !open && why != "":
		b.mu.Lock()
		delete(b.closed, session)
		b.mu.Unlock()
		return nil, &Error{Code: protocol.ErrCodeBrowserMemory, Message: why}
	case !open && p != nil:
		return nil, errStuck
	case !open:
		return nil, failed("nenhuma página aberta; comece por browser_open")
	}
	if free, ok := b.free(); ok && free < memoryToOpen {
		return nil, &Error{Code: protocol.ErrCodeBrowserMemory, Message: fmt.Sprintf(
			"não há memória para o navegador: ele precisa de %d MB livres, e a sandbox tem %d. Encerre processos que não usa ou peça um blueprint com mais memória",
			memoryToOpen>>20, max(free, 0)>>20)}
	}
	if proc == nil {
		var err error
		if proc, err = b.open(ctx); err != nil {
			return nil, err
		}
	}
	b.discard(b.leaving(key))
	b.mu.Lock()
	delete(b.closed, session)
	b.mu.Unlock()
	return b.freshPage(ctx, proc, key)
}

// errStuck é a página que não responde mais.
var errStuck = failed("a página travou; abra-a de novo com browser_open")

// opening é a trava de quem abre o navegador ou uma página.
func (b *Browser) opening() gate {
	b.once.Do(func() { b.starting = newGate() })
	return b.starting
}

// freshPage abre uma página vazia. O navegador que não consegue nem isso está preso: fecha,
// e o próximo pedido abre outro.
func (b *Browser) freshPage(ctx context.Context, proc *process, key pageKey) (*page, error) {
	short, cancel := context.WithTimeout(ctx, orDefault(b.PageWait, pageWait))
	defer cancel()
	p, err := b.newPage(short, proc, key)
	if err != nil && short.Err() != nil && ctx.Err() == nil {
		b.Log.Warn("navegador fechado: parou de responder", "erro", err)
		b.forget(proc, "")
		proc.kill()
		return nil, failed("o navegador parou de responder e foi fechado, com as páginas abertas; abra a página de novo")
	}
	return p, err
}

// open abre o navegador, espera ele responder e passa a vigiá-lo.
func (b *Browser) open(ctx context.Context) (*process, error) {
	proc, err := b.start()
	if err != nil {
		return nil, err
	}
	if err := proc.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		proc.kill()
		<-proc.exited
		b.Log.Error("o navegador não iniciou", "erro", err, "saida", proc.stderr.String())
		return nil, failed("o navegador não iniciou nesta sandbox. Tentar de novo não deve resolver: diga à pessoa que avise quem opera a plataforma")
	}
	b.mu.Lock()
	b.proc, b.pages = proc, map[pageKey]*page{}
	if b.closed == nil {
		b.closed = map[string]string{}
	}
	b.mu.Unlock()
	go b.watch(proc)
	return proc, nil
}

// leaving são as páginas que dão lugar à nova: a que ela substitui e, no limite, a que
// está parada há mais tempo.
func (b *Browser) leaving(key pageKey) []*page {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.pages[key]; p != nil {
		delete(b.pages, key)
		return []*page{p}
	}
	if len(b.pages) < maxPages {
		return nil
	}
	var oldest *page
	for _, p := range b.pages {
		if oldest == nil || p.lastUse().Before(oldest.lastUse()) {
			oldest = p
		}
	}
	delete(b.pages, oldest.key)
	return []*page{oldest}
}

func (b *Browser) discard(pages []*page) {
	for _, p := range pages {
		p.proc.post("", "Target.disposeBrowserContext", map[string]any{"browserContextId": p.context})
	}
}

// watch fecha o navegador que ninguém usa ou que está deixando a sandbox sem memória, e
// o esquece quando ele termina. A folga conta mais que a página aberta: sem ela, o
// sistema encerraria a sandbox inteira.
func (b *Browser) watch(proc *process) {
	ticker := time.NewTicker(orDefault(b.Watch, 500*time.Millisecond))
	defer ticker.Stop()
	for {
		select {
		case <-proc.exited:
			b.forget(proc, "")
			return
		case <-ticker.C:
		}
		b.mu.Lock()
		idle := time.Since(b.used) > orDefault(b.Idle, 10*time.Minute)
		b.mu.Unlock()
		if free, ok := b.free(); ok && free < memoryToKeep {
			b.Log.Warn("navegador fechado: a memória da sandbox está no fim", "livre_mb", free>>20)
			b.forget(proc, "o navegador foi fechado porque a memória da sandbox estava no fim, e a página se perdeu. "+
				"Encerre processos que não usa antes de abrir de novo, ou peça um blueprint com mais memória")
			proc.kill()
		} else if idle {
			b.forget(proc, "")
			proc.kill()
		}
	}
}

// forget tira o navegador de uso; why fica para contar às sessões que o usavam.
func (b *Browser) forget(proc *process, why string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.proc != proc {
		return
	}
	if why != "" {
		for key := range b.pages {
			b.closed[key.session] = why
		}
	}
	b.proc, b.pages = nil, nil
}

// Close encerra o navegador, se estiver aberto, e espera ele sair.
func (b *Browser) Close() {
	b.stop() // solta quem estiver à espera dele com a trava
	_ = b.opening().enter(context.Background())
	defer b.starting.leave()
	if proc := b.stop(); proc != nil {
		<-proc.exited
	}
}

func (b *Browser) stop() *process {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.proc != nil {
		b.proc.kill()
	}
	return b.proc
}

func (b *Browser) free() (int64, bool) {
	if b.Free != nil {
		return b.Free()
	}
	return freeMemory("/")
}

// event entrega um evento à página dele. Uma janela que a página abre sozinha é fechada:
// o agente recebe o endereço e decide.
func (b *Browser) event(session, method string, params json.RawMessage) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if method == "Target.targetCreated" {
		var e struct {
			TargetInfo struct {
				TargetID         string `json:"targetId"`
				Type             string `json:"type"`
				BrowserContextID string `json:"browserContextId"`
			} `json:"targetInfo"`
		}
		_ = json.Unmarshal(params, &e)
		for _, p := range b.pages {
			if t := e.TargetInfo; t.Type == "page" && p.context == t.BrowserContextID && p.isOther(t.TargetID) {
				p.proc.post("", "Target.closeTarget", map[string]any{"targetId": t.TargetID})
			}
		}
		return
	}
	for _, p := range b.pages {
		if session != "" && p.is(session) {
			p.event(method, params)
		}
	}
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
