package sharing

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida de conduzir: o dono dá a quem acompanha o controle da sessão, por
// pouco tempo e a uma pessoa por vez. O controle depende do convite, mas acaba antes
// dele: a pessoa volta a só ver.

// Motivos de o controle acabar com o convite ainda em vigor.
const (
	ControlTaken    Reason = "O dono retomou o controle."
	ControlReturned Reason = "Você devolveu o controle."
	ControlExpired  Reason = "O prazo do controle acabou."
	ControlOff      Reason = "Você não está no controle desta sessão."
	ControlMoved    Reason = "Você assumiu o controle em outra janela."
	ControlOutdated Reason = "Esta sandbox é de antes deste recurso: nela, só dá para acompanhar."
	OwnerLeft       Reason = "O dono fechou a sessão, e sem ele ninguém a conduz."
	OwnerIdle       Reason = "O dono ficou um tempo sem usar a plataforma, e sem ele ninguém conduz a sessão."
	restarted       Reason = "A plataforma reiniciou."
)

// controlCodes são esses motivos na auditoria.
var controlCodes = map[Reason]string{
	ControlTaken: "retomado", ControlReturned: "devolvido", ControlExpired: "prazo do controle", ControlOff: "acesso ou política",
	ControlMoved: "outra janela", ControlOutdated: "sandbox antiga", OwnerLeft: "o dono saiu", OwnerIdle: "dono ausente", restarted: "reinício",
}

// OnlyControl diz que o motivo encerra o controle, e não o convite.
func (r Reason) OnlyControl() bool { return controlCodes[r] != "" }

// Códigos de Refusal do controle.
const (
	DriveNotAllowed = "drive_not_allowed"
	DriveTaken      = "drive_taken"
	OwnerAway       = "owner_away"
	GuestAway       = "guest_away"
	SandboxOutdated = "sandbox_outdated"
	// PlatformUpdating é o Relay de uma versão anterior: numa atualização, ele sobe depois.
	PlatformUpdating = "platform_updating"
)

// Updating é o que se diz a quem dá ou assume o controle nesse intervalo. Nada acaba por isso.
const Updating = "a plataforma está sendo atualizada; tente em alguns minutos"

// Control é o controle em vigor, como o dono o vê.
type Control struct {
	ExpiresAt time.Time `json:"expiresAt"`
	// Connected diz se a pessoa já assumiu o controle. Uma queda da conexão dela não muda
	// isso: ela volta sozinha.
	Connected bool `json:"connected"`
	// IdleIn é em quantos segundos ele acaba se o dono não usar a plataforma. Só vem na
	// lista de convites.
	IdleIn *int64 `json:"idleIn,omitempty"`
}

// ControlRequest é por quanto tempo o dono dá o controle, a contar de agora.
type ControlRequest struct {
	Seconds int64 `json:"seconds"`
}

// Drive é uma conexão de quem conduz: a de quem acompanha, que também digita. O contexto
// dela acaba com o controle.
type Drive struct {
	*Watch
	s     *Service
	id    string
	owner cp.User
	timer *time.Timer
	given time.Time
	idle  *time.Timer // confere o dono quando ele passaria a ausente

	mu    sync.Mutex // pede-se por tecla: quem corta espera a que está passando
	until time.Time
	// present é até quando o dono é dado como presente. Depois disso, nenhuma tecla passa
	// sem conferir de novo.
	present time.Time
	typed   bool
}

// confirmWait é quanto uma tecla espera por essa conferência.
const confirmWait = 2 * time.Second

// ID é o do controle.
func (d *Drive) ID() string { return d.id }

// Type passa a entrada adiante, com send, se a pessoa ainda está no controle. Depois que
// o controle é cortado, nenhuma passa. A primeira fica registrada antes de ir. O que parece
// resposta do terminal não é registrado, e por isso também não segue: quem escreve o
// próprio cliente digitaria por ali.
func (d *Drive) Type(data []byte, send func(context.Context) error) error {
	for {
		err := d.pass(data, send)
		if err != errOwnerDue {
			return err
		}
		// Fora da trava das teclas: quem corta não espera pelo banco.
		if err := d.confirmOwner(); err != nil {
			return err
		}
	}
}

