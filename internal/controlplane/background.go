package controlplane

import (
	"context"
	"sync"
	"time"
)

// Background executa operações fora da requisição HTTP que as pediu, cada uma
// com um prazo. O valor zero está pronto para uso.
type Background struct{ wg sync.WaitGroup }

// Go executa fn por até limit.
func (b *Background) Go(limit time.Duration, fn func(ctx context.Context)) {
	b.GoFrom(context.Background(), limit, fn)
}

// GoFrom é Go para o que um pedido causou: o trabalho não acaba com ele, mas os
// registros continuam com o número dele.
func (b *Background) GoFrom(parent context.Context, limit time.Duration, fn func(ctx context.Context)) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), limit)
		defer cancel()
		fn(ctx)
	}()
}

// Wait espera as operações em andamento (testes e desligamento).
func (b *Background) Wait() { b.wg.Wait() }
