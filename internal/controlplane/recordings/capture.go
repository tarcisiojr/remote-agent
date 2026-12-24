package recordings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// Este arquivo grava uma sessão: lê a tela, limpa, junta em pedaços e guarda.

const (
	// flushEvery é quanto o que foi lido espera para ser guardado: é o que uma queda perde.
	flushEvery = 5 * time.Second
	// maxRate é quantos bytes por segundo se leem de uma sessão. Acima disso, o gravador
	// espera; o tmux descarta e redesenha para ele, e o terminal da dona não nota.
	maxRate = 1 << 20
	// lostAfter é quanto se espera a tela voltar quando a conexão cai.
	lostAfter = 10 * time.Minute
	// retryEvery é o intervalo entre as tentativas.
	retryEvery = 2 * time.Second
	// checkEvery é de quanto em quanto tempo toda gravação é conferida, e grace, quanto ela
	// dura sem que se consiga conferir a regra e os segredos.
	checkEvery = 15 * time.Second
	grace      = time.Minute
)

// ending é por que uma gravação parou, e quem a parou.
type ending struct {
	why   cp.RecordingEnd
	actor cp.User
}

// Error faz do fim a causa de um contexto.
func (e ending) Error() string { return string(e.why) }

// capture é uma gravação em andamento.
type capture struct {
	rec    cp.Recording
	key    []byte
	known  *known
	ctx    context.Context
	cancel context.CancelCauseFunc
	done   chan struct{} // fecha quando tudo foi guardado

	// Só quem grava mexe nestes. lost diz que um pedaço não foi guardado, e nada mais será.
	seq   int
	bytes int64
	lost  bool

	mu     sync.Mutex // protege o que segue
	screen *parser
	redact *redactor
	cast   *caster
	policy cp.RecordingPolicy
	// checked é a última vez que a regra e os segredos foram conferidos.
	checked time.Time
}

// register põe a gravação entre as em andamento. A partir daí, Active responde por ela.
func (s *Service) register(rec cp.Recording, key []byte, policy cp.RecordingPolicy) (*capture, error) {
	c := &capture{rec: rec, key: key, done: make(chan struct{}), policy: policy, checked: s.Now(), seq: rec.Chunks, bytes: rec.Bytes}
	c.ctx, c.cancel = context.WithCancelCause(context.Background())
	c.cast = &caster{started: rec.StartedAt, header: rec.Chunks > 0, last: time.Duration(rec.DurationMS) * time.Millisecond}
	c.redact = newRedactor(c.cast.write)
	c.screen = newParser(c.redact.write)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, fmt.Errorf("%w: a plataforma está reiniciando; tente de novo", cp.ErrConflict)
	}
	for _, o := range s.open {
		if o.rec.SandboxID == rec.SandboxID && o.rec.Session == rec.Session {
			return nil, fmt.Errorf("%w: esta sessão já está sendo gravada", cp.ErrConflict)
		}
	}
	c.known = s.values.open(rec.OwnerID)
	s.open[rec.ID] = c
	return c, nil
}

func (s *Service) forget(c *capture) {
	c.cancel(context.Canceled)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.open, c.rec.ID)
	s.values.close(c.rec.OwnerID)
}

// undo desfaz uma gravação que não chegou a começar neste processo.
func (s *Service) undo(ctx context.Context, c *capture) {
	s.forget(c)
	close(c.done)
	s.Tell(ctx, c.rec.SandboxID, c.rec.Session)
}

func (s *Service) capture(id string) *capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[id]
}

func (s *Service) captures(match func(cp.Recording) bool) (out []*capture) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.open {
		if match(c.rec) {
			out = append(out, c)
		}
	}
	return out
}

// Active diz se a sessão está sendo gravada agora.
func (s *Service) Active(sandboxID, session string) bool {
	return len(s.captures(func(r cp.Recording) bool { return r.SandboxID == sandboxID && r.Session == session })) > 0
}

// Learn passa a apagar estes valores das gravações da sandbox. Quem entrega uma variável a
// ela chama antes: o valor nunca chega à tela sem estar na lista. A gravação que não tem como
// procurá-los para.
func (s *Service) Learn(sandboxID string, values []string) {
	for _, c := range s.captures(func(r cp.Recording) bool { return r.SandboxID == sandboxID }) {
		if s.learn(c, values) != nil {
			c.stop(ending{cp.RecordingTooManySecrets, cp.Platform})
		}
	}
}

