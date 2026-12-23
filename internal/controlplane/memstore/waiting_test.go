package memstore

import (
	"context"
	"fmt"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// O relógio pode repetir o instante entre duas chegadas, e a fila ainda segue a ordem delas.
func TestFilaSegueAOrdemDeChegadaNoMesmoInstante(t *testing.T) {
	ctx, s := context.Background(), New()
	const n = 200
	for i := range n {
		if err := s.CreateTask(ctx, cp.Task{ID: fmt.Sprintf("tsk-%03d", i), State: cp.TaskStarting}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n { // ao contrário dos nomes, que desempatariam
		if err := s.WaitTask(ctx, fmt.Sprintf("tsk-%03d", n-1-i), cp.Wait{}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.WaitingTasks(ctx)
	if err != nil || len(list) != n {
		t.Fatalf("%d %v", len(list), err)
	}
	for i, k := range list {
		if want := fmt.Sprintf("tsk-%03d", n-1-i); k.ID != want {
			t.Fatalf("lugar %d: %s, esperado %s", i, k.ID, want)
		}
	}
}
