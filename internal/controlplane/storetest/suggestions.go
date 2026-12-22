package storetest

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

var (
	pending  = cp.SuggestionStatus{State: cp.SuggestionPending}
	sending  = cp.SuggestionStatus{State: cp.SuggestionAccepted, Delivery: cp.DeliverySending}
	sent     = cp.SuggestionStatus{State: cp.SuggestionAccepted, Delivery: cp.DeliverySent}
	refused  = cp.SuggestionStatus{State: cp.SuggestionRefused}
	generous = cp.SuggestionLimits{PendingPerShare: 100, PendingPerSession: 100, PerHour: 100}
)

func testSuggestions(t *testing.T, s cp.Store) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(name string) string {
		u, err := s.UpsertUser(ctx, cp.User{Subject: "sug|" + name, Email: name + "@x.com", Name: name, Role: cp.RoleDev})
		must(err)
		return u.ID
	}
	ana, bia, caio := person("ana"), person("bia"), person("caio")
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: ana, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	at := time.Now().UTC().Truncate(time.Second)
	share := func(id, session, user string, level cp.ShareLevel) {
		t.Helper()
		_, err := s.PutSessionShares(ctx, []cp.SessionShare{{ID: id, SandboxID: "sbx-1", Session: session, OwnerID: ana, UserID: user, Level: level, CreatedAt: at, ExpiresAt: at.Add(time.Hour), SessionCreatedAt: at}}, 10)
		must(err)
	}
	share("bia-main", "main", bia, cp.ShareSuggest)
	share("caio-main", "main", caio, cp.ShareSuggest)
	share("bia-outra", "outra", bia, cp.ShareSuggest)
	share("caio-outra", "outra", caio, cp.ShareWatch)

	n := 0
	fresh := func(share string) cp.Suggestion {
		n++
		id := fmt.Sprintf("sug-%02d", n)
		return cp.Suggestion{ID: id, ShareID: share, SessionCreatedAt: at, Text: "texto " + id, Digest: "d-" + id, State: cp.SuggestionPending, CreatedAt: at.Add(time.Duration(n) * time.Second), ExpiresAt: at.Add(30 * time.Minute)}
	}
	put := func(share string) cp.Suggestion {
		t.Helper()
		o := fresh(share)
		must(s.PutSuggestion(ctx, o, generous))
		return o
	}
	move := func(o cp.Suggestion, digest string, from, to cp.SuggestionStatus, now time.Time) (cp.Suggestion, error) {
		return s.MoveSuggestion(ctx, o.ID, digest, from, to, now)
	}
	now := at.Add(time.Minute)

	// O nível, a sessão e o convite são os de agora.
	watch, other, none := fresh("caio-outra"), fresh("bia-main"), fresh("nao")
	other.SessionCreatedAt = at.Add(time.Second)
	for name, o := range map[string]cp.Suggestion{"só ver": watch, "outra sessão de mesmo nome": other, "sem convite": none} {
		if err := s.PutSuggestion(ctx, o, generous); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}

	first := put("bia-main")
	list, err := s.Suggestions(ctx, cp.SuggestionFilter{ID: first.ID})
	must(err)
	if len(list) != 1 || list[0].Text != first.Text || list[0].Digest != first.Digest || list[0].Status() != pending || list[0].AnsweredAt != nil || !list[0].SessionCreatedAt.Equal(at) || !list[0].ExpiresAt.Equal(first.ExpiresAt) {
		t.Errorf("guardada: %+v", list)
	}
	second, third := put("caio-main"), put("bia-outra")
	for want, f := range map[string]cp.SuggestionFilter{
		first.ID + " " + second.ID: {SandboxID: "sbx-1", Session: "main"},
		first.ID:                   {ShareID: "bia-main"},
		third.ID:                   {SandboxID: "sbx-1", Session: "outra"},
		"":                         {SandboxID: "nao"},
	} {
		list, err := s.Suggestions(ctx, f)
		must(err)
		ids := []string{}
		for _, o := range list {
			ids = append(ids, o.ID)
		}
		if got := strings.Join(ids, " "); got != want {
			t.Errorf("%+v: %q, esperado %q", f, got, want)
		}
	}
	counts := func(now time.Time) string {
		t.Helper()
		got, err := s.PendingSuggestions(ctx, []string{"sbx-1", "sbx-2"}, now)
		must(err)
		return fmt.Sprint(got[[2]string{"sbx-1", "main"}], got[[2]string{"sbx-1", "outra"}], len(got))
	}
	if got := counts(now); got != "2 1 2" {
		t.Errorf("pendentes: %s", got)
	}
	if got := counts(first.ExpiresAt); got != "0 0 0" {
		t.Errorf("pendentes no fim do prazo: %s", got)
	}

	// Só com o texto que foi mostrado, no prazo, e uma vez.
	for name, c := range map[string]struct {
		digest string
		from   cp.SuggestionStatus
		now    time.Time
	}{"outro texto": {"d-x", pending, now}, "no fim do prazo": {first.Digest, pending, first.ExpiresAt}, "de outro estado": {first.Digest, sending, now}} {
		if _, err := move(first, c.digest, c.from, sending, c.now); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.MoveSuggestion(ctx, "nao", "", pending, refused, now); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("inexistente: %v", err)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := move(first, first.Digest, pending, sending, now); err == nil {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Errorf("%d levaram a mesma sugestão", won.Load())
	}

	// A que está a caminho também conta como repetida; a respondida, não.
	again := fresh("bia-main")
	again.Digest = first.Digest
	if err := s.PutSuggestion(ctx, again, generous); !errors.Is(err, cp.ErrSuggestionRepeated) {
		t.Errorf("repetida a caminho: %v", err)
	}
	back, err := move(first, "", sending, pending, now)
	must(err)
	if back.Status() != pending || back.AnsweredAt != nil {
		t.Errorf("devolvida: %+v", back)
	}
	if err := s.PutSuggestion(ctx, again, generous); !errors.Is(err, cp.ErrSuggestionRepeated) {
		t.Errorf("repetida à espera: %v", err)
	}
	done, err := move(first, "", pending, refused, now)
	must(err)
	if done.Status() != refused || done.AnsweredAt == nil || !done.AnsweredAt.Equal(now) {
		t.Errorf("recusada: %+v", done)
	}
	must(s.PutSuggestion(ctx, again, generous))

	// Limites: por convite, por sessão e por hora, com as respondidas.
	for name, limits := range map[string]cp.SuggestionLimits{
		"por convite": {PendingPerShare: 1, PendingPerSession: 100, PerHour: 100},
		"por sessão":  {PendingPerShare: 100, PendingPerSession: 2, PerHour: 100},
		"por hora":    {PendingPerShare: 100, PendingPerSession: 100, PerHour: 3},
	} {
		if err := s.PutSuggestion(ctx, fresh("bia-main"), limits); !errors.Is(err, cp.ErrTooManySuggestions) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Por hora, conta a pessoa, e não a sessão; e só a última hora.
	hourly := cp.SuggestionLimits{PendingPerShare: 100, PendingPerSession: 100, PerHour: 3}
	if err := s.PutSuggestion(ctx, fresh("bia-outra"), hourly); !errors.Is(err, cp.ErrTooManySuggestions) {
		t.Errorf("na outra sessão: %v", err)
	}
	must(s.PutSuggestion(ctx, fresh("caio-main"), hourly))
	later := fresh("bia-outra")
	later.CreatedAt, later.ExpiresAt = at.Add(2*time.Hour), at.Add(3*time.Hour)
	must(s.PutSuggestion(ctx, later, cp.SuggestionLimits{PendingPerShare: 1, PendingPerSession: 1, PerHour: 1})) // as vencidas não ocupam lugar

	// Ao mesmo tempo, em sessões diferentes, os limites valem do mesmo jeito.
	share("duda-1", "a", person("duda"), cp.ShareSuggest)
	share("duda-2", "b", person("duda"), cp.ShareSuggest)
	var kept atomic.Int32
	for i := range 12 {
		o := fresh([]string{"duda-1", "duda-2"}[i%2])
		wg.Go(func() {
			if s.PutSuggestion(ctx, o, cp.SuggestionLimits{PendingPerShare: 100, PendingPerSession: 100, PerHour: 5}) == nil {
				kept.Add(1)
			}
		})
	}
	wg.Wait()
	if kept.Load() != 5 {
		t.Errorf("simultâneas: %d gravadas, esperado 5", kept.Load())
	}

	// O tempo: vence a pendente, desconhece a entrega que parou e esquece as antigas.
	status := func(id string) string {
		t.Helper()
		list, err := s.Suggestions(ctx, cp.SuggestionFilter{ID: id})
		must(err)
		if len(list) == 0 {
			return "nenhuma"
		}
		return string(list[0].State) + "/" + string(list[0].Delivery)
	}
	share("limpeza", "limpeza", bia, cp.ShareSuggest)
	waits, stuck, recent, over := put("limpeza"), put("limpeza"), put("limpeza"), put("limpeza")
	for o, when := range map[string]time.Time{stuck.ID: now, recent.ID: now.Add(2 * time.Minute), over.ID: now} {
		_, err := s.MoveSuggestion(ctx, o, "", pending, sending, when)
		must(err)
	}
	_, err = move(over, "", sending, sent, now.Add(-time.Minute))
	must(err)
	must(s.SweepSuggestions(ctx, waits.ExpiresAt.Add(-time.Second), now.Add(time.Minute), now))
	for id, want := range map[string]string{waits.ID: "pending/", stuck.ID: "accepted/unknown", recent.ID: "accepted/sending", over.ID: "nenhuma"} {
		if got := status(id); got != want {
			t.Errorf("%s: %s, esperado %s", id, got, want)
		}
	}
	must(s.SweepSuggestions(ctx, waits.ExpiresAt, now, at))
	if got := status(waits.ID); got != "expired/" {
		t.Errorf("no fim do prazo: %s", got)
	}

	// O fim do convite leva as dele.
	_, err = s.DeleteSessionShares(ctx, cp.ShareFilter{ID: "limpeza"})
	must(err)
	if got := status(stuck.ID); got != "nenhuma" {
		t.Errorf("depois do convite: %s", got)
	}
}
