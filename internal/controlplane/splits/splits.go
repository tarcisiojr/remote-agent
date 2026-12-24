// Package splits divide uma tarefa entre agentes paralelos: cada parte tem a sua sandbox e
// o seu branch, e uma etapa final as junta num MR. Ver ADR 0066.
package splits

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/adapter"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Store é o que o pacote guarda e consulta.
type Store interface {
	cp.SplitStore
	GetUser(ctx context.Context, id string) (cp.User, error)
	GetSandbox(ctx context.Context, id string) (cp.Sandbox, error)
	ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error)
}

// Blueprints diz se a pessoa pode usar um blueprint.
type Blueprints interface {
	Choose(ctx context.Context, user cp.User, id, repoURL string) (cp.Blueprint, error)
}

// Deps é do que o serviço precisa.
type Deps struct {
	Store      Store
	Sandboxes  *cp.Service
	Blueprints Blueprints
	Sessions   cp.SessionCommands
	Meter      cp.Meter
	Log        *slog.Logger
	Now        func() time.Time
	// SessionLink é o link da sandbox que vai no MR, se a política o deixar sair.
	SessionLink func(sandboxID string) string
}

// Service cria, acompanha e reúne as tarefas divididas. Ele não lembra de nada: cada rodada
// parte do banco e das sandboxes como estão, e por isso continua de onde outra réplica parou.
type Service struct {
	store      Store
	svc        *cp.Service
	blueprints Blueprints
	sessions   cp.SessionCommands
	meter      cp.Meter
	log        *slog.Logger
	now        func() time.Time
	link       func(sandboxID string) string
	turn       sync.Mutex // uma rodada por vez
	wake       chan struct{}
}

// New cria o serviço.
func New(d Deps) *Service {
	return &Service{store: d.Store, svc: d.Sandboxes, blueprints: d.Blueprints, sessions: d.Sessions, meter: d.Meter, log: d.Log, now: d.Now, link: d.SessionLink, wake: make(chan struct{}, 1)}
}

// PartRequest é uma parte como a pessoa ou o agente a escreve.
type PartRequest struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Request é uma tarefa a dividir. Com SandboxID, ela sai do trabalho de uma sandbox da
// pessoa, e o repositório, a conta, o time, o blueprint e o tamanho são os dela.
type Request struct {
	Title string        `json:"title"`
	Goal  string        `json:"goal,omitempty"`
	Parts []PartRequest `json:"parts"`
	// Separate deixa um MR por parte, em vez de um só com tudo.
	Separate  bool   `json:"separate,omitempty"`
	SandboxID string `json:"sandboxId,omitempty"`
	// Base é o branch de onde as partes saem; vazio, o padrão do repositório.
	Base         string `json:"base,omitempty"`
	RepoURL      string `json:"repoUrl,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
	TeamID       string `json:"teamId,omitempty"`
	Blueprint    string `json:"blueprint,omitempty"`
	Size         string `json:"size,omitempty"`
	// Agent é o agente das partes; vazio, o do blueprint. PermissionMode é o de uma tarefa
	// autônoma.
	Agent          string `json:"agent,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	// Variables são as da pessoa que as partes recebem; ausente, nenhuma.
	Variables *cp.VariableChoice `json:"variables,omitempty"`
}

// write põe na divisão o que se escreve dela. Sem Base, vale o padrão do repositório: quem
// tem outro valor a propor o põe no pedido antes.
func (r Request) write(d *cp.SplitData) error {
	d.Title, d.Goal, d.Separate, d.Base = r.Title, r.Goal, r.Separate, r.Base
	d.Parts = make([]cp.SplitPart, len(r.Parts))
	for i, p := range r.Parts {
		d.Parts[i] = cp.SplitPart{Title: p.Title, Text: p.Text}
	}
	d.Agent, d.PermissionMode = r.Agent, cmp.Or(r.PermissionMode, d.PermissionMode, adapter.ModeAutonomous)
	if !adapter.ValidPermissionMode(d.PermissionMode) {
		return fmt.Errorf("%w: modo de permissão inválido", cp.ErrInvalidInput)
	}
	choice := cp.VariableChoice{}
	if r.Variables != nil {
		choice = *r.Variables
	}
	var err error
	if d.Variables, err = choice.Clean(); err != nil {
		return err
	}
	return d.Clean()
}