// errOwnerDue diz que passou a hora de conferir o dono, e a tecla não foi.
var errOwnerDue = errors.New("falta conferir o dono")

func (d *Drive) pass(data []byte, send func(context.Context) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Err() != nil {
		return context.Cause(d)
	}
	if !d.s.now().Before(d.until) {
		d.cancel(ControlExpired)
		return ControlExpired
	}
	if !d.s.now().Before(d.present) {
		return errOwnerDue
	}
	if len(data) == 0 || protocol.AutomaticInput(data) {
		return nil
	}
	if !d.typed {
		if err := d.s.store.MarkDriveTyped(d, d.id, d.s.now().UTC()); err != nil {
			why := Unavailable // sem o registro, os commits não diriam quem conduziu
			if errors.Is(err, cp.ErrNotFound) {
				why = ControlOff
			}
			d.cancel(why)
			return why
		}
		d.typed = true
	}
	return send(d)
}

// cut acaba com a conexão e espera a tecla que estava passando.
func (d *Drive) cut(why Reason) {
	d.cancel(why)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.until = time.Time{}
}

func (d *Drive) extend(until, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Err() == nil {
		d.until = until
		d.timer.Reset(until.Sub(now))
	}
}

// awaitOwner diz até quando o dono é dado como presente e marca a próxima conferência.
func (d *Drive) awaitOwner(present, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Err() == nil {
		d.present = present
		d.idle.Reset(present.Sub(now))
	}
}

// confirmOwner confere se o dono continua presente e, se não continua, corta. Sem resposta
// a tempo também corta: a conexão, e não o controle, que a pessoa reabre quando der para
// conferir.
func (d *Drive) confirmOwner() error {
	ctx, done := context.WithTimeout(d, confirmWait)
	defer done()
	present, err := d.s.stillPresent(ctx, d)
	switch now := d.s.now(); {
	case err != nil:
		d.cancel(Unavailable)
	case !now.Before(present):
		d.s.over(d, cp.Platform, cp.DriveFilter{ID: d.id}, OwnerIdle)
	default:
		d.awaitOwner(present, now)
	}
	return context.Cause(d)
}

// Started registra que a pessoa assumiu o controle: chame quando a tela aparecer.
func (d *Drive) Started() {
	if d.s.driving.start(d.id) {
		d.s.audit.Audit(context.WithoutCancel(d), d.person, "session.control_start", d.SandboxID, "sessão="+d.Session+" dono="+d.owner.Email)
	}
}

// Ended encerra o controle pelo que o Relay viu: o dono digitou ou saiu.
func (d *Drive) Ended(why Reason) {
	actor := cp.Platform
	if why == ControlTaken {
		actor = d.owner
	}
	d.s.over(d, actor, cp.DriveFilter{ID: d.id}, why)
}

// Close fecha a conexão. O controle continua: quem recarrega a página pode voltar.
func (d *Drive) Close() {
	d.s.driving.remove(d)
	d.Watch.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.timer.Stop()
	d.idle.Stop()
}

// driving são as conexões de quem conduz, por controle.
type driving struct {
	mu   sync.Mutex
	open map[string]*Drive
	// started são os que já foram assumidos, para registrar uma vez só.
	started map[string]bool
	// ended são os que acabaram e o banco ainda não sabe: não abrem de novo.
	ended map[string]Reason
	// seen é o uso de cada login do dono, lido com a sessão aberta: fechá-la não o desfaz.
	seen map[string]map[string]time.Time
}

