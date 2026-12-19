package agentd

import "time"

// Backoff calcula esperas exponenciais entre tentativas de reconexão.
// Não é seguro para uso concorrente.
type Backoff struct {
	Min     time.Duration
	Max     time.Duration
	attempt int
}

// Next devolve a próxima espera: Min, 2×Min, 4×Min… limitada a Max.
func (b *Backoff) Next() time.Duration {
	d := b.Min
	for i := 0; i < b.attempt && d < b.Max; i++ {
		d *= 2
	}
	if d > b.Max {
		d = b.Max
	}
	b.attempt++
	return d
}

// Reset volta à espera mínima (após uma conexão bem-sucedida).
func (b *Backoff) Reset() { b.attempt = 0 }