// from faz a divisão sair do trabalho da sandbox.
func from(sb cp.Sandbox) (cp.Split, error) {
	if _, part := sb.Part(); part {
		return cp.Split{}, fmt.Errorf("%w: uma parte de uma tarefa dividida não se divide de novo", cp.ErrForbidden)
	}
	if sb.Locked() {
		return cp.Split{}, cp.ErrNotFound
	}
	if sb.RepoURL == "" {
		return cp.Split{}, fmt.Errorf("%w: esta sandbox não tem repositório, e as partes se juntam pelos branches dele", cp.ErrConflict)
	}
	return cp.Split{ID: cp.NewSplitID(), OwnerID: sb.OwnerID, TeamID: sb.TeamID, SplitData: cp.SplitData{
		Parent: sb.ID, RepoURL: sb.RepoURL, Base: sb.Branch, ConnectionID: sb.ConnectionID, Blueprint: sb.Blueprint, Size: sb.Size, Ceiling: cp.CeilingOf(sb),
	}}, nil
}

// Create divide uma tarefa que a própria pessoa escreveu, e começa.
func (s *Service) Create(ctx context.Context, user cp.User, req Request) (View, error) {
	sp := cp.Split{ID: cp.NewSplitID(), OwnerID: user.ID, TeamID: req.TeamID, SplitData: cp.SplitData{
		RepoURL: req.RepoURL, ConnectionID: req.ConnectionID, Blueprint: cmp.Or(req.Blueprint, cp.AutoBlueprint), Size: req.Size,
	}}
	if err := cp.Authorize(user, cp.EditSplit, sp.Resource()); err != nil {
		return View{}, err
	}
	if req.SandboxID != "" {
		sb, err := s.svc.Get(ctx, user, cp.OpenSandbox, req.SandboxID)
		if err != nil {
			return View{}, err
		}
		if sp, err = from(sb); err != nil {
			return View{}, err
		}
		req.Base = cmp.Or(req.Base, sp.Base)
	}
	if err := req.write(&sp.SplitData); err != nil {
		return View{}, err
	}
	return s.start(ctx, user, sp)
}

// Confirm começa a divisão que um agente propôs, exatamente como a pessoa a deixou: o branch
// vazio é o padrão do repositório, e não o da proposta. O repositório, a
// conta, o time, o blueprint e o tamanho são os da sandbox de origem, e não os do pedido.
func (s *Service) Confirm(ctx context.Context, user cp.User, id string, req Request) (View, error) {
	sp, err := s.get(ctx, user, cp.EditSplit, id)
	if err != nil {
		return View{}, err
	}
	if sp.State != cp.SplitProposed {
		return View{}, fmt.Errorf("%w: esta divisão já foi confirmada ou cancelada", cp.ErrConflict)
	}
	if err := req.write(&sp.SplitData); err != nil {
		return View{}, err
	}
	return s.start(ctx, user, sp)
}

