// Package standby mantém uma réplica ativa e as outras de reserva (ADR 0058).
//
// A ativa renova a vez a cada poucos segundos. A reserva só a toma se vir a mesma
// renovação parada por um prazo inteiro no próprio relógio, e a ativa para antes disso,
// contando desde antes de pedir a última renovação que deu certo. Ninguém compara a hora
// de dois relógios: basta que eles andem em velocidade parecida.
//
// Quem perde a vez não volta atrás: o processo termina, e o que ele tinha na memória vai
// junto. Por isso a vez só se perde uma vez.
package standby

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// ErrLost é a resposta do registro a quem não está mais na vez.
var ErrLost = errors.New("a vez passou para outra réplica")

// DefaultTTL é o prazo da vez sem renovação.
const DefaultTTL = 15 * time.Second

// MinTTL e MaxTTL limitam o prazo: curto demais, uma oscilação do banco derruba a ativa.
const (
	MinTTL = 10 * time.Second
	MaxTTL = 2 * time.Minute
)

// Turn é a vez como está no registro.
type Turn struct {
	// Epoch é o número da vez: aumenta a cada troca.
	Epoch int32
	// Beat aumenta a cada renovação.
	Beat   int64
	Holder string
	Since  time.Time
	// Released diz que a última ativa entregou a vez, já parada.
	Released bool
	// Blocked diz por que ninguém pode tomar a vez agora; vazio se pode.
	Blocked string
}

// Ledger é onde as réplicas disputam a vez.
type Ledger interface {
	// Watch lê a vez e registra que a candidata id está presente; ready diz se quem
	// distribui o tráfego já a deu por pronta. ahead é quantas outras têm preferência: as
	// prontas antes das que não estão, e, entre iguais, as que subiram depois.
	Watch(ctx context.Context, id string, ready bool) (turn Turn, ahead int, err error)
	// Take toma a vez se ela ainda está como seen; senão, ErrLost. Repetir o pedido de quem
	// a tomou devolve a mesma vez, renovada: a primeira resposta pode ter se perdido, e quem
	// espera precisa contar o prazo a partir desta.
	Take(ctx context.Context, seen Turn, id string) (Turn, error)
	// Renew renova a vez de mine e diz quantas reservas estão presentes; ErrLost se ela é
	// de outra.
	Renew(ctx context.Context, mine Turn) (reserves int, err error)
	// Release entrega a vez de mine.
	Release(ctx context.Context, mine Turn) error
}

// Instant é um momento nos dois relógios da máquina.
type Instant struct {
	Mono time.Duration
	Wall time.Time
}

// AtMost é o máximo que pode ter passado desde start: o relógio que mais andou. O
// monotônico pode parar com a máquina virtual pausada, e o de parede pode ser atrasado. É a
// conta de quem está na vez, porque errar para mais só a entrega cedo.
func (i Instant) AtMost(start Instant) time.Duration {
	return max(i.Mono-start.Mono, i.Wall.Sub(start.Wall))
}

// AtLeast é o mínimo que passou desde start: só o monotônico, que ninguém acerta. É a conta
// de quem espera a vez, porque errar para mais a tomaria com a outra ainda trabalhando.
func (i Instant) AtLeast(start Instant) time.Duration { return i.Mono - start.Mono }

var booted = time.Now()

// Now lê os relógios da máquina.
func Now() Instant {
	now := time.Now()
	return Instant{Mono: now.Sub(booted), Wall: now.Round(0)}
}

// Elector disputa a vez.
type Elector struct {
	Ledger Ledger
	ID     string // único entre as réplicas e entre as partidas de uma mesma
	TTL    time.Duration
	Log    *slog.Logger
	// Able diz se esta réplica pode assumir. Sem poder, ela não se registra nem disputa.
	Able func(ctx context.Context) error
	// Now é o relógio; nil usa o da máquina.
	Now func() Instant

	watched atomic.Pointer[Instant] // a última consulta que deu certo
	lease   atomic.Pointer[Lease]
	probed  atomic.Bool // quem distribui o tráfego já ouviu que ela está pronta
}

func (e *Elector) now() Instant {
	if e.Now == nil {
		return Now()
	}
	return e.Now()
}

// Lease é a vez desta réplica; nil enquanto ela espera.
func (e *Elector) Lease() *Lease { return e.lease.Load() }

// every é o intervalo entre renovações, poll o das consultas da reserva, e attempt o prazo
// de cada pedido ao registro.
func (e *Elector) every() time.Duration   { return e.TTL * 2 / 15 }
func (e *Elector) poll() time.Duration    { return e.TTL / 15 }
func (e *Elector) attempt() time.Duration { return e.TTL / 5 }

// limit é até quando a ativa trabalha sem renovar. O terço que sobra cobre a parada dela e
// a diferença de velocidade entre os relógios.
func (e *Elector) limit() time.Duration { return e.TTL * 2 / 3 }

