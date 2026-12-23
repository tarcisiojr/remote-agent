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
	// maxPages é quantas sessões têm página ao mesmo tempo; a mais parada dá lugar.
	maxPages = 4

	defaultWidth  = 1280
	defaultHeight = 800
)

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

	starting sync.Mutex
	mu       sync.Mutex
	proc     *process
	pages    map[string]*page // por sessão do agente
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
	p, err := b.page(ctx, session, req.Action == protocol.BrowserOpen)
	if err != nil {
		return protocol.BrowserReply{}, err
	}
	p.acting.Lock()
	defer p.acting.Unlock()
	return p.do(ctx, req)
}

// page devolve a página da sessão; open a cria, abrindo o navegador se preciso.
func (b *Browser) page(ctx context.Context, session string, open bool) (*page, error) {
	b.starting.Lock()
	defer b.starting.Unlock()
	b.mu.Lock()
	b.used = time.Now()
	p, proc, why := b.pages[session], b.proc, b.closed[session]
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
		return nil, failed("a página travou; abra-a de novo com browser_open")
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
		if proc, err = b.open(); err != nil {
			return nil, err
		}
	}
	b.discard(b.leaving(session))
	b.mu.Lock()
	delete(b.closed, session)
	b.mu.Unlock()
	return b.newPage(ctx, proc, session)
}

// open abre o navegador e passa a vigiá-lo.
func (b *Browser) open() (*process, error) {
	proc, err := b.start()
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.proc, b.pages = proc, map[string]*page{}
	if b.closed == nil {
		b.closed = map[string]string{}
	}
	b.mu.Unlock()
	proc.post("", "Target.setDiscoverTargets", map[string]any{"discover": true})
	go b.watch(proc)
	return proc, nil
}

// leaving são as páginas que dão lugar à da sessão: a antiga dela e, no limite, a que
// está parada há mais tempo.
func (b *Browser) leaving(session string) []*page {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.pages[session]; p != nil {
		delete(b.pages, session)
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
	delete(b.pages, oldest.session)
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
		for session := range b.pages {
			b.closed[session] = why
		}
	}
	b.proc, b.pages = nil, nil
}

// Close encerra o navegador, se estiver aberto, e espera ele sair.
func (b *Browser) Close() {
	b.starting.Lock()
	defer b.starting.Unlock()
	b.mu.Lock()
	proc := b.proc
	b.mu.Unlock()
	if proc != nil {
		proc.kill()
		<-proc.exited
	}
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