// start confere tudo o que a pessoa pode agora e deixa a divisão andar. Cada parte é
// conferida de novo ao nascer.
func (s *Service) start(ctx context.Context, user cp.User, sp cp.Split) (View, error) {
	if err := s.check(ctx, user, &sp); err != nil {
		return View{}, err
	}
	if err := s.checkHistory(ctx, sp); err != nil {
		return View{}, err
	}
	if err := s.svc.SplitFits(ctx, sp.OwnerID, len(sp.Parts), sp.Separate); err != nil {
		return View{}, err
	}
	sp.State = cp.SplitRunning
	version, err := s.store.PutSplit(ctx, sp)
	if err != nil {
		return View{}, err
	}
	sp.Version = version
	how := "da pessoa"
	if sp.ByAgent {
		how = "proposta por um agente"
	}
	s.svc.Audit(ctx, user, "split.start", sp.ID, fmt.Sprintf("%d partes, %s, origem=%s, variáveis: %s", len(sp.Parts), how, cmp.Or(sp.Parent, "nenhuma"), sp.Variables.Summary()))
	s.Kick()
	return s.view(ctx, sp)
}

// check confere a divisão com as regras, a conta e o repositório de agora.
func (s *Service) check(ctx context.Context, user cp.User, sp *cp.Split) error {
	if err := cp.CheckUse(user, sp.TeamID); err != nil {
		return err
	}
	if sp.RepoURL == "" {
		return fmt.Errorf("%w: escolha o repositório: as partes se juntam pelos branches dele", cp.ErrInvalidInput)
	}
	if err := cp.ValidateRepoURL(sp.RepoURL); err != nil {
		return err
	}
	if err := checkBase(sp.Base); err != nil {
		return err
	}
	policy, err := s.svc.PolicyFor(ctx, sp.TeamID)
	if err != nil {
		return err
	}
	if err := policy.Split.Check(len(sp.Parts)); err != nil {
		return err
	}
	if err := policy.CheckSize(sp.Size); err != nil {
		return err
	}
	bp, err := s.blueprints.Choose(ctx, user, sp.Blueprint, sp.RepoURL)
	if err != nil {
		return err
	}
	sp.Blueprint = bp.ID // todas as partes no mesmo, também se o do repositório mudar no meio
	if err := policy.Sandbox.CheckBlueprint(bp); err != nil {
		return err
	}
	if err := s.svc.CheckTaskAgent(ctx, sp.Agent); err != nil {
		return err
	}
	if err := s.svc.CheckTaskVariables(ctx, user, cp.Trigger{OwnerID: sp.OwnerID, TeamID: sp.TeamID}, sp.Variables); err != nil {
		return err
	}
	conn, err := cp.BindConnection(ctx, s.svc.Accounts(), cp.RepoUse{OwnerID: sp.OwnerID, TeamID: sp.TeamID, ConnectionID: sp.ConnectionID, RepoURL: sp.RepoURL, New: sp.Parent == "", Unattended: true})
	if err != nil {
		return err
	}
	if conn.ID == "" {
		return fmt.Errorf("%w: conecte uma conta de código deste repositório: as partes precisam publicar os branches", cp.ErrInvalidInput)
	}
	sp.ConnectionID = conn.ID
	return nil
}

// checkHistory recusa o repositório sem commits: cada parte criaria um histórico próprio, e
// eles não se juntam. Sem o branch padrão, também não há de onde partir nem para onde ir.
func (s *Service) checkHistory(ctx context.Context, sp cp.Split) error {
	name, err := s.svc.RepoDefaultBranch(ctx, cp.Sandbox{OwnerID: sp.OwnerID, TeamID: sp.TeamID, ConnectionID: sp.ConnectionID, RepoURL: sp.RepoURL})
	switch {
	case err == nil && name == "":
		return fmt.Errorf("%w: o repositório ainda está vazio; envie um primeiro commit antes de dividir a tarefa", cp.ErrInvalidInput)
	case err != nil && sp.Base == "":
		return err
	}
	return nil
}

// Room diz se uma divisão de tantas partes cabe agora nas sandboxes da pessoa.
func (s *Service) Room(ctx context.Context, user cp.User, parts int, separate bool) (cp.SplitRoom, error) {
	if parts < 0 || parts > cp.MaxSplitParts {
		return cp.SplitRoom{}, fmt.Errorf("%w: número de partes inválido", cp.ErrInvalidInput)
	}
	return s.svc.SplitRoom(ctx, user.ID, parts, separate)
}

