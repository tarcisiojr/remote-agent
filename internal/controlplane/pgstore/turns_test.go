package pgstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/standby"
)

var quiet = slog.New(slog.DiscardHandler)

func plainDial(next standby.Dial) standby.Dial { return next }

func openTurns(t *testing.T, url string) *Turns {
	t.Helper()
	turns, err := OpenTurns(t.Context(), url, standby.DefaultTTL, quiet)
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
			turns, err := OpenTurns(context.Background(), url, standby.DefaultTTL, quiet)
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
	weak := "ra_fraco_" + strings.ToLower(rand.Text()) // os papéis são do servidor inteiro
	if _, err := holder.Exec(t.Context(), "CREATE ROLE "+weak+" LOGIN PASSWORD 'fraco'"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := holder.Exec(context.Background(), "DROP ROLE "+weak); err != nil {
			t.Error(err)
		}
	}()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.User, cfg.ConnConfig.Password = weak, "fraco"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var denied *pgconn.PgError
	if err := (&Turns{pool: pool, ttl: turns.ttl, log: quiet}).Fence(t.Context(), 2); !errors.As(err, &denied) || denied.Code != "42501" {
		t.Errorf("a barreira deveria parar na falta de permissão: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := turns.Fence(ctx, 2); !errors.Is(err, context.Canceled) {
		t.Errorf("a barreira cancelada: %v", err)
	}
}

// Enquanto a barreira não se confirma, ninguém atende: os registros dizem o que falta.
func TestBarreiraPresaAvisa(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		log := slog.New(slog.NewTextHandler(&out, nil))
		started := time.Now()
		err := waitGone(t.Context(), log, func(context.Context) (int, error) {
			switch waited := time.Since(started); {
			case waited < time.Second:
				return 5, nil
			case waited < 40*time.Second:
				return 2, nil
			}
			return 0, nil
		})
		if err != nil || strings.Count(out.String(), "conexoes=2") != 2 || strings.Contains(out.String(), "conexoes=5") {
			t.Errorf("%v\n%s", err, out.String())
		}
		out.Reset()
		if err := waitGone(t.Context(), log, func(context.Context) (int, error) { return 0, nil }); err != nil || out.Len() != 0 {
			t.Errorf("uma troca comum avisou: %v %s", err, out.String())
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := waitGone(ctx, log, func(context.Context) (int, error) { return 1, nil }); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("parada no meio da barreira: %v", err)
		}
	})
}

// pooler repassa ao Postgres e troca o PID que ele anuncia, como faz um PgBouncer.
func pooler(t *testing.T, url string) string {
	t.Helper()
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))))
			if err != nil {
				client.Close()
				return
			}
			go func() { defer server.Close(); _, _ = io.Copy(server, client) }()
			go func() {
				defer client.Close()
				for { // cada mensagem é um tipo, o tamanho e o corpo
					head := make([]byte, 5)
					if _, err := io.ReadFull(server, head); err != nil {
						return
					}
					body := make([]byte, binary.BigEndian.Uint32(head[1:])-4)
					if _, err := io.ReadFull(server, body); err != nil {
						return
					}
					if head[0] == 'K' {
						body[3] ^= 1
					}
					if _, err := client.Write(append(head, body...)); err != nil {
						return
					}
				}
			}()
		}
	}()
	return fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable", cfg.User, cfg.Password, ln.Addr(), cfg.Database)
}

func TestRecusaIntermediarioDoBanco(t *testing.T) {
	url := storetest.NewDatabase(t)
	through := pooler(t, url)
	if turns, err := OpenTurns(t.Context(), through, standby.DefaultTTL, quiet); !errors.Is(err, errPooled) {
		if err == nil {
			turns.Close()
		}
		t.Errorf("a trava não vale através de um intermediário: %v", err)
	}
	openTurns(t, url)
}

// A presença segue o prazo: com o mais longo, a reserva consulta a cada 8 segundos.
func TestReservaContaEnquantoConsulta(t *testing.T) {
	url := storetest.NewDatabase(t)
	for ttl, late := range map[time.Duration]time.Duration{standby.MinTTL: 5 * time.Second, standby.DefaultTTL: 8 * time.Second, standby.MaxTTL: 40 * time.Second} {
		turns, err := OpenTurns(t.Context(), url, ttl, quiet)
		if err != nil {
			t.Fatal(err)
		}
		a := take(t, turns, "a")
		count := func(ago time.Duration) int {
			t.Helper()
			watch(t, turns, "b")
			if _, err := turns.pool.Exec(t.Context(), "UPDATE platform_reserves SET seen_at = now() - make_interval(secs => $1)", ago.Seconds()); err != nil {
				t.Fatal(err)
			}
			n, err := turns.Renew(t.Context(), a)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if count(late) != 1 || count(ttl) != 0 {
			t.Errorf("com o prazo de %s, a reserva some cedo ou tarde demais", ttl)
		}
		turns.Close()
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
	if _, err := OpenTurns(t.Context(), "isto não é um endereço", time.Second, quiet); err == nil {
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

// Um comando no servidor, como o que zera o segundo fator, roda com a plataforma no ar.
func TestComandoNaoMexeNaVez(t *testing.T) {
	url := storetest.NewDatabase(t)
	if _, err := OpenBeside(t.Context(), url); err == nil {
		t.Fatal("abriu um banco que ainda não está nesta versão")
	}
	var migrated bool
	turns := openTurns(t, url)
	if err := turns.pool.QueryRow(t.Context(), "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&migrated); err != nil || migrated {
		t.Fatalf("a recusa alterou o banco: %v %v", migrated, err)
	}
	a := take(t, turns, "a")
	active(t, url, a.Epoch)

	beside, err := OpenBeside(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(beside.Close)
	if err := beside.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.Renew(t.Context(), a); err != nil {
		t.Errorf("o comando tirou a vez de quem atende: %v", err)
	}
	if turn, _ := watch(t, turns, "b"); turn.Blocked != "" || turn.Epoch != a.Epoch {
		t.Errorf("o comando mudou o que a reserva vê: %+v", turn)
	}
	if err := turns.Fence(t.Context(), a.Epoch+1); err != nil {
		t.Fatal(err)
	}
	if err := beside.Ping(t.Context()); err != nil {
		t.Errorf("a troca encerrou o comando: %v", err)
	}
}