// used guarda o uso dos logins que estão com a sessão aberta e devolve o mais novo, contando
// os que já a fecharam.
func (g *driving) used(id string, open map[string]time.Time) (last time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seen == nil {
		g.seen = map[string]map[string]time.Time{}
	}
	if g.seen[id] == nil {
		g.seen[id] = map[string]time.Time{}
	}
	maps.Copy(g.seen[id], open)
	for _, at := range g.seen[id] {
		if at.After(last) {
			last = at
		}
	}
	return last
}

// put troca a conexão do controle e devolve a anterior.
func (g *driving) put(d *Drive) (old *Drive) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open == nil {
		g.open = map[string]*Drive{}
	}
	old = g.open[d.id]
	g.open[d.id] = d
	return old
}

func (g *driving) remove(d *Drive) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open[d.id] == d {
		delete(g.open, d.id)
	}
}

// ids são os controles com conexão aberta.
func (g *driving) ids() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Collect(maps.Keys(g.open))
}

// taken diz se a pessoa já assumiu o controle.
func (g *driving) taken(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.started[id] || g.open[id] != nil
}

func (g *driving) get(id string) *Drive {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.open[id]
}

// start diz se é a primeira vez.
func (g *driving) start(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.started[id] {
		return false
	}
	if g.started == nil {
		g.started = map[string]bool{}
	}
	g.started[id] = true
	return true
}

// cut derruba as conexões que o filtro escolhe, e anota que o controle acabou.
func (g *driving) cut(f cp.DriveFilter, why Reason) {
	g.mu.Lock()
	var cut []*Drive
	for id, d := range g.open {
		if (f.ID == "" || f.ID == id) && (f.SandboxID == "" || f.SandboxID == d.SandboxID) && (f.ShareID == "" || f.ShareID == d.Received.ID) {
			cut = append(cut, d)
			if g.ended == nil {
				g.ended = map[string]Reason{}
			}
			g.ended[id] = why
		}
	}
	g.mu.Unlock()
	for _, d := range cut {
		d.cut(why)
	}
}

func (g *driving) why(id string) (Reason, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	why, ok := g.ended[id]
	return why, ok
}

func (g *driving) forget(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.started, id)
	delete(g.ended, id)
	delete(g.seen, id)
}

// endDrives encerra os controles que o filtro escolhe: corta quem está digitando e só
// então grava, para o banco não atrasar o corte. Depois corta de novo: quem reconectou
// entre os dois ainda leu o controle em vigor. Mais tarde que isso, OpenDrive lê o fim.
func (s *Service) endDrives(ctx context.Context, actor cp.User, f cp.DriveFilter, why Reason) error {
	s.driving.cut(f, why)
	now := s.now().UTC()
	gone, err := s.store.EndSessionDrives(ctx, f, now, why.code())
	if err != nil {
		return err
	}
	for _, d := range gone {
		s.driving.cut(cp.DriveFilter{ID: d.ID}, why)
		s.driving.forget(d.ID)
		typed := "não"
		if d.TypedAt != nil {
			typed = "sim"
		}
		s.audit.Audit(ctx, actor, "session.control_end", d.SandboxID, fmt.Sprintf("sessão=%s com=%s motivo=%s duração=%s digitou=%s",
			d.Session, s.person(ctx, d.UserID).Email, why.code(), now.Sub(d.CreatedAt).Round(time.Second), typed))
	}
	return nil
}

// over é o endDrives de quem não tem a quem devolver o erro. O corte já valeu, e a
// conferência seguinte grava o fim.
func (s *Service) over(ctx context.Context, actor cp.User, f cp.DriveFilter, why Reason) {
	ctx, done := s.settle(ctx)
	defer done()
	if err := s.endDrives(ctx, actor, f, why); err != nil {
		s.log.WarnContext(ctx, "o fim do controle de uma sessão ainda não foi gravado", "motivo", why.code(), "erro", err)
	}
}

// Reconcile encerra os controles que um reinício interrompeu: ele derrubou a tela do
// dono. Chame antes de começar a atender.
func (s *Service) Reconcile(ctx context.Context) error {
	return s.endDrives(ctx, cp.Platform, cp.DriveFilter{}, restarted)
}