func (s *Service) learn(c *capture, values []string) error {
	if err := s.values.learn(c.known, values); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.redact.use(c.known.index.Load())
	return nil
}

// stop pede o fim. O primeiro motivo é o que vale.
func (c *capture) stop(how ending) { c.cancel(how) }

// launch grava em segundo plano; screen nil é uma tela a abrir.
func (s *Service) launch(c *capture, screen Screen) {
	s.wg.Go(func() {
		defer close(c.done)
		s.follow(c, screen)
		s.finish(c)
	})
}

// follow lê a tela até a gravação parar, abrindo-a de novo quando a conexão cai.
func (s *Service) follow(c *capture, screen Screen) {
	lost := s.Now()
	for c.ctx.Err() == nil {
		if screen == nil {
			if s.Now().Sub(lost) > lostAfter {
				c.stop(ending{cp.RecordingLost, cp.Platform})
				return
			}
			var err error
			if screen, err = s.Open(c.ctx, c.rec.SandboxID, c.rec.Session); err != nil {
				screen = nil
				wait(c.ctx, retryEvery)
				continue
			}
		}
		read := s.read(c, screen)
		_ = screen.CloseNow()
		screen = nil
		if read {
			lost = s.Now()
		}
		c.restart()
		wait(c.ctx, retryEvery)
	}
}

func wait(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

type frame struct {
	typ  websocket.MessageType
	data []byte
}

// read copia uma conexão até ela cair ou a gravação parar. Diz se chegou algo.
func (s *Service) read(c *capture, screen Screen) (some bool) {
	ctx, stop := context.WithCancel(c.ctx)
	defer stop()
	frames := make(chan frame)
	go func() {
		defer close(frames)
		for {
			typ, data, err := screen.Read(ctx)
			if err != nil {
				switch websocket.CloseStatus(err) {
				case websocket.StatusNormalClosure, protocol.StatusSessionNotFound:
					c.stop(ending{cp.RecordingSessionEnded, cp.Platform})
				}
				return
			}
			select {
			case frames <- frame{typ, data}:
			case <-ctx.Done():
				return
			}
		}
	}()
	flush := time.NewTicker(flushEvery)
	defer flush.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return some
		case <-flush.C:
			s.save(c, 1)
		case f, ok := <-frames:
			if !ok {
				return some
			}
			some = true
			c.take(f, s.Now().Sub(c.rec.StartedAt))
			s.save(c, maxChunk)
			if pause := time.Duration(len(f.data)) * time.Second / maxRate; pause > time.Millisecond {
				wait(c.ctx, pause)
			}
		}
	}
}

// take passa um frame pela limpeza. Um de texto que não é o tamanho da tela não diz nada, e
// o que chega depois do fim não entra: pode ter o valor que fez a gravação parar.
func (c *capture) take(f frame, at time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return
	}
	if f.typ == websocket.MessageBinary {
		c.screen.write(f.data, at)
		return
	}
	var control protocol.TerminalControl
	if json.Unmarshal(f.data, &control) == nil && control.Type == "size" {
		c.redact.write(token{kind: resize, text: size(control.Cols, control.Rows), at: at})
	}
}

// restart prepara para outra conexão: a tela vem inteira de novo.
func (c *capture) restart() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.screen.reset()
	c.redact.reset()
}

// save guarda o que está pronto, se já são least bytes, e para a gravação que chegou a um
// limite.
func (s *Service) save(c *capture, least int) {
	c.mu.Lock()
	ready := c.cast.pending() >= least
	c.mu.Unlock()
	if !ready {
		return
	}
	ctx, done := settle(c.ctx)
	defer done()
	if why := s.append(ctx, c); why != "" {
		c.stop(ending{why, cp.Platform})
	}
}