// checkBase confere o branch de onde as partes saem. O de outra parte não serve: elas não o
// enxergariam.
func checkBase(name string) error {
	if strings.HasPrefix(name, cp.SplitBranches) {
		return fmt.Errorf("%w: escolha outro branch de base: %s é de uma parte de outra tarefa dividida", cp.ErrInvalidInput, name)
	}
	return cp.CheckBranch(name)
}

func (s *Service) get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Split, error) {
	sp, err := s.store.GetSplit(ctx, id)
	if err != nil {
		return cp.Split{}, err
	}
	return sp, cp.Authorize(user, action, sp.Resource())
}

// change muda a divisão da pessoa e acorda a rotina.
func (s *Service) change(ctx context.Context, user cp.User, action cp.Action, id string, fn func(*cp.Split) error) (cp.Split, error) {
	if _, err := s.get(ctx, user, action, id); err != nil {
		return cp.Split{}, err
	}
	sp, err := cp.ChangeSplit(ctx, s.store, id, fn)
	if err == nil {
		s.Kick()
	}
	return sp, err
}

// Cancel para a divisão. O estado muda antes de tudo: a parte que está nascendo agora ou
// já gravou a sandbox dela, e a rotina a desliga, ou perde a vez e não nasce. O trabalho das
// sandboxes fica no disco delas.
func (s *Service) Cancel(ctx context.Context, user cp.User, id string) error {
	_, err := s.change(ctx, user, cp.EndSplit, id, func(sp *cp.Split) error {
		if !sp.Active() && sp.State != cp.SplitProposed {
			return fmt.Errorf("%w: esta tarefa já terminou", cp.ErrConflict)
		}
		sp.State, sp.Held = cp.SplitCanceled, false
		now := s.now().UTC()
		for _, p := range sp.All() {
			if p.Key != "" && !p.State.Ended() {
				p.End(cp.PartCanceled, "", now)
			}
		}
		return nil
	})
	if err == nil {
		s.svc.Audit(ctx, user, "split.cancel", id, "")
	}
	return err
}

// Delete apaga o registro de uma divisão que terminou. As sandboxes ficam.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	sp, err := s.get(ctx, user, cp.EndSplit, id)
	if err != nil {
		return err
	}
	if sp.Active() || sp.Open() {
		return fmt.Errorf("%w: cancele a tarefa e espere as partes pararem", cp.ErrConflict)
	}
	if err := s.store.DeleteSplit(ctx, id); err != nil {
		return err
	}
	s.svc.Audit(ctx, user, "split.delete", id, "")
	return nil
}

// Continue deixa andar a divisão que voltou de um backup.
func (s *Service) Continue(ctx context.Context, user cp.User, id string) error {
	_, err := s.change(ctx, user, cp.EditSplit, id, func(sp *cp.Split) error {
		if !sp.Held {
			return fmt.Errorf("%w: esta tarefa não está parada", cp.ErrConflict)
		}
		sp.Held = false
		return nil
	})
	if err == nil {
		s.svc.Audit(ctx, user, "split.continue", id, "")
	}
	return err
}

// movable acha a parte de uma divisão que anda.
func movable(sp *cp.Split, key string) (*cp.SplitPart, error) {
	switch p, err := sp.Find(key); {
	case err != nil:
		return nil, err
	case sp.Held:
		return nil, fmt.Errorf("%w: esta tarefa voltou de um backup; confirme-a antes", cp.ErrConflict)
	case !sp.Active():
		return nil, fmt.Errorf("%w: esta tarefa não está em andamento", cp.ErrConflict)
	default:
		return p, nil
	}
}

