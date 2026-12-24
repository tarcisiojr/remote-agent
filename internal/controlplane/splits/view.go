package splits

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// PartView é uma parte como a tela a mostra.
type PartView struct {
	cp.SplitPart
	Past   []string `json:"past,omitempty"` // sempre vazio: é da plataforma
	Branch string   `json:"branch,omitempty"`
	// SandboxState é o da sandbox; vazio, ela não existe mais.
	SandboxState cp.SandboxState `json:"sandboxState,omitempty"`
	Session      string          `json:"session,omitempty"`
	// Alert diz por que o agente dela espera a pessoa.
	Alert *protocol.SessionAlert `json:"alert,omitempty"`
}

// View é uma divisão como a tela a mostra.
type View struct {
	ID             string            `json:"id"`
	TeamID         string            `json:"teamId,omitempty"`
	State          cp.SplitState     `json:"state"`
	Held           bool              `json:"held,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
	Title          string            `json:"title"`
	Goal           string            `json:"goal,omitempty"`
	Parent         string            `json:"parent,omitempty"`
	ByAgent        bool              `json:"byAgent,omitempty"`
	Separate       bool              `json:"separate,omitempty"`
	RepoURL        string            `json:"repoUrl"`
	Base           string            `json:"base,omitempty"`
	Blueprint      string            `json:"blueprint"`
	Size           string            `json:"size,omitempty"`
	Agent          string            `json:"agent,omitempty"`
	PermissionMode string            `json:"permissionMode"`
	Variables      cp.VariableChoice `json:"variables"`
	Parts          []PartView        `json:"parts"`
	// Join é a etapa que junta as partes; ausente, ela ainda não chegou.
	Join *PartView `json:"join,omitempty"`
	// Stopping diz que ainda há sandbox desligando.
	Stopping bool `json:"stopping,omitempty"`
	// LeftOut são os branches prontos que ficaram sem MR porque a sandbox foi apagada: a
	// plataforma não os abre, e a pessoa pode abri-los no servidor de código.
	LeftOut []string `json:"leftOut,omitempty"`
	// Cost é o gasto de todas as partes, com o das tentativas refeitas. Só na divisão aberta.
	Cost *cp.SandboxCost `json:"cost,omitempty"`
}

func (s *Service) view(ctx context.Context, sp cp.Split) (View, error) {
	list, err := s.views(ctx, []cp.Split{sp})
	if err != nil {
		return View{}, err
	}
	out := list[0]
	var used []string
	for _, p := range sp.All() {
		used = append(used, p.Past...)
		if p.SandboxID != "" {
			used = append(used, p.SandboxID)
		}
	}
	cost, err := s.svc.SplitCost(ctx, used)
	if err != nil {
		return View{}, err
	}
	if cost.Cost != nil {
		out.Cost = &cost
	}
	return out, nil
}

func (s *Service) views(ctx context.Context, list []cp.Split) ([]View, error) {
	out := make([]View, 0, len(list))
	if len(list) == 0 {
		return out, nil
	}
	mine, err := s.store.ListSandboxes(ctx, cp.OwnedBy(list[0].OwnerID))
	if err != nil {
		return nil, err
	}
	states := map[string]cp.SandboxState{}
	for _, sb := range mine {
		states[sb.ID] = sb.State
	}
	live, err := s.svc.LiveSandboxes(ctx)
	if err != nil { // a tela mostra o resto
		s.log.WarnContext(ctx, "Relay indisponível ao mostrar as tarefas divididas", "erro", err)
	}
	for _, sp := range list {
		v := View{
			ID: sp.ID, TeamID: sp.TeamID, State: sp.State, Held: sp.Held, CreatedAt: sp.CreatedAt, UpdatedAt: sp.UpdatedAt, Title: sp.Title, Goal: sp.Goal,
			Parent: sp.Parent, ByAgent: sp.ByAgent, Separate: sp.Separate, RepoURL: sp.RepoURL, Base: sp.Base, Blueprint: sp.Blueprint, Size: sp.Size,
			Agent: sp.Agent, PermissionMode: sp.PermissionMode, Variables: sp.Variables, Stopping: !sp.Active() && sp.Open(),
		}
		for _, p := range sp.Parts {
			v.Parts = append(v.Parts, partView(sp, p, states, live))
			if _, exists := states[p.SandboxID]; sp.Separate && p.State == cp.PartDone && p.Commit != "" && p.ChangeURL == "" && !exists {
				v.LeftOut = append(v.LeftOut, p.Ref(sp.ID).Branch())
			}
		}
		if sp.Join.Key != "" {
			v.Join = new(partView(sp, sp.Join, states, live))
		}
		out = append(out, v)
	}
	return out, nil
}

func partView(sp cp.Split, p cp.SplitPart, states map[string]cp.SandboxState, live map[string]cp.LiveSandbox) PartView {
	v := PartView{SplitPart: p, SandboxState: states[p.SandboxID]}
	if sp.State != cp.SplitProposed {
		v.Branch = p.Ref(sp.ID).Branch()
	}
	if !p.Live() {
		return v
	}
	sessions := live[p.SandboxID].Sessions
	if i := slices.IndexFunc(sessions, func(i protocol.SessionInfo) bool { return i.Name == partSession }); i >= 0 {
		v.Session, v.Alert = partSession, sessions[i].Alert
	}
	return v
}
