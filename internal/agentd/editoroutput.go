package agentd

import (
	"context"
	"io"
	"sync"
	"time"
)

// stream é uma saída do programa a caminho da pessoa.
type stream struct {
	to   io.Writer
	from io.ReadCloser
}

// editorOutput leva a saída de um programa até a pessoa. Ela pode ler devagar: o que o
// programa escreveu não se perde enquanto a conexão existe.
type editorOutput struct {
	ctx     context.Context
	streams []stream
	done    chan struct{} // fecha quando todas acabaram

	mu sync.Mutex
	// idle é desde quando cada uma espera o programa escrever; zero, há bytes a caminho.
	idle []time.Time
	// ended diz quais acabaram, e cut, se algo que o programa escreveu não chegou.
	ended []bool
	cut   bool
}

func follow(ctx context.Context, streams ...stream) *editorOutput {
	o := &editorOutput{ctx: ctx, streams: streams, done: make(chan struct{}), idle: make([]time.Time, len(streams)), ended: make([]bool, len(streams))}
	var all sync.WaitGroup
	for i := range streams {
		o.idle[i] = time.Now()
		all.Go(func() { o.copy(i) })
	}
	go func() { all.Wait(); close(o.done) }()
	return o
}

func (o *editorOutput) copy(i int) {
	buf := make([]byte, 32<<10)
	for {
		n, err := o.streams[i].from.Read(buf)
		o.set(func() { o.idle[i] = time.Time{} })
		if n > 0 {
			if _, wrong := o.streams[i].to.Write(buf[:n]); wrong != nil {
				o.set(func() { o.cut, o.ended[i] = true, true })
				return
			}
		}
		if err != nil {
			o.set(func() { o.ended[i] = true })
			return
		}
		o.set(func() { o.idle[i] = time.Now() })
	}
}

func (o *editorOutput) set(change func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	change()
}

// quiet diz se, desde since, nenhuma saída tem bytes a caminho nem recebeu outros.
func (o *editorOutput) quiet(since time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i, idle := range o.idle {
		if !o.ended[i] && (idle.IsZero() || time.Since(idle) < editorExitGrace) {
			return false
		}
	}
	return time.Since(since) >= editorExitGrace
}

// finish espera a saída do programa que já acabou e devolve o código dele, ou 255 se parte
// dela não chegou. Um filho que segura a saída aberta sem escrever não segura o canal.
func (o *editorOutput) finish(code uint32) uint32 {
	exited := time.Now()
	look := time.NewTicker(editorExitGrace / 8)
	defer look.Stop()
	defer func() {
		for _, s := range o.streams {
			_ = s.from.Close()
		}
	}()
	for {
		select {
		case <-o.done:
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.cut && code == 0 {
				return 255
			}
			return code
		case <-o.ctx.Done():
			return 255
		case <-look.C:
			if o.quiet(exited) {
				return code
			}
		}
	}
}