// part muda uma parte de uma divisão que anda.
func (s *Service) part(ctx context.Context, user cp.User, id, key, action string, fn func(*cp.Split, *cp.SplitPart) error) (cp.Split, error) {
	sp, err := s.change(ctx, user, cp.EditSplit, id, func(sp *cp.Split) error {
		p, err := movable(sp, key)
		if err != nil {
			return err
		}
		return fn(sp, p)
	})
	if err == nil {
		s.svc.Audit(ctx, user, action, id, "parte="+key)
	}
	return sp, err
}

// Retry refaz só uma parte, do começo: a sandbox da tentativa anterior é apagada, e a nova
// publica em outro branch.
func (s *Service) Retry(ctx context.Context, user cp.User, id, key string) error {
	again := func(sp *cp.Split, p *cp.SplitPart) error {
		if p.State == cp.PartWaiting {
			return fmt.Errorf("%w: esta parte ainda não começou", cp.ErrConflict)
		}
		if sp.State == cp.SplitJoining && key != cp.JoinKey {
			return fmt.Errorf("%w: a etapa final já está juntando as partes", cp.ErrConflict)
		}
		return p.Again()
	}
	sp, err := s.get(ctx, user, cp.EditSplit, id)
	if err != nil {
		return err
	}
	p, err := movable(&sp, key)
	if err != nil {
		return err
	}
	old := p.SandboxID
	if err := again(&sp, p); err != nil {
		return err
	}
	// Antes de tudo: uma sandbox que ninguém mais acompanha seguraria a vaga dela. Se a
	// mudança se perder agora, a parte falha por falta da sandbox, e a pessoa tenta de novo.
	if old != "" {
		if err := s.svc.Delete(ctx, user, old); err != nil && !errors.Is(err, cp.ErrNotFound) {
			return err
		}
	}
	_, err = s.part(ctx, user, id, key, "split.part_retry", func(sp *cp.Split, p *cp.SplitPart) error {
		if p.SandboxID != old {
			return cp.ErrSplitChanged
		}
		return again(sp, p)
	})
	return err
}

// Skip dispensa uma parte: as outras seguem sem ela.
func (s *Service) Skip(ctx context.Context, user cp.User, id, key string) error {
	_, err := s.part(ctx, user, id, key, "split.part_skip", func(sp *cp.Split, p *cp.SplitPart) error {
		if key == cp.JoinKey || sp.State == cp.SplitJoining || p.State == cp.PartSkipped {
			return fmt.Errorf("%w: esta parte não pode mais ser dispensada", cp.ErrConflict)
		}
		p.End(cp.PartSkipped, "", s.now().UTC())
		return nil
	})
	return err
}

// Finish é a pessoa dando por concluída uma parte cujo agente não avisou, ou que falhou e ela
// terminou à mão. Serve a qualquer agente, também ao que não usa as ferramentas da plataforma.
func (s *Service) Finish(ctx context.Context, user cp.User, id, key string) error {
	sp, err := s.get(ctx, user, cp.EditSplit, id)
	if err != nil {
		return err
	}
	p, err := movable(&sp, key)
	if err != nil {
		return err
	}
	if p.State != cp.PartRunning && p.State != cp.PartFailed || p.SandboxID == "" {
		return fmt.Errorf("%w: só uma parte com sandbox, em andamento ou que falhou, pode ser concluída", cp.ErrConflict)
	}
	ref := p.Ref(id)
	commit, err := s.sent(ctx, user, sp, p.SandboxID, ref)
	if err != nil {
		return err
	}
	_, err = s.part(ctx, user, id, key, "split.part_finish", func(_ *cp.Split, p *cp.SplitPart) error {
		if p.State == cp.PartFailed && p.Attempt == ref.Attempt {
			p.State = cp.PartRunning // terminada à mão
		}
		return s.finish(p, ref, "A pessoa deu esta parte por concluída.", commit)
	})
	return err
}

