package controlplane

import (
	"context"
	"slices"
	"time"
)

// pastOnly corrige as datas que vêm da sandbox, onde o agente manda: nada
// aconteceu depois de agora. Uma data no futuro impediria a suspensão, e uma
// longe demais nem caberia no JSON depois de somada a um prazo.
type pastOnly struct {
	LiveSource
	now func() time.Time
	// webEditor é cp.WebEditors.Activity.
	webEditor func(sandboxID string) WebEditorActivity
}

// List devolve o que a fonte vê, com as datas corrigidas.
func (p pastOnly) List(ctx context.Context) ([]LiveSandbox, error) {
	list, err := p.LiveSource.List(ctx)
	if err != nil {
		return nil, err
	}
	now := p.now()
	past := func(at time.Time) time.Time {
		if at.After(now) {
			return now
		}
		return at
	}
	list = slices.Clone(list)
	for i := range list {
		sessions := slices.Clone(list[i].Sessions)
		for j := range sessions {
			s := &sessions[j]
			s.CreatedAt, s.LastActivity = past(s.CreatedAt), past(s.LastActivity)
			if s.Alert != nil {
				alert := *s.Alert
				alert.At = past(alert.At)
				s.Alert = &alert
			}
		}
		list[i].Sessions = sessions
		list[i].WebEditor = p.webEditor(list[i].ID)
		if seen := list[i].EditorSeenAt; seen != nil { // o relógio do Relay é outro
			list[i].EditorSeenAt = new(past(*seen))
		}
	}
	return list, nil
}