// Acquire espera a vez e a toma. Só volta sem ela se ctx acabar.
func (e *Elector) Acquire(ctx context.Context) (*Lease, error) {
	var seen Turn
	var since Instant // desde quando seen está parada
	watching, trouble, refused := false, "", ""
	ticker := time.NewTicker(e.poll())
	defer ticker.Stop()
	for {
		turn, ahead, err := e.watch(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		reason := turn.Blocked
		if err != nil {
			reason = err.Error()
		}
		if reason != trouble && reason != "" {
			e.Log.Warn("a reserva não pode assumir agora", "motivo", reason)
		} else if reason != trouble {
			e.Log.Info("a reserva já pode assumir")
		}
		trouble = reason
		// O relógio é lido depois da resposta: a espera conta a partir do que já se viu.
		now := e.now()
		if err == nil {
			e.watched.Store(&now)
		}
		// Um Take que deu certo sem que a resposta chegasse: a vez já é desta réplica.
		mine := err == nil && turn.Holder == e.ID && !turn.Released
		switch {
		case mine:
			seen = Turn{Epoch: turn.Epoch - 1}
		case err != nil: // sem ver a vez, não se sabe se ela está parada
			watching = false
		case turn.Blocked != "" || !watching || turn.Epoch != seen.Epoch || turn.Beat != seen.Beat || turn.Released != seen.Released:
			if !watching || turn.Epoch != seen.Epoch {
				e.Log.Info("de reserva", "ativa", turn.Holder, "vez", turn.Epoch)
			}
			watching, seen, since = true, turn, now
		}
		if mine || watching && turn.Blocked == "" && now.AtLeast(since) >= e.wait(turn, ahead) {
			lease, err := e.take(ctx, seen)
			if err == nil {
				return lease, nil
			}
			// Só quem perdeu a disputa recomeça a espera. Uma falha não muda o que se viu: o
			// pedido só vale se a vez ainda estiver igual.
			if errors.Is(err, ErrLost) {
				e.Log.Info("outra réplica tomou a vez")
				watching = false
			} else if refused != err.Error() {
				refused = err.Error()
				e.Log.Warn("a vez não foi tomada; tentando de novo", "erro", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// wait é quanto a vez precisa ficar parada. A entregue vale na hora, mas uma réplica com
// preferência passa na frente: numa atualização, a mais nova é a que vai ficar.
func (e *Elector) wait(turn Turn, ahead int) time.Duration {
	switch {
	case !turn.Released:
		return e.TTL
	case ahead > 0:
		return e.TTL / 5
	}
	return 0
}

func (e *Elector) watch(ctx context.Context) (Turn, int, error) {
	ctx, cancel := context.WithTimeout(ctx, e.attempt())
	defer cancel()
	if e.Able != nil {
		if err := e.Able(ctx); err != nil {
			return Turn{}, 0, err
		}
	}
	return e.Ledger.Watch(ctx, e.ID, e.probed.Load())
}

func (e *Elector) take(ctx context.Context, seen Turn) (*Lease, error) {
	ctx, cancel := context.WithTimeout(ctx, e.attempt())
	defer cancel()
	sent := e.now()
	turn, err := e.Ledger.Take(ctx, seen, e.ID)
	if err != nil {
		return nil, err
	}
	e.Log.Info("esta réplica está na vez", "vez", turn.Epoch, "anterior", seen.Holder)
	l := &Lease{Turn: turn, elector: e, lost: make(chan struct{})}
	l.renewed.Store(&sent)
	e.lease.Store(l)
	return l, nil
}

// Lease é a vez desta réplica.
type Lease struct {
	Turn     Turn
	elector  *Elector
	renewed  atomic.Pointer[Instant] // quando se pediu a última renovação que deu certo
	reserves atomic.Int64
	once     sync.Once
	lost     chan struct{}
}

// Valid diz se esta réplica ainda pode agir. Depois de responder não, nunca mais diz sim.
func (l *Lease) Valid() bool {
	select {
	case <-l.lost:
		return false
	default:
	}
	if l.elector.now().AtMost(*l.renewed.Load()) < l.elector.limit() {
		return true
	}
	l.lose()
	return false
}

func (l *Lease) lose() { l.once.Do(func() { close(l.lost) }) }

// Lost fecha quando a vez acaba sem ter sido entregue.
func (l *Lease) Lost() <-chan struct{} { return l.lost }

// Reserves é quantas reservas podiam assumir na última renovação.
func (l *Lease) Reserves() int { return int(l.reserves.Load()) }

// Keep renova a vez até ctx acabar ou ela se perder. O vigia não espera a renovação: um
// pedido preso no banco não atrasa a parada.
func (l *Lease) Keep(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		ticker := time.NewTicker(l.elector.TTL / 60)
		defer ticker.Stop()
		for l.Valid() {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	ticker := time.NewTicker(l.elector.every())
	defer ticker.Stop()
	failing := false
	for {
		sent := l.elector.now()
		err := l.renew(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, ErrLost):
			l.elector.Log.Error("a vez é de outra réplica", "vez", l.Turn.Epoch)
			l.lose()
			return
		case err != nil:
			if !failing {
				l.elector.Log.Warn("a vez não foi renovada; sem conseguir, esta réplica para", "erro", err)
			}
			failing = true
		case l.Valid(): // a resposta que chega depois do prazo não devolve a vez
			l.renewed.Store(&sent)
			failing = false
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (l *Lease) renew(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, l.elector.attempt())
	defer cancel()
	reserves, err := l.elector.Ledger.Renew(ctx, l.Turn)
	if err == nil {
		l.reserves.Store(int64(reserves))
	}
	return err
}

// Release entrega a vez. Só chame com tudo parado: a reserva assume em seguida.
func (l *Lease) Release(ctx context.Context) error {
	if !l.Valid() {
		return ErrLost
	}
	ctx, cancel := context.WithTimeout(ctx, l.elector.attempt())
	defer cancel()
	return l.elector.Ledger.Release(ctx, l.Turn)
}