// GiveControl dá o controle da sessão a quem a acompanha por este convite, ou troca o
// prazo de quem já o tem.
func (s *Service) GiveControl(ctx context.Context, user cp.User, sandboxID, shareID string, req ControlRequest) (Control, error) {
	look := s.look()
	sb, policy, err := s.owned(ctx, look, user, cp.LendSession, sandboxID)
	if err != nil {
		return Control{}, err
	}
	got, err := s.lendable(ctx, look, sb, shareID)
	if err != nil {
		return Control{}, err
	}
	switch {
	case !policy.Drive.Value:
		return Control{}, &Refusal{DriveNotAllowed, "a organização ou o time não deixa dar o controle de uma sessão"}
	case !got.drives:
		return Control{}, &Refusal{DriveNotAllowed, "só quem divide um time com você pode conduzir a sua sessão"}
	case req.Seconds < cp.MinDriveSeconds || req.Seconds > policy.DriveSeconds.Value:
		return Control{}, fmt.Errorf("%w: o controle vale de 5 minutos a %s", cp.ErrInvalidInput, time.Duration(policy.DriveSeconds.Value)*time.Second)
	case !got.confirmed:
		return Control{}, refuse(SessionUnconfirmed)
	case got.updating:
		return Control{}, &Refusal{PlatformUpdating, Updating}
	case got.outdated:
		return Control{}, &Refusal{SandboxOutdated, "esta sandbox é de antes deste recurso; crie outra para dar o controle"}
	case !got.ownerHere:
		return Control{}, &Refusal{OwnerAway, "abra a sessão antes: o controle só vale com você nela"}
	case !s.watching.has(shareID):
		return Control{}, &Refusal{GuestAway, got.guest.Name + " precisa estar acompanhando a sessão agora"}
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	until := now.Add(time.Duration(req.Seconds) * time.Second)
	if got.until.Before(until) {
		until = got.until
	}
	renewed, err := s.settleOthers(ctx, look, sb.ID, got, now)
	if err != nil {
		return Control{}, err
	}
	d, err := s.store.PutSessionDrive(ctx, cp.SessionDrive{ID: ids.New("drv"), SandboxID: sb.ID, Session: got.share.Session, ShareID: shareID, UserID: got.guest.ID, CreatedAt: now, ExpiresAt: until})
	if errors.Is(err, cp.ErrConflict) { // outro convite chegou antes
		return Control{}, &Refusal{DriveTaken, "outra pessoa já está no controle desta sandbox; retome antes"}
	}
	if err != nil {
		return Control{}, err
	}
	detail := fmt.Sprintf("sessão=%s com=%s até=%s", d.Session, got.guest.Email, until.Format(time.RFC3339))
	if renewed {
		detail += " renovado"
	}
	s.audit.Audit(ctx, user, "session.control_give", sb.ID, detail)
	if open := s.driving.get(d.ID); open != nil {
		open.extend(until, s.now())
	}
	return Control{ExpiresAt: until, Connected: s.driving.taken(d.ID)}, nil
}

// lendable é o convite em vigor da sandbox com este id.
func (s *Service) lendable(ctx context.Context, look *lookup, sb cp.Sandbox, shareID string) (access, error) {
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{ID: shareID, SandboxID: sb.ID})
	if err != nil {
		return access{}, err
	}
	if shareID == "" || len(shares) != 1 {
		return access{}, cp.ErrNotFound
	}
	got, err := s.check(ctx, look, shares[0])
	if _, refused := errors.AsType[Reason](err); refused {
		return access{}, cp.ErrNotFound
	}
	return got, err
}

