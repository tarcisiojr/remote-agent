package browser

import "context"

// gate deixa um passar por vez, como um sync.Mutex, mas quem espera desiste no prazo dele:
// um pedido que não termina não segura os seguintes.
type gate chan struct{}

func newGate() gate { return make(gate, 1) }

// enter espera a vez até o fim de ctx.
func (g gate) enter(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g gate) leave() { <-g }
