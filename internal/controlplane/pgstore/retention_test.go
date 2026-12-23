package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

func TestPrazosComOBancoFora(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	s.Close()
	_, read := s.DataRetention(ctx)
	_, count := s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredAudit: time.Now()})
	_, purge := s.PurgeExpired(ctx, cp.ExpiredAudit, time.Now(), 1, 0, func(int) cp.AuditEntry { return cp.AuditEntry{} })
	for name, err := range map[string]error{"DataRetention": read, "CountExpired": count, "PurgeExpired": purge, "SetDataRetention": s.SetDataRetention(ctx, cp.DataRetention{}, cp.AuditEntry{}), "AppendAudit": s.AppendAudit(ctx, cp.AuditEntry{})} {
		if err == nil || errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: esperava a falha do banco, veio %v", name, err)
		}
	}
}

// O registro da limpeza e a exclusão são uma coisa só: sem ele, nada sai.
func TestLimpezaSemRegistroNaoApaga(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	for range 3 {
		if err := s.AppendAudit(ctx, cp.AuditEntry{Action: "antiga"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(ctx, "ALTER TABLE audit_log ADD CONSTRAINT recusa CHECK (action <> 'retention.purge')"); err != nil {
		t.Fatal(err)
	}
	soon := time.Now().Add(time.Hour)
	n, err := s.PurgeExpired(ctx, cp.ExpiredAudit, soon, 10, 0, func(int) cp.AuditEntry { return cp.AuditEntry{Action: "retention.purge"} })
	left, countErr := s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredAudit: soon})
	if err == nil || n != 0 || countErr != nil || left[cp.ExpiredAudit] != 3 {
		t.Fatalf("saíram %d (%v), ficaram %v (%v)", n, err, left, countErr)
	}
}

// A tarefa que alguém está retomando agora não some, e a limpeza não espera por ela.
func TestLimpezaPulaATarefaTravada(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@example.com", Name: "Ana", Role: cp.RoleDev})
	if err == nil {
		err = s.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: ana.ID, Provider: cp.ProviderGitLab})
	}
	for i, id := range []string{"tsk-1", "tsk-2"} {
		err = errors.Join(err, s.CreateTask(ctx, cp.Task{ID: id, TriggerID: "trg-1", OwnerID: ana.ID, IssueIID: i + 1, State: cp.TaskDone}))
	}
	if err != nil {
		t.Fatal(err)
	}
	purge := func() int {
		t.Helper()
		n, err := s.PurgeExpired(ctx, cp.ExpiredTasks, time.Now().Add(time.Hour), 10, 0, func(int) cp.AuditEntry { return cp.AuditEntry{Action: "limpeza"} })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tasks SET state = 'starting' WHERE id = 'tsk-1'"); err != nil {
			return err
		}
		if n := purge(); n != 1 {
			t.Errorf("com uma travada, saíram %d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := purge(); n != 0 {
		t.Errorf("a que recomeçou saiu: %d", n)
	}
}

// Quem manda guardar para sempre espera o lote que já começou: depois de salvo,
// nada mais sai. Vale também na primeira mudança, quando ainda não há prazos salvos.
func TestPrazoNaoMudaNoMeioDoLote(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	for revision := range int64(2) {
		if err := s.AppendAudit(ctx, cp.AuditEntry{Action: "antiga"}); err != nil {
			t.Fatal(err)
		}
		forever := cp.DataRetention{Revision: revision}
		var during error
		n, err := s.PurgeExpired(ctx, cp.ExpiredAudit, time.Now().Add(time.Hour), 10, revision, func(int) cp.AuditEntry {
			short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			defer cancel()
			during = s.SetDataRetention(short, forever, cp.AuditEntry{Action: "prazos"})
			return cp.AuditEntry{Action: "limpeza"}
		})
		if err != nil || n == 0 {
			t.Fatalf("revisão %d: saíram %d (%v)", revision, n, err)
		}
		if !errors.Is(during, context.DeadlineExceeded) {
			t.Errorf("revisão %d: os prazos mudaram no meio do lote: %v", revision, during)
		}
		if err := s.SetDataRetention(ctx, forever, cp.AuditEntry{Action: "prazos"}); err != nil {
			t.Fatal(err)
		}
	}
}
