package controlplane_test

import (
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func TestFiltros(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		op    cp.FilterOp
		value any
		wants []any
		match bool
	}{
		{cp.OpEq, "a", []any{"a"}, true},
		{cp.OpEq, true, []any{false}, false},
		{cp.OpIn, 2.0, []any{1.0, 2.0}, true},
		{cp.OpIn, "c", []any{"a", "b"}, false},
		{cp.OpLike, "Corrigir LOGIN", []any{"login"}, true},
		{cp.OpGt, 2.0, []any{2.0}, false},
		{cp.OpGte, 2.0, []any{2.0}, true},
		{cp.OpLt, now, []any{now.Add(1)}, true},
		{cp.OpLte, now.Add(1), []any{now}, false},
	} {
		if got := (cp.Filter{Op: c.op, Values: c.wants}).Match(c.value); got != c.match {
			t.Errorf("%v %s %v = %v", c.value, c.op, c.wants, got)
		}
	}
	if cp.CompareValues(nil, "a") >= 0 || cp.CompareValues("a", nil) <= 0 || cp.CompareValues(nil, nil) != 0 || cp.CompareValues(1, 2) != 0 {
		t.Error("campo ausente vem antes")
	}
}