// KeepSeparate troca o MR único por um por parte: a etapa final não roda, e a plataforma
// abre os que faltam das partes prontas, a pedido da pessoa.
func (s *Service) KeepSeparate(ctx context.Context, user cp.User, id string) (View, error) {
	sp, err := s.change(ctx, user, cp.EditSplit, id, func(sp *cp.Split) error {
		switch {
		case sp.Separate && !sp.Held && sp.State != cp.SplitCanceled && sp.State != cp.SplitProposed:
			return nil // de novo, só para abrir os que faltaram
		case !sp.Active() || sp.Held:
			return fmt.Errorf("%w: esta tarefa não está em andamento", cp.ErrConflict)
		case sp.Join.ChangeURL != "":
			return fmt.Errorf("%w: a etapa final já abriu o MR com tudo", cp.ErrConflict)
		}
		sp.Separate = true
		if sp.State == cp.SplitJoining {
			sp.State = cp.SplitDone
			if !sp.Join.State.Ended() {
				sp.Join.End(cp.PartCanceled, "", s.now().UTC())
			}
		}
		return nil
	})
	if err != nil {
		return View{}, err
	}
	s.svc.Audit(ctx, user, "split.separate", id, "")
	if err := s.openChanges(ctx, user, sp); err != nil {
		return View{}, err
	}
	return s.View(ctx, user, id)
}

// openChanges abre o MR das partes prontas que não têm um. Repetir não abre outro. A parte
// cuja sandbox foi apagada fica de fora, e View.LeftOut a mostra.
func (s *Service) openChanges(ctx context.Context, user cp.User, sp cp.Split) error {
	target := sp.Base
	for _, p := range sp.Parts {
		if p.State != cp.PartDone || p.Commit == "" || p.ChangeURL != "" {
			continue
		}
		sb, err := s.svc.Get(ctx, user, cp.OpenSandbox, p.SandboxID)
		if errors.Is(err, cp.ErrNotFound) {
			continue
		}
		ref := p.Ref(sp.ID)
		known := false
		if err == nil {
			known, err = s.knownChange(ctx, sb, ref)
		}
		if known {
			continue
		}
		if err == nil && target == "" {
			target, err = s.svc.RepoDefaultBranch(ctx, sb)
		}
		if err == nil {
			err = s.svc.OpenPartMergeRequest(ctx, user, sb, cp.AgentMergeRequest{
				MergeRequest: scm.MergeRequest{SourceBranch: ref.Branch(), TargetBranch: target, Title: p.Title, Description: p.Summary},
				Session:      partSession, Link: s.sessionLink(sb.ID),
			})
		}
		if err != nil {
			return fmt.Errorf("abrindo o MR de %q: %w", p.Title, err)
		}
	}
	return nil
}

func (s *Service) sessionLink(sandboxID string) string {
	if s.link == nil {
		return ""
	}
	return s.link(sandboxID)
}

// knownChange procura o MR que já saiu do branch da parte e o guarda: se a gravação do
// endereço falhou, abrir de novo seria recusado.
func (s *Service) knownChange(ctx context.Context, sb cp.Sandbox, ref cp.PartRef) (bool, error) {
	address, err := s.svc.PartChange(ctx, sb, ref)
	if err != nil || address == "" {
		return false, err
	}
	_, err = cp.ChangeSplit(ctx, s.store, ref.Split, func(sp *cp.Split) error {
		p, err := sp.Find(ref.Key)
		if err == nil && p.Attempt == ref.Attempt {
			p.ChangeURL = address
		}
		return err
	})
	return err == nil, err
}

// List traz as divisões da pessoa.
func (s *Service) List(ctx context.Context, user cp.User) ([]View, error) {
	list, err := s.store.ListSplits(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(sp cp.Split) bool { return !cp.Can(user, cp.ViewSplit, sp.Resource()) })
	return s.views(ctx, list)
}

// View mostra uma divisão à pessoa.
func (s *Service) View(ctx context.Context, user cp.User, id string) (View, error) {
	sp, err := s.get(ctx, user, cp.ViewSplit, id)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, sp)
}
