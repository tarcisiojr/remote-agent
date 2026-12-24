package pgstore

import (
	"errors"
	"testing"
	"time"

	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/standby"
)

func openRelayTurns(t *testing.T, url string) *RelayTurns {
	t.Helper()
	turns, err := OpenRelayTurns(t.Context(), url, standby.DefaultTTL, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(turns.Close)
	return turns
}

func TestVezDoRelayNaoSeMisturaComADoControlPlane(t *testing.T) {
	url := storetest.NewDatabase(t)
	platform, relay := openTurns(t, url), openRelayTurns(t, url)
	mine := take(t, platform, "cp-a")
	first := take(t, relay.Turns, "relay-a")
	if turn, _ := watch(t, platform, "cp-b"); turn.Holder != "cp-a" || turn.Epoch != mine.Epoch {
		t.Errorf("a vez do control plane mudou: %+v", turn)
	}
	watch(t, relay.Turns, "relay-b")
	turn, reserves, err := relay.Current(t.Context())
	if err != nil || turn.Holder != "relay-a" || turn.Epoch != first.Epoch || reserves != 1 {
		t.Errorf("%+v, %d reservas, %v", turn, reserves, err)
	}
	if n, err := platform.Renew(t.Context(), mine); err != nil || n != 1 {
		t.Errorf("a reserva do Relay contou como do control plane: %d %v", n, err)
	}
	if _, err := relay.Renew(t.Context(), first); err != nil {
		t.Error(err)
	}
	if err := relay.Release(t.Context(), first); err != nil {
		t.Error(err)
	}
	if turn, _, _ := relay.Current(t.Context()); !turn.Released {
		t.Error("a vez entregue não aparece")
	}
}

// A última consulta de quem espera pode chegar por uma réplica lenta depois de ele tomar a vez.
func TestQuemEstaNaVezNaoEReservaDeSi(t *testing.T) {
	url := storetest.NewDatabase(t)
	platform, relay := openTurns(t, url), openRelayTurns(t, url)
	for name, turns := range map[string]*Turns{"control plane": platform, "Relay": relay.Turns} {
		mine := take(t, turns, "a")
		watch(t, turns, "a")
		if n, err := turns.Renew(t.Context(), mine); err != nil || n != 0 {
			t.Errorf("%s: sozinho, conta %d reservas: %v", name, n, err)
		}
		// Entre as que esperam, a mais nova assume primeiro: "b" é mais velha que a linha de "a".
		watch(t, turns, "b")
		if _, err := turns.pool.Exec(t.Context(), turns.sql("UPDATE platform_reserves SET started_at = started_at - interval '1 minute' WHERE id = 'b'")); err != nil {
			t.Fatal(err)
		}
		if _, ahead := watch(t, turns, "b"); ahead != 0 {
			t.Errorf("%s: a reserva espera por quem já está na vez: %d à frente", name, ahead)
		}
		if n, err := turns.Renew(t.Context(), mine); err != nil || n != 1 {
			t.Errorf("%s: com uma reserva, conta %d: %v", name, n, err)
		}
	}
	if _, reserves, err := relay.Current(t.Context()); err != nil || reserves != 1 {
		t.Errorf("a vez do Relay conta %d reservas: %v", reserves, err)
	}
}

// O pedido vai a todas as réplicas do control plane: as duas o levam ao banco.
func TestTomarAVezDuasVezesEUmaSo(t *testing.T) {
	relay := openRelayTurns(t, storetest.NewDatabase(t))
	seen, _ := watch(t, relay.Turns, "relay-a")
	first, err := relay.Take(t.Context(), seen, "relay-a")
	if err != nil {
		t.Fatal(err)
	}
	again, err := relay.Take(t.Context(), seen, "relay-a")
	if err != nil || again.Epoch != first.Epoch || again.Holder != "relay-a" {
		t.Errorf("a repetição perdeu a vez: %+v %v", again, err)
	}
	if _, err := relay.Take(t.Context(), seen, "relay-b"); !errors.Is(err, standby.ErrLost) {
		t.Errorf("dois Relays na vez: %v", err)
	}
	// Quem recebe a resposta da repetição conta o prazo a partir dela: a reserva que só viu a
	// primeira não pode tomar a vez.
	if again.Beat <= first.Beat {
		t.Errorf("a repetição não renovou a vez: batida %d, antes %d", again.Beat, first.Beat)
	}
	if _, err := relay.Take(t.Context(), first, "relay-b"); !errors.Is(err, standby.ErrLost) {
		t.Errorf("a reserva passou por cima da repetição: %v", err)
	}
	if err := relay.Release(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if _, err := relay.Take(t.Context(), seen, "relay-a"); !errors.Is(err, standby.ErrLost) {
		t.Errorf("um pedido atrasado retomou a vez entregue: %v", err)
	}
}

func TestCortesDeAcessoChegamAQuemAssume(t *testing.T) {
	relay := openRelayTurns(t, storetest.NewDatabase(t))
	ctx, now := t.Context(), time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(relay.Cut(ctx, "sbx-1", now))
	must(relay.Cut(ctx, "sbx-1", now.Add(-time.Hour)))
	must(relay.Cut(ctx, "sbx-antiga", now))
	must(relay.Cut(ctx, "sbx-vencida", now))
	_, err := relay.pool.Exec(ctx, "UPDATE relay_cuts SET at = now() - make_interval(hours => CASE sandbox_id WHEN 'sbx-antiga' THEN 1 ELSE 48 END) WHERE sandbox_id <> 'sbx-1'")
	must(err)

	all, err := relay.Cuts(ctx, false)
	must(err)
	if len(all) != 2 || !all["sbx-1"].Equal(now.Truncate(time.Millisecond)) || all["sbx-antiga"].IsZero() {
		t.Errorf("quem assume recebeu %v", all)
	}
	if recent, err := relay.Cuts(ctx, true); err != nil || len(recent) != 1 || recent["sbx-1"].IsZero() {
		t.Errorf("quem renova recebeu %v %v", recent, err)
	}
	must(relay.Cut(ctx, "sbx-2", now))
	var left int
	must(relay.pool.QueryRow(ctx, "SELECT count(*) FROM relay_cuts WHERE sandbox_id = 'sbx-vencida'").Scan(&left))
	if left != 0 {
		t.Error("o corte vencido ficou")
	}
}

// Desligar a opção põe no ar um Relay que não conhece a vez.
func TestDesligarAReservaTiraAVezDoRelay(t *testing.T) {
	url := storetest.NewDatabase(t)
	relay := openRelayTurns(t, url)
	mine := take(t, relay.Turns, "relay-a")
	single, err := Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()
	if _, err := relay.Renew(t.Context(), mine); !errors.Is(err, standby.ErrLost) {
		t.Errorf("o Relay continuou na vez: %v", err)
	}
}

func TestVezDoRelaySemBanco(t *testing.T) {
	if _, err := OpenRelayTurns(t.Context(), "isto não é um endereço", time.Second, quiet); err == nil {
		t.Error("endereço inválido")
	}
	relay := openRelayTurns(t, storetest.NewDatabase(t))
	relay.Close()
	if _, _, err := relay.Current(t.Context()); err == nil {
		t.Error("Current sem banco")
	}
	if err := relay.Cut(t.Context(), "sbx-1", time.Now()); err == nil {
		t.Error("Cut sem banco")
	}
	if _, err := relay.Cuts(t.Context(), false); err == nil {
		t.Error("Cuts sem banco")
	}
}