// settleOthers encerra o controle que já não vale e ainda ocupa a sandbox, e recusa se
// outra pessoa está nele. renewed diz que ele já é do convite got.
func (s *Service) settleOthers(ctx context.Context, look *lookup, sandboxID string, got access, now time.Time) (renewed bool, err error) {
	drives, err := s.store.SessionDrives(ctx, cp.DriveFilter{SandboxID: sandboxID})
	if err != nil {
		return false, err
	}
	for _, d := range drives {
		why, ended := s.driving.why(d.ID)
		switch {
		case ended:
		case !now.Before(d.ExpiresAt):
			why = ControlExpired
		case d.ShareID == got.share.ID && got.driveEnd.Control == d.ID:
			why = relayReason(got.driveEnd)
		case d.ShareID == got.share.ID:
			renewed = true
			continue
		default:
			other, err := look.user(ctx, d.UserID)
			if err != nil {
				return false, err
			}
			return false, &Refusal{DriveTaken, fmt.Sprintf("%s já está no controle, na sessão %s; retome antes", other.Name, d.Session)}
		}
		if err := s.endDrives(ctx, cp.Platform, cp.DriveFilter{ID: d.ID}, why); err != nil {
			return false, err
		}
	}
	return renewed, nil
}

// TakeControl retoma o controle dado por este convite, a pedido do dono. Repetir não é
// um erro: ele pode ter acabado enquanto o dono clicava.
func (s *Service) TakeControl(ctx context.Context, user cp.User, sandboxID, shareID string) error {
	ctx, done := s.settle(ctx)
	defer done()
	sb, err := s.look().sandbox(ctx, sandboxID)
	if err == nil {
		err = cp.Authorize(user, cp.LendSession, sb.Resource())
	}
	if err != nil {
		return err
	}
	return s.endDrives(ctx, user, cp.DriveFilter{SandboxID: sb.ID, ShareID: shareID}, ControlTaken)
}

// ReturnControl devolve o controle, a pedido de quem conduz.
func (s *Service) ReturnControl(ctx context.Context, user cp.User, shareID string) error {
	if _, err := s.invited(ctx, user, shareID); err != nil {
		return err
	}
	ctx, done := s.settle(ctx)
	defer done()
	return s.endDrives(ctx, user, cp.DriveFilter{ShareID: shareID}, ControlReturned)
}

