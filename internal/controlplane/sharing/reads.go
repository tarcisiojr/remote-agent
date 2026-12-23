package sharing

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// Este arquivo limita o que a leitura de quem acompanha custa à máquina do dono e ao
// control plane, e confere o que a sandbox responde.

const (
	// sandboxReads é quantas consultas de mudanças de quem acompanha uma sandbox atende
	// ao mesmo tempo; as outras esperam a vez.
	sandboxReads = 2
	// stallAfter é quanto se espera por cada stallBytes de um anexo.
	stallAfter = 30 * time.Second
	stallBytes = 32 << 10
)

// Stalled é o fim de um download porque a sandbox parou de enviar.
const Stalled Reason = "A sandbox parou de enviar o arquivo. Tente de novo."

// queryKey é uma consulta das mudanças. O dono faz parte dela: é com o acesso dele que a
// sandbox é lida.
type queryKey struct{ sandboxID, ownerID, path string }

// query é uma consulta em andamento, e quem espera por ela.
type query struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiting int
	raw     json.RawMessage
	err     error
}

// queries junta os pedidos iguais feitos ao mesmo tempo: a sandbox responde uma vez, e
// quem chama confere a permissão de cada pessoa. O valor zero está pronto para uso.
type queries struct {
	mu   sync.Mutex
	open map[queryKey]*query
	// slots são as vagas de cada sandbox com consulta em andamento, e using, quantas
	// consultas contam com elas.
	slots map[string]*slots
}

type slots struct {
	free  chan struct{}
	using int
}

// ask devolve a resposta de fetch, ou a de um pedido igual que já esteja em andamento. O
// contexto de fetch só acaba quando ninguém mais espera.
func (q *queries) ask(ctx context.Context, key queryKey, fetch func(context.Context) (json.RawMessage, error)) (json.RawMessage, error) {
	q.mu.Lock()
	one := q.open[key]
	if one == nil {
		one = q.start(ctx, key, fetch)
	}
	one.waiting++
	q.mu.Unlock()
	defer q.leave(key, one)
	select {
	case <-one.done:
		return one.raw, one.err
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// start é chamado com q.mu.
func (q *queries) start(ctx context.Context, key queryKey, fetch func(context.Context) (json.RawMessage, error)) *query {
	if q.open == nil {
		q.open, q.slots = map[queryKey]*query{}, map[string]*slots{}
	}
	room := q.slots[key.sandboxID]
	if room == nil {
		room = &slots{free: make(chan struct{}, sandboxReads)}
		q.slots[key.sandboxID] = room
	}
	room.using++
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	one := &query{done: make(chan struct{}), cancel: cancel}
	q.open[key] = one
	go func() {
		defer cancel()
		select {
		case room.free <- struct{}{}:
			one.raw, one.err = fetch(ctx)
			<-room.free
		case <-ctx.Done():
			one.err = ctx.Err()
		}
		q.mu.Lock()
		q.forget(key, one)
		if room.using--; room.using == 0 {
			delete(q.slots, key.sandboxID)
		}
		q.mu.Unlock()
		close(one.done)
	}()
	return one
}

// leave tira quem esperava; sem ninguém, a consulta é cancelada, e um pedido novo começa
// outra.
func (q *queries) leave(key queryKey, one *query) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if one.waiting--; one.waiting == 0 {
		one.cancel()
		q.forget(key, one)
	}
}

func (q *queries) forget(key queryKey, one *query) {
	if q.open[key] == one {
		delete(q.open, key)
	}
}

// guestAttachments confere a lista que veio da sandbox: quem manda nela pode responder
// qualquer coisa.
func guestAttachments(list []protocol.Attachment) []protocol.Attachment {
	out, seen := []protocol.Attachment{}, map[string]bool{}
	for _, a := range list {
		if !protocol.ValidFilename(a.ID) || a.Size < 0 || a.Size > protocol.MaxUploadSize || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		if !protocol.ValidFilename(a.Name) {
			a.Name = a.ID
		}
		a.Name = protocol.VisibleName(a.Name)
		if out = append(out, a); len(out) == protocol.MaxAttachments {
			break
		}
	}
	return out
}

// steady é o corpo de um anexo que desiste se a sandbox para de enviar, ou envia a
// conta-gotas. O tempo de quem baixa não conta.
type steady struct {
	io.ReadCloser
	stop        func()
	limit, left time.Duration
	got         int
}

func newSteady(body io.ReadCloser, limit time.Duration, stop func()) *steady {
	return &steady{ReadCloser: body, stop: stop, limit: limit, left: limit}
}

func (r *steady) Read(p []byte) (int, error) {
	start, timer := time.Now(), time.AfterFunc(r.left, r.stop)
	n, err := r.ReadCloser.Read(p)
	timer.Stop()
	r.left -= time.Since(start)
	if r.got += n; r.got >= stallBytes {
		r.got, r.left = 0, r.limit
	}
	return n, err
}

// takesAttachments diz se a sandbox sabe mostrar os anexos. Sem contato com ela, supõe-se
// que sim: a leitura confere de novo.
func takesAttachments(live cp.LiveSandbox) bool { return !live.Reported || live.Attachments }
