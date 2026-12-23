package pgstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/standby"
)

func plainDial(next standby.Dial) standby.Dial { return next }

func openTurns(t *testing.T, url string) *Turns {
	t.Helper()
	turns, err := OpenTurns(t.Context(), url, standby.DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(turns.Close)
	return turns
}

func watch(t *testing.T, turns *Turns, id string) (standby.Turn, int) {
	t.Helper()
	turn, ahead, err := turns.Watch(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	return turn, ahead
}

func take(t *testing.T, turns *Turns, id string) standby.Turn {
	t.Helper()
	seen, _ := watch(t, turns, id)
	mine, err := turns.Take(t.Context(), seen, id)
	if err != nil {
		t.Fatal(err)
	}
	return mine
}

func active(t *testing.T, url string, epoch int32) *Store {
	t.Helper()
	s, err := OpenActive(t.Context(), url, epoch, plainDial)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestVezEDeQuemATomouPrimeiro(t *testing.T) {
	url := storetest.NewDatabase(t)
	// Duas réplicas criando o registro ao mesmo tempo.
	opened := make(chan error, 6)
	for range cap(opened) {
		go func() {
			turns, err := OpenTurns(context.Background(), url, standby.DefaultTTL)
			if err == nil {
				turns.Close()
			}
			opened <- err
		}()
	}
	for range cap(opened) {
		if err := <-opened; err != nil {
			t.Fatal(err)
		}
	}
	turns := openTurns(t, url)
	seen, _ := watch(t, turns, "a")
	results := make(chan error, 8)
	for i := range cap(results) {
		go func() {
			_, err := turns.Take(context.Background(), seen, string(rune('a'+i)))
			results <- err
		}()
	}
	won := 0
	for range cap(results) {
		switch err := <-results; {
		case err == nil:
			won++
		case !errors.Is(err, standby.ErrLost):
			t.Error(err)
		}
	}
	if won != 1 {
		t.Fatalf("%d tomaram a mesma vez", won)
	}
}

func TestRenovarEEntregarSoNaVez(t *testing.T) {
	turns := openTurns(t, storetest.NewDatabase(t))
	a := take(t, turns, "a")
	watch(t, turns, "velha")
	if _, ahead := watch(t, turns, "nova"); ahead != 0 {
		t.Errorf("%d mais novas que a nova", ahead)
	}
	if _, ahead := watch(t, turns, "velha"); ahead != 1 {
		t.Errorf("%d mais novas que a velha", ahead)
	}
	// A que o cluster ainda não deu por pronta não receberia tráfego: fica para trás.
	if _, ahead, err := turns.Watch(t.Context(), "nova", false); err != nil || ahead != 1 {
		t.Errorf("%d com preferência sobre a que ainda não está pronta (%v)", ahead, err)
	}
	if _, ahead := watch(t, turns, "velha"); ahead != 0 {
		t.Errorf("a velha espera por %d que não está pronta", ahead)
	}
	if reserves, err := turns.Renew(t.Context(), a); err != nil || reserves != 2 {
		t.Fatalf("%d reservas, %v", reserves, err)
	}
	stale, _ := watch(t, turns, "nova")
	if _, err := turns.Renew(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.Take(t.Context(), stale, "nova"); !errors.Is(err, standby.ErrLost) {
		t.Errorf("tomou a vez que tinha sido renovada: %v", err)
	}
	if err := turns.Release(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if turn, _ := watch(t, turns, "nova"); !turn.Released || turn.Holder != "a" || turn.Blocked != "" {
		t.Errorf("%+v", turn)
	}
	b := take(t, turns, "nova")
	if b.Epoch != a.Epoch+1 {
		t.Errorf("vez %d depois da %d", b.Epoch, a.Epoch)
	}
	if _, err := turns.Renew(t.Context(), a); !errors.Is(err, standby.ErrLost) {
		t.Errorf("renovação atrasada: %v", err)
	}
	if err := turns.Release(t.Context(), a); !errors.Is(err, standby.ErrLost) {
		t.Errorf("entrega atrasada: %v", err)
	}
}

// Uma transação aberta pela réplica anterior, com a gravação já feita, não termina depois da
// troca, e ela não abre outra conexão.
func TestGravacaoAtrasadaERecusada(t *testing.T) {
	url := storetest.NewDatabase(t)
	turns := openTurns(t, url)
	a := take(t, turns, "a")
	if err := turns.Fence(t.Context(), a.Epoch); err != nil {
		t.Fatal(err)
	}
	old := active(t, url, a.Epoch)
	late, err := old.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := late.Exec(t.Context(), "UPDATE usage_clock SET since = '2001-01-01'"); err != nil {
		t.Fatal(err)
	}
	b := take(t, turns, "b")
	if err := turns.Fence(t.Context(), b.Epoch); err != nil {
		t.Fatal(err)
	}
	if err := late.Commit(t.Context()); err == nil {
		t.Error("a gravação da réplica anterior valeu depois da troca")
	}
	fresh := active(t, url, b.Epoch)
	var kept bool
	if err := fresh.pool.QueryRow(t.Context(), "SELECT since > '2002-01-01' FROM usage_clock").Scan(&kept); err != nil || !kept {
		t.Errorf("a gravação atrasada ficou: %v", err)
	}
	if err := old.BeatUsage(t.Context()); !errors.Is(err, standby.ErrLost) {
		t.Errorf("a réplica anterior voltou ao banco: %v", err)
	}
	if err := fresh.BeatUsage(t.Context()); err != nil {
		t.Errorf("a ativa perdeu o banco com a barreira: %v", err)
	}
	// A barreira de uma vez não encerra as conexões dela mesma.
	if err := turns.Fence(t.Context(), b.Epoch); err != nil {
		t.Fatal(err)
	}
	if err := fresh.BeatUsage(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestBarreiraQueNaoSeConfirmaNaoDeixaComecar(t *testing.T) {
	url := storetest.NewDatabase(t)
	turns := openTurns(t, url)
	// Uma conexão que o usuário da plataforma não consegue encerrar segura a trava.
	holder, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background())
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock_shared($1, 1)", int32(turnLock)); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(t.Context(), "CREATE ROLE ra_fraco LOGIN PASSWORD 'fraco'; GRANT ALL ON ALL TABLES IN SCHEMA public TO ra_fraco"); err != nil && !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.User, cfg.ConnConfig.Password = "ra_fraco", "fraco"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := (&Turns{pool: pool, ttl: turns.ttl}).Fence(t.Context(), 2); err == nil {
		t.Error("a barreira passou com uma conexão da vez anterior aberta")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := turns.Fence(ctx, 2); err == nil {
		t.Error("a barreira cancelada passou")
	}
}

// A 0.7.0 não conhece a vez. Enquanto ela estiver no ar, ninguém assume: nem na primeira
// vez, nem depois de voltar a ela e atualizar de novo.
func TestEsperaAVersaoQueNaoConheceAVez(t *testing.T) {
	url := storetest.NewDatabase(t)
	legacy, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	turns := openTurns(t, url)
	if turn, _ := watch(t, turns, "a"); turn.Blocked == "" {
		t.Fatal("assumiria com a versão antiga no ar")
	}
	legacy.Close()
	settled := func() standby.Turn { // o Postgres leva um instante para tirar a conexão da lista
		t.Helper()
		var turn standby.Turn
		for range 100 {
			if turn, _ = watch(t, turns, "a"); turn.Blocked == "" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		return turn
	}
	if turn := settled(); turn.Blocked != "" || turn.Released {
		t.Fatalf("%+v", turn)
	}
	a := take(t, turns, "a")
	s := active(t, url, a.Epoch)
	if err := s.BeatUsage(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := turns.Release(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// Sem a vez, alguém bateu o relógio do uso bem depois da última renovação.
	old, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	if turn, _ := watch(t, turns, "a"); turn.Blocked != "" || !turn.Released {
		t.Errorf("uma ferramenta ligada ao banco segurou a troca: %+v", turn)
	}
	if _, err := old.Exec(t.Context(), "UPDATE usage_clock SET beat_at = now() + interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if turn, _ := watch(t, turns, "a"); turn.Blocked == "" {
		t.Error("assumiria com a versão antiga de volta")
	}
	old.Close(t.Context())
	if turn := settled(); turn.Blocked != "" || turn.Released {
		t.Errorf("%+v", turn)
	}
}

func TestDesligarAReservaTiraAVez(t *testing.T) {
	url := storetest.NewDatabase(t)
	turns := openTurns(t, url)
	a := take(t, turns, "a")
	single, err := Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()
	if _, err := turns.Renew(t.Context(), a); !errors.Is(err, standby.ErrLost) {
		t.Errorf("a ativa continuou na vez: %v", err)
	}
	if turn, _ := watch(t, turns, "b"); turn.Blocked == "" {
		t.Error("assumiria com a plataforma de uma réplica no ar")
	}
}

func TestReservaRecusaBancoMaisNovo(t *testing.T) {
	url := storetest.NewDatabase(t)
	turns := openTurns(t, url)
	if err := turns.Able(t.Context()); err != nil {
		t.Errorf("banco vazio: %v", err)
	}
	s, err := Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := turns.Able(t.Context()); err != nil {
		t.Errorf("banco desta versão: %v", err)
	}
	if _, err := s.pool.Exec(t.Context(), "INSERT INTO schema_migrations (name) VALUES ('migrations/9999_futura.sql')"); err != nil {
		t.Fatal(err)
	}
	if err := turns.Able(t.Context()); err == nil || !strings.Contains(err.Error(), "9999_futura") {
		t.Errorf("banco mais novo: %v", err)
	}
}

func TestVezSemBanco(t *testing.T) {
	if _, err := OpenTurns(t.Context(), "isto não é um endereço", time.Second); err == nil {
		t.Error("endereço inválido")
	}
	if _, err := OpenActive(t.Context(), "isto não é um endereço", 1, plainDial); err == nil {
		t.Error("endereço inválido")
	}
	turns := openTurns(t, storetest.NewDatabase(t))
	turns.Close()
	if _, _, err := turns.Watch(t.Context(), "a", true); err == nil {
		t.Error("Watch sem banco")
	}
	if _, err := turns.Take(t.Context(), standby.Turn{}, "a"); err == nil || errors.Is(err, standby.ErrLost) {
		t.Errorf("Take sem banco: %v", err)
	}
	if _, err := turns.Renew(t.Context(), standby.Turn{}); err == nil || errors.Is(err, standby.ErrLost) {
		t.Errorf("Renew sem banco: %v", err)
	}
	if err := turns.Release(t.Context(), standby.Turn{}); err == nil || errors.Is(err, standby.ErrLost) {
		t.Errorf("Release sem banco: %v", err)
	}
}