// append guarda o que está pronto. Devolve por que a gravação não pode continuar. O banco pode
// demorar, e nada espera por ele com a trava: quem entrega uma variável precisa dela.
func (s *Service) append(ctx context.Context, c *capture) (why cp.RecordingEnd) {
	c.mu.Lock()
	data, last, policy := c.cast.take(), c.cast.last, c.policy
	c.mu.Unlock()
	if c.lost {
		return ""
	}
	defer func() { c.lost = why != "" }()
	for len(data) > 0 {
		piece := data[:lines(data, maxChunk)]
		data = data[len(piece):]
		if c.bytes+int64(len(piece)) > policy.SessionMB.Value*megabyte {
			return cp.RecordingSessionFull
		}
		why, err := s.full(ctx, c.rec.OwnerID, policy)
		if err == nil && why != "" {
			return why
		}
		var sealed []byte
		if err == nil {
			sealed, err = pack(c.key, piece, chunkPlace(c.rec.ID, c.rec.OwnerID, c.seq))
		}
		if err == nil {
			err = s.Store.AppendRecording(ctx, c.rec.ID, c.seq, sealed, int64(len(piece)), last.Milliseconds())
		}
		if errors.Is(err, cp.ErrConflict) { // parou ou foi apagada por fora deste processo
			return cp.RecordingStopped
		}
		if err != nil {
			// Um buraco no meio seria uma gravação que mente: para com o que já tem.
			s.Log.WarnContext(ctx, "a gravação parou porque um pedaço não foi guardado", "gravacao", c.rec.ID, "erro", err)
			return cp.RecordingLost
		}
		c.seq, c.bytes = c.seq+1, c.bytes+int64(len(piece))
	}
	return ""
}

// lines é onde cortar data em até limit bytes, no fim de uma linha. Uma linha maior sai
// inteira.
func lines(data []byte, limit int) int {
	end := 0
	for i, b := range data {
		if b != '\n' {
			continue
		}
		if i+1 > limit && end > 0 {
			return end
		}
		if end = i + 1; end >= limit {
			return end
		}
	}
	return len(data)
}

// finish guarda o resto e encerra a gravação. Se a plataforma é que está parando, ela fica
// aberta, e a próxima partida a continua.
func (s *Service) finish(c *capture) {
	ctx, done := settle(context.Background())
	defer done()
	how, stopped := errors.AsType[ending](context.Cause(c.ctx))
	c.mu.Lock()
	c.redact.reset()
	c.mu.Unlock()
	if why := s.append(ctx, c); why != "" && !stopped {
		how, stopped = ending{why, cp.Platform}, true
	}
	c.mu.Lock()
	rec := c.rec
	rec.Bytes, rec.DurationMS = c.bytes, c.cast.last.Milliseconds()
	c.mu.Unlock()
	if stopped {
		if err := s.close(ctx, rec, how); err != nil { // Refresh tenta de novo
			s.Log.WarnContext(ctx, "o fim de uma gravação não foi registrado", "gravacao", rec.ID, "erro", err)
		}
	}
	s.forget(c)
	if stopped {
		s.Tell(ctx, rec.SandboxID, rec.Session)
	}
}

// close registra o fim de uma gravação. O fim que não se registra fica anotado: ela não
// continua, porque o que passou entre as duas partes faltaria sem ninguém saber.
func (s *Service) close(ctx context.Context, r cp.Recording, how ending) error {
	s.mu.Lock()
	if before, known := s.over[r.ID]; known {
		how = before
	}
	s.mu.Unlock()
	ended, err := s.Store.EndRecording(ctx, r.ID, s.Now().UTC(), how.why)
	s.mu.Lock()
	if err != nil {
		s.over[r.ID] = how
	} else {
		delete(s.over, r.ID)
	}
	s.mu.Unlock()
	if err == nil && ended {
		s.Platform.Audit(ctx, how.actor, "recording.stop", r.SandboxID, fmt.Sprintf("sessão=%s gravação=%s motivo=%s duração=%s bytes=%d",
			r.Session, r.ID, how.why, (time.Duration(r.DurationMS)*time.Millisecond).Round(time.Second), r.Bytes))
	}
	return err
}

// Wait encerra as conexões, guarda o que falta e espera. As gravações continuam na próxima
// partida.
func (s *Service) Wait() {
	s.mu.Lock()
	s.closing = true
	for _, c := range s.open {
		c.cancel(context.Canceled)
	}
	s.mu.Unlock()
	s.wg.Wait()
}