// OpenDrive começa a conduzir a sessão: é o Open de quem tem o controle dela.
func (s *Service) OpenDrive(ctx context.Context, user cp.User, shareID string, signedIn func(context.Context) error) (*Drive, error) {
	got, row, present, err := s.driver(ctx, user, shareID)
	if err != nil {
		return nil, err
	}
	w, err := s.Open(ctx, user, shareID, signedIn)
	if err != nil {
		return nil, err
	}
	d := &Drive{Watch: w, s: s, id: row.ID, owner: got.owner, given: row.CreatedAt, until: row.ExpiresAt, present: present, typed: row.TypedAt != nil}
	d.timer = time.AfterFunc(row.ExpiresAt.Sub(s.now()), func() { s.over(ctx, cp.Platform, cp.DriveFilter{ID: d.id}, ControlExpired) })
	d.mu.Lock() // o relógio pode disparar antes de d.idle existir
	d.idle = time.AfterFunc(present.Sub(s.now()), func() { _ = d.confirmOwner() })
	d.mu.Unlock()
	if old := s.driving.put(d); old != nil {
		old.cut(ControlMoved)
	}
	// Quem retomou entre a conferência e o registro não achou esta conexão, e quem
	// renovou não trocou o prazo dela.
	_, row, present, err = s.driver(ctx, user, shareID)
	if err == nil && row.ID != d.id {
		err = ControlOff
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	d.extend(row.ExpiresAt, s.now())
	d.awaitOwner(present, s.now())
	return d, nil
}

// driver confere que a pessoa está no controle agora. Para quem não tem o convite, ele
// não existe. present é até quando o dono conta como presente.
func (s *Service) driver(ctx context.Context, user cp.User, shareID string) (got access, row cp.SessionDrive, present time.Time, err error) {
	if got, err = s.usable(ctx, user, shareID); err != nil {
		return access{}, row, present, err
	}
	drives, err := s.store.SessionDrives(ctx, cp.DriveFilter{ShareID: shareID})
	if err != nil {
		return access{}, row, present, err
	}
	if len(drives) != 1 || !got.drives || !s.now().Before(drives[0].ExpiresAt) {
		return access{}, row, present, ControlOff
	}
	row = drives[0]
	if why, ended := s.driving.why(row.ID); ended {
		return access{}, row, present, why
	}
	if present, err = s.ownerPresent(ctx, got.sandbox, got.policy, row); err != nil {
		return access{}, row, present, err
	}
	if !s.now().Before(present) {
		return access{}, row, present, OwnerIdle
	}
	res := got.share.Resource()
	res.GuestDrives = true
	return got, row, present, cp.Authorize(user, cp.DriveSession, res)
}

// inForce traz os controles em vigor, por convite.
func (s *Service) inForce(ctx context.Context, f cp.DriveFilter) (map[string]cp.SessionDrive, error) {
	drives, err := s.store.SessionDrives(ctx, f)
	if err != nil {
		return nil, err
	}
	out := map[string]cp.SessionDrive{}
	for _, d := range drives {
		if _, ended := s.driving.why(d.ID); !ended && s.now().Before(d.ExpiresAt) {
			out[d.ShareID] = d
		}
	}
	return out, nil
}

// ownerControl é o controle como o dono o vê na lista de convites.
func (s *Service) ownerControl(ctx context.Context, got access, d cp.SessionDrive) (*Control, error) {
	present, err := s.ownerPresent(ctx, got.sandbox, got.policy, d)
	if err != nil {
		return nil, err
	}
	left := int64(max(0, present.Sub(s.now())) / time.Second)
	return &Control{ExpiresAt: d.ExpiresAt, Connected: s.driving.taken(d.ID), IdleIn: &left}, nil
}

func relayReason(end protocol.DriveEnd) Reason {
	if end.OwnerLeft {
		return OwnerLeft
	}
	return ControlTaken
}

// dropOrphans derruba as conexões de open que não têm um controle em vigor em drives,
// lidos depois.
func (s *Service) dropOrphans(open []string, drives []cp.SessionDrive) {
	for _, id := range open {
		if !slices.ContainsFunc(drives, func(d cp.SessionDrive) bool { return d.ID == id }) {
			s.driving.cut(cp.DriveFilter{ID: id}, ControlOff)
			s.driving.forget(id)
		}
	}
}

// refreshDrives encerra os controles que deixaram de valer. drives foram lidos antes de
// valid, que são os convites em vigor: assim, um que acabou de ser dado não passa por
// órfão. unknown são os convites que não deu para conferir.
func (s *Service) refreshDrives(ctx context.Context, drives []cp.SessionDrive, valid map[string]access, unknown map[string]bool) error {
	var failed error
	for _, d := range drives {
		got, ok := valid[d.ShareID]
		why, ended := s.driving.why(d.ID)
		switch {
		case ended:
		case !s.now().Before(d.ExpiresAt):
			why = ControlExpired
		case unknown[d.ShareID]:
			continue
		case !ok:
			why = Lost
		case !got.drives:
			why = ControlOff
		case got.driveEnd.Control == d.ID:
			why = relayReason(got.driveEnd)
		case got.confirmed && !got.ownerHere && !got.updating: // o Relay anterior não conta quem está na sessão
			why = OwnerLeft
		default:
			present, err := s.ownerPresent(ctx, got.sandbox, got.policy, d)
			if err != nil {
				failed = err
				continue
			}
			if s.now().Before(present) {
				if open := s.driving.get(d.ID); open != nil {
					open.awaitOwner(present, s.now())
				}
				continue
			}
			why = OwnerIdle
		}
		if err := s.endDrives(ctx, cp.Platform, cp.DriveFilter{ID: d.ID}, why); err != nil {
			failed = err
		}
	}
	return failed
}
