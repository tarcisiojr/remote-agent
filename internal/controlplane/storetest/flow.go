package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

func testFlow(t *testing.T, s cp.Store) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	u, err := s.UpsertUser(ctx, cp.User{Subject: "f", Email: "f@x.com", Name: "Fê", Role: cp.RoleDev})
	must(err)
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-f", Provider: cp.ProviderGitLab, OwnerID: u.ID, RepoURL: "https://git.example.com/acme/api", Label: "agent"}))
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-g", Provider: cp.ProviderGitLab, OwnerID: u.ID, RepoURL: "https://git.example.com/acme/api", Label: "agent"}))

	if got, err := s.GetTrigger(ctx, "trg-f"); err != nil || got.Flow != nil || got.FlowError != "" {
		t.Fatalf("sem fluxo: %+v, %v", got.Flow, err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	flow := cp.Flow{BoardID: "7", BoardName: "Sprint", BoardURL: "https://git.example.com/b/7", AnyMover: true, Stages: map[string]scm.Column{cp.StageQueue: {ID: "label:Fila", Name: "Fila"}}}
	old := cp.FlowCard{IssueIID: 1, Seen: "label:Fila", SeenAt: now, NextTry: now}
	must(s.SetTriggerFlow(ctx, "trg-f", &flow, []cp.FlowCard{old}))
	must(s.SetFlowError(ctx, "trg-f", "sem permissão"))
	got, err := s.GetTrigger(ctx, "trg-f")
	if err != nil || got.Flow == nil || !reflect.DeepEqual(*got.Flow, flow) || got.FlowError != "sem permissão" {
		t.Fatalf("com fluxo: %+v %q, %v", got.Flow, got.FlowError, err)
	}
	if list, err := s.FlowTriggers(ctx); err != nil || len(list) != 1 || list[0].ID != "trg-f" {
		t.Fatalf("FlowTriggers = %+v, %v", list, err)
	}

	card := cp.FlowCard{
		TriggerID: "trg-f", IssueIID: 2, Seen: "label:Fazendo", SeenAt: now, Closed: true, Stage: cp.StageWorking,
		Want: cp.StageReview, Tries: 3, NextTry: now.Add(time.Hour), Paused: true, Change: true, Disputes: 2, Ending: true,
	}
	must(s.PutFlowCard(ctx, card))
	same := func(what string, got, want cp.FlowCard) {
		t.Helper()
		if !got.SeenAt.Equal(want.SeenAt) || !got.NextTry.Equal(want.NextTry) {
			t.Errorf("%s: datas %v %v", what, got.SeenAt, got.NextTry)
		}
		got.SeenAt, got.NextTry, want.SeenAt, want.NextTry = time.Time{}, time.Time{}, time.Time{}, time.Time{}
		if got != want {
			t.Errorf("%s: %+v, esperado %+v", what, got, want)
		}
	}
	read, err := s.FlowCard(ctx, "trg-f", 2)
	must(err)
	same("gravado", read, card)
	card.Tries, card.NextTry = 4, now.Add(-time.Minute)
	must(s.PutFlowCard(ctx, card))
	due, err := s.DueFlowCards(ctx, now)
	if err != nil || len(due) != 1 {
		t.Fatalf("DueFlowCards = %+v, %v", due, err)
	}
	same("vencido", due[0], card)
	if due, _ := s.DueFlowCards(ctx, now.Add(-time.Hour)); len(due) != 0 {
		t.Errorf("ainda não venceu: %+v", due)
	}
	if list, err := s.FlowCards(ctx, "trg-f"); err != nil || len(list) != 2 || list[0].IssueIID != 1 || list[0].TriggerID != "trg-f" {
		t.Fatalf("FlowCards = %+v, %v", list, err)
	}

	if list, err := s.FlowCards(ctx, "trg-f", 2, 9); err != nil || len(list) != 1 || list[0].IssueIID != 2 {
		t.Fatalf("só as issues pedidas: %+v, %v", list, err)
	}

	// No mesmo quadro, fica quem tem tarefa; o que já estava na fila é relido.
	card.NextTry = now.Add(time.Hour)
	must(s.PutFlowCard(ctx, card))
	must(s.SetTriggerFlow(ctx, "trg-f", &flow, []cp.FlowCard{{IssueIID: 2, Seen: "outra", SeenAt: now, NextTry: now}, {IssueIID: 3, Seen: "label:Fila", SeenAt: now, NextTry: now}}))
	list, _ := s.FlowCards(ctx, "trg-f")
	if len(list) != 2 || list[0].Seen != "label:Fazendo" || list[0].Tries != 0 || list[0].Disputes != 0 || !list[0].NextTry.Before(now.Add(time.Hour)) || list[1].IssueIID != 3 {
		t.Fatalf("mesmo quadro: %+v", list)
	}
	if got, _ := s.GetTrigger(ctx, "trg-f"); got.FlowError != "" {
		t.Errorf("salvar limpa o aviso: %q", got.FlowError)
	}
	other := flow
	other.BoardID = "8"
	must(s.SetTriggerFlow(ctx, "trg-f", &other, nil))
	if list, _ := s.FlowCards(ctx, "trg-f"); len(list) != 0 {
		t.Errorf("outro quadro começa do zero: %+v", list)
	}

	must(s.PutFlowCard(ctx, card))
	must(s.DeleteFlowCard(ctx, "trg-f", 2))
	must(s.DeleteFlowCard(ctx, "trg-f", 2))
	_, noCard := s.FlowCard(ctx, "trg-f", 2)
	for what, err := range map[string]error{
		"cartão desconhecido": noCard,
		"cartão sem gatilho":  s.PutFlowCard(ctx, cp.FlowCard{TriggerID: "nenhum", IssueIID: 1}),
		"fluxo sem gatilho":   s.SetTriggerFlow(ctx, "nenhum", &flow, nil),
		"aviso sem gatilho":   s.SetFlowError(ctx, "nenhum", "x"),
	} {
		if !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}

	must(s.PutFlowCard(ctx, card))
	must(s.SetTriggerFlow(ctx, "trg-f", nil, nil))
	if got, _ := s.GetTrigger(ctx, "trg-f"); got.Flow != nil {
		t.Errorf("desligado: %+v", got.Flow)
	}
	card.TriggerID = "trg-g"
	must(s.PutFlowCard(ctx, card))
	must(s.DeleteTrigger(ctx, "trg-g"))
	if list, _ := s.DueFlowCards(ctx, now.Add(24*time.Hour)); len(list) != 0 {
		t.Errorf("os cartões saem com o gatilho: %+v", list)
	}
}

func (f *Faulty) SetTriggerFlow(ctx context.Context, id string, flow *cp.Flow, seen []cp.FlowCard) error {
	return run(f, "SetTriggerFlow", func() error { return f.Store.SetTriggerFlow(ctx, id, flow, seen) })
}

func (f *Faulty) FlowTriggers(ctx context.Context) ([]cp.Trigger, error) {
	return query(f, "FlowTriggers", func() ([]cp.Trigger, error) { return f.Store.FlowTriggers(ctx) })
}

func (f *Faulty) FlowCards(ctx context.Context, triggerID string, issues ...int) ([]cp.FlowCard, error) {
	return query(f, "FlowCards", func() ([]cp.FlowCard, error) { return f.Store.FlowCards(ctx, triggerID, issues...) })
}

func (f *Faulty) FlowCard(ctx context.Context, triggerID string, iid int) (cp.FlowCard, error) {
	return query(f, "FlowCard", func() (cp.FlowCard, error) { return f.Store.FlowCard(ctx, triggerID, iid) })
}

func (f *Faulty) PutFlowCard(ctx context.Context, c cp.FlowCard) error {
	return run(f, "PutFlowCard", func() error { return f.Store.PutFlowCard(ctx, c) })
}

func (f *Faulty) DueFlowCards(ctx context.Context, now time.Time) ([]cp.FlowCard, error) {
	return query(f, "DueFlowCards", func() ([]cp.FlowCard, error) { return f.Store.DueFlowCards(ctx, now) })
}
