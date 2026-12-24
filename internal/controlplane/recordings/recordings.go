// Package recordings grava a saída do terminal de uma sessão a pedido da dona dela, guarda
// cifrada e a mostra só a ela. O gravador é mais um cliente que só vê a tela, pelo mesmo
// caminho de quem acompanha: não recebe as teclas nem fica entre a pessoa e o terminal.
package recordings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.RecordingStore
	GetSandbox(ctx context.Context, id string) (cp.Sandbox, error)
	GetUser(ctx context.Context, id string) (cp.User, error)
	ListUsers(ctx context.Context) ([]cp.User, error)
	Organization(ctx context.Context) (cp.Organization, error)
	GetTeam(ctx context.Context, id string) (cp.Team, error)
}

// Platform é o que o serviço das sandboxes faz por este.
type Platform interface {
	cp.Auditor
	// KnownSecrets são os valores que a tela da sandbox pode mostrar e não se gravam.
	KnownSecrets(ctx context.Context, sandboxID string) ([]string, error)
}

// Screen é a tela de uma sessão, só para ver: frames binários com a saída e de texto com o
// tamanho.
type Screen interface {
	Read(ctx context.Context) (websocket.MessageType, []byte, error)
	CloseNow() error
}

// Deps é do que o serviço precisa.
type Deps struct {
	Store    Store
	Platform Platform
	Live     cp.LiveSource
	// Open abre a tela de uma sessão.
	Open func(ctx context.Context, sandboxID, session string) (Screen, error)
	// Tell avisa quem está na sessão se ela está sendo gravada: pergunta a Active. Ao voltar,
	// quem não recebeu o aviso já não vê a sessão.
	Tell func(ctx context.Context, sandboxID, session string)
	// Keys guarda a chave da plataforma; nil, sem cofre, e não se grava.
	Keys KeyStore
	// MaxBytes é quanto as gravações de todos podem ocupar; 0 não limita.
	MaxBytes int64
	Log      *slog.Logger
	Now      func() time.Time
}

// Service grava e mostra as gravações.
type Service struct {
	Deps
	wg sync.WaitGroup
	mu sync.Mutex
	// open são as gravações em andamento neste processo, por id.
	open map[string]*capture
	// closing diz que a plataforma está parando: nada novo começa.
	closing bool
	// over são as que já pararam e o banco ainda não sabe, e waiting, desde quando cada uma
	// das abertas no banco espera para continuar aqui.
	over    map[string]ending
	waiting map[string]time.Time

	values library
}

// New cria o serviço.
func New(d Deps) *Service {
	return &Service{Deps: d, open: map[string]*capture{}, over: map[string]ending{}, waiting: map[string]time.Time{}}
}

const megabyte = 1 << 20

// patience é quanto se espera o fim de uma gravação e o que precisa terminar mesmo que quem
// pediu tenha ido embora.
const patience = 10 * time.Second

func settle(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), patience)
}

// Recording é uma gravação como a dona a vê.
type Recording struct {
	ID           string    `json:"id"`
	SandboxID    string    `json:"sandboxId"`
	SandboxTitle string    `json:"sandboxTitle"`
	Session      string    `json:"session"`
	StartedAt    time.Time `json:"startedAt"`
	// Recording diz que ela ainda grava, e End, por que parou.
	Recording bool            `json:"recording"`
	End       cp.RecordingEnd `json:"end,omitempty"`
	// Bytes é o tamanho do arquivo, e DurationMS, quanto ela dura.
	Bytes      int64 `json:"bytes"`
	DurationMS int64 `json:"durationMs"`
	// ExpiresAt é quando ela se apaga.
	ExpiresAt time.Time `json:"expiresAt"`
}

// Stored é uma gravação como quem administra a vê: de quem é, quando e quanto ocupa. Nada
// diz de que sandbox ou sessão ela é, nem o que há nela. O id fica de fora: ele levaria ao
// registro da auditoria, que diz a sandbox e a sessão.
type Stored struct {
	OwnerName  string    `json:"ownerName"`
	OwnerEmail string    `json:"ownerEmail"`
	StartedAt  time.Time `json:"startedAt"`
	Recording  bool      `json:"recording"`
	Bytes      int64     `json:"bytes"`
	DurationMS int64     `json:"durationMs"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// State é a gravação de uma sessão, para a dona.
type State struct {
	Policy cp.RecordingPolicy `json:"policy"`
	// Available diz se a instalação tem onde guardar a chave das gravações.
	Available bool `json:"available"`
	// Current é a que grava agora, e Last, a última que parou nesta sessão.
	Current *Recording `json:"current,omitempty"`
	Last    *Recording `json:"last,omitempty"`
}

func view(r cp.Recording, until time.Time) Recording {
	return Recording{
		ID: r.ID, SandboxID: r.SandboxID, SandboxTitle: cmp.Or(r.SandboxTitle, r.SandboxID), Session: r.Session, StartedAt: r.StartedAt,
		Recording: r.EndedAt == nil, End: r.End, Bytes: r.Bytes, DurationMS: r.DurationMS, ExpiresAt: until,
	}
}

// policies lê a organização e cada time uma vez só: vale para uma passada.
type policies struct {
	store Store
	org   *cp.RecordingRules
	teams map[string]cp.RecordingRules
}

func (s *Service) policies() *policies {
	return &policies{store: s.Store, teams: map[string]cp.RecordingRules{}}
}

// of é a regra para o que é destes times. A de um time que não existe mais não conta: o
// prazo do começo da gravação continua valendo.
func (p *policies) of(ctx context.Context, teams []string) (cp.RecordingPolicy, error) {
	if p.org == nil {
		org, err := p.store.Organization(ctx)
		if err != nil {
			return cp.RecordingPolicy{}, err
		}
		p.org = &org.Policy.Recording
	}
	var choices []cp.RecordingRules
	for _, id := range teams {
		choice, known := p.teams[id]
		if !known {
			team, err := p.store.GetTeam(ctx, id)
			if err != nil && !errors.Is(err, cp.ErrNotFound) {
				return cp.RecordingPolicy{}, err
			}
			choice = team.Policy.Recording
			p.teams[id] = choice
		}
		choices = append(choices, choice)
	}
	return cp.EffectiveRecording(*p.org, choices...), nil
}

// ofSandbox é a regra de agora para gravar numa sandbox. O que juntou vários times não se
// grava, como não se compartilha: não há como saber o que cada um deixa.
func (p *policies) ofSandbox(ctx context.Context, sb cp.Sandbox) (cp.RecordingPolicy, error) {
	teams := sb.ShareTeams()
	policy, err := p.of(ctx, teams)
	if slices.Contains(teams, cp.ManyTeams) {
		policy.Enabled = cp.Toggle{Value: false, Origin: cp.FromTeam}
	}
	return policy, err
}

// until é até quando a gravação fica: o prazo do começo dela ou, se for menor, o de agora.
func (p *policies) until(ctx context.Context, r cp.Recording) (time.Time, error) {
	policy, err := p.of(ctx, r.Teams)
	if err != nil {
		return time.Time{}, err
	}
	if now := r.StartedAt.Add(policy.Keep()); now.Before(r.KeepUntil) {
		return now, nil
	}
	return r.KeepUntil, nil
}

// bornAt diz quando nasceu a sessão aberta com este nome, se houver uma.
func bornAt(live cp.LiveSandbox, name string) (time.Time, bool) {
	i := slices.IndexFunc(live.Sessions, func(o protocol.SessionInfo) bool { return o.Name == name })
	if i < 0 {
		return time.Time{}, false
	}
	return live.Sessions[i].CreatedAt, true
}

func (s *Service) live(ctx context.Context) (map[string]cp.LiveSandbox, error) {
	list, err := s.Live.List(ctx)
	out := map[string]cp.LiveSandbox{}
	for _, sb := range list {
		out[sb.ID] = sb
	}
	return out, err
}

// owned é a sandbox em que user pode gravar, com a regra dela.
func (s *Service) owned(ctx context.Context, user cp.User, sandboxID string) (cp.Sandbox, cp.RecordingPolicy, error) {
	sb, err := s.Store.GetSandbox(ctx, sandboxID)
	if err == nil {
		err = cp.Authorize(user, cp.RecordSession, sb.Resource())
	}
	if err != nil {
		return cp.Sandbox{}, cp.RecordingPolicy{}, err
	}
	policy, err := s.policies().ofSandbox(ctx, sb)
	return sb, policy, err
}

// State diz à dona se a sessão está sendo gravada e o que a regra deixa.
func (s *Service) State(ctx context.Context, user cp.User, sandboxID, session string) (State, error) {
	_, policy, err := s.owned(ctx, user, sandboxID)
	if err != nil {
		return State{}, err
	}
	out := State{Policy: policy, Available: s.Keys != nil}
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{OwnerID: user.ID, SandboxID: sandboxID, Session: session})
	if err != nil {
		return State{}, err
	}
	rules := s.policies()
	for _, r := range list {
		until, err := rules.until(ctx, r)
		if err != nil {
			return State{}, err
		}
		v := view(r, until)
		if v.Recording {
			out.Current = &v
		} else if out.Last == nil && s.Now().Before(until) {
			out.Last = &v
		}
	}
	return out, nil
}

// Start começa a gravar uma sessão. Volta depois de avisar quem está nela e de abrir a tela.
func (s *Service) Start(ctx context.Context, user cp.User, sandboxID, session string) (Recording, error) {
	sb, policy, err := s.owned(ctx, user, sandboxID)
	switch {
	case err != nil:
		return Recording{}, err
	case !policy.Enabled.Value:
		return Recording{}, fmt.Errorf("%w: a organização ou o time não deixa gravar sessões", cp.ErrForbidden)
	case s.Keys == nil:
		return Recording{}, fmt.Errorf("%w: esta instalação não tem um cofre de segredos, e por isso não grava sessões", cp.ErrConflict)
	}
	if err := s.room(ctx, sb.OwnerID, policy); err != nil {
		return Recording{}, err
	}
	live, err := s.live(ctx)
	if err != nil {
		return Recording{}, err
	}
	born, exists := bornAt(live[sb.ID], session)
	if sb.State != cp.StateRunning || !exists {
		return Recording{}, fmt.Errorf("%w: a sessão %q não está aberta", cp.ErrConflict, session)
	}
	master, err := platformKey(ctx, s.Keys, true)
	if err != nil {
		return Recording{}, fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	now := s.Now().UTC().Truncate(time.Microsecond) // como o banco guarda
	rec := cp.Recording{
		ID: ids.New(cp.RecordingIDPrefix), OwnerID: sb.OwnerID, SandboxID: sb.ID, SandboxTitle: sb.Title, Session: session, Teams: sb.ShareTeams(),
		SessionCreatedAt: born, StartedAt: now, KeepUntil: now.Add(policy.Keep()),
	}
	key := randomKey()
	if rec.Key, err = seal(master, key, keyPlace(rec.ID, rec.OwnerID)); err != nil {
		return Recording{}, err
	}
	// Daqui em diante, quem entra na sessão é avisado.
	c, err := s.register(rec, key, policy)
	if err != nil {
		return Recording{}, err
	}
	if err := s.Store.CreateRecording(ctx, rec); err != nil {
		s.forget(c)
		if errors.Is(err, cp.ErrConflict) {
			return Recording{}, fmt.Errorf("%w: esta sessão já está sendo gravada", cp.ErrConflict)
		}
		return Recording{}, err
	}
	s.Tell(ctx, sb.ID, session)
	screen, err := s.begin(ctx, c)
	if err != nil {
		s.abandon(ctx, c)
		return Recording{}, err
	}
	s.Platform.Audit(ctx, user, "recording.start", sb.ID, "sessão="+session+" gravação="+rec.ID)
	s.launch(c, screen)
	return view(rec, rec.KeepUntil), nil
}

// room confere se cabe mais uma gravação.
func (s *Service) room(ctx context.Context, ownerID string, policy cp.RecordingPolicy) error {
	why, err := s.full(ctx, ownerID, policy)
	switch {
	case err != nil:
		return err
	case why == cp.RecordingPersonFull:
		return fmt.Errorf("%w: suas gravações já ocupam os %d MB que você pode ter; apague alguma", cp.ErrConflict, policy.PersonMB.Value)
	case why == cp.RecordingPlatformFull:
		return fmt.Errorf("%w: a plataforma chegou ao limite de espaço para gravações; fale com quem a administra", cp.ErrConflict)
	}
	return nil
}

// full diz que limite de espaço já foi atingido; vazio, nenhum.
func (s *Service) full(ctx context.Context, ownerID string, policy cp.RecordingPolicy) (cp.RecordingEnd, error) {
	person, all, err := s.Store.RecordingBytes(ctx, ownerID)
	switch {
	case err != nil:
		return "", err
	case person >= policy.PersonMB.Value*megabyte:
		return cp.RecordingPersonFull, nil
	case s.MaxBytes > 0 && all >= s.MaxBytes:
		return cp.RecordingPlatformFull, nil
	}
	return "", nil
}

// begin aprende os segredos e abre a tela. Sem os segredos, não se grava.
func (s *Service) begin(ctx context.Context, c *capture) (Screen, error) {
	values, err := s.Platform.KnownSecrets(ctx, c.rec.SandboxID)
	if err != nil {
		return nil, err
	}
	if err := s.learn(c, values); err != nil {
		return nil, fmt.Errorf("%w: %w; apague ou diminua alguma para gravar", cp.ErrConflict, err)
	}
	screen, err := s.Open(c.ctx, c.rec.SandboxID, c.rec.Session)
	if err == nil {
		return screen, nil
	}
	var refused interface{ HTTPStatus() int }
	if errors.As(err, &refused) && refused.HTTPStatus() == http.StatusConflict {
		return nil, fmt.Errorf("%w: esta sandbox é de antes da gravação de sessões; crie outra para gravar", cp.ErrConflict)
	}
	s.Log.WarnContext(ctx, "a tela da sessão não abriu para gravar", "sandbox", c.rec.SandboxID, "erro", err)
	return nil, fmt.Errorf("%w: a sandbox não está respondendo; tente de novo", cp.ErrConflict)
}

// abandon desfaz uma gravação que não chegou a começar.
func (s *Service) abandon(ctx context.Context, c *capture) {
	ctx, done := settle(ctx)
	defer done()
	if _, err := s.Store.DeleteRecording(ctx, c.rec.ID); err != nil { // Refresh a encerra
		s.Log.WarnContext(ctx, "uma gravação que não começou não foi apagada", "gravacao", c.rec.ID, "erro", err)
	}
	s.undo(ctx, c)
}

// Stop para a gravação da sessão, a pedido da dona.
func (s *Service) Stop(ctx context.Context, user cp.User, sandboxID, session string) error {
	sb, err := s.Store.GetSandbox(ctx, sandboxID)
	if err == nil {
		err = cp.Authorize(user, cp.RecordSession, sb.Resource())
	}
	if err != nil {
		return err
	}
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{SandboxID: sandboxID, Session: session, Open: true})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return fmt.Errorf("%w: esta sessão não está sendo gravada", cp.ErrConflict)
	}
	return s.end(ctx, list, ending{cp.RecordingStopped, user})
}

// EndSession para as gravações de uma sessão que acabou; session vazia é a sandbox toda.
func (s *Service) EndSession(ctx context.Context, sandboxID, session string) error {
	if sandboxID == "" {
		return nil
	}
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{SandboxID: sandboxID, Session: session, Open: true})
	if err != nil {
		return err
	}
	return s.end(ctx, list, ending{cp.RecordingSessionEnded, cp.Platform})
}

// end para as gravações e espera cada uma guardar o que tem.
func (s *Service) end(ctx context.Context, list []cp.Recording, how ending) error {
	ctx, done := settle(ctx)
	defer done()
	var failed error
	for _, r := range list {
		if c := s.capture(r.ID); c != nil {
			c.stop(how)
			select {
			case <-c.done:
			case <-ctx.Done():
				failed = errors.Join(failed, ctx.Err())
			}
			continue
		}
		failed = errors.Join(failed, s.close(ctx, r, how))
	}
	return failed
}

// Mine são as gravações da pessoa que ainda valem.
func (s *Service) Mine(ctx context.Context, user cp.User) ([]Recording, error) {
	if user.ID == "" {
		return nil, cp.ErrForbidden
	}
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{OwnerID: user.ID})
	if err != nil {
		return nil, err
	}
	rules, out := s.policies(), []Recording{}
	for _, r := range list {
		until, err := rules.until(ctx, r)
		if err != nil {
			return nil, err
		}
		if cp.Can(user, cp.ViewRecording, r.Resource()) && s.Now().Before(until) {
			out = append(out, view(r, until))
		}
	}
	return out, nil
}

// Stored são as gravações de todos, para quem administra, sem nada do que há nelas.
func (s *Service) Stored(ctx context.Context, user cp.User) ([]Stored, error) {
	if err := cp.Authorize(user, cp.ManageRetention, cp.OrgWide); err != nil {
		return nil, err
	}
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{})
	if err != nil {
		return nil, err
	}
	people, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]cp.User{}
	for _, u := range people {
		byID[u.ID] = u
	}
	rules, out := s.policies(), []Stored{}
	for _, r := range list {
		until, err := rules.until(ctx, r)
		if err != nil {
			return nil, err
		}
		owner := byID[r.OwnerID]
		out = append(out, Stored{
			OwnerName: owner.Name, OwnerEmail: owner.Email, StartedAt: r.StartedAt, Recording: r.EndedAt == nil,
			Bytes: r.Bytes, DurationMS: r.DurationMS, ExpiresAt: until,
		})
	}
	return out, nil
}

// find acha a gravação em que user pode fazer a ação. Para outra pessoa, ela não existe.
func (s *Service) find(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Recording, error) {
	if id == "" {
		return cp.Recording{}, cp.ErrNotFound
	}
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{ID: id})
	if err != nil {
		return cp.Recording{}, err
	}
	if len(list) != 1 {
		return cp.Recording{}, cp.ErrNotFound
	}
	return list[0], cp.Authorize(user, action, list[0].Resource())
}

// Delete apaga uma gravação da pessoa. A que ainda grava para antes.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	r, err := s.find(ctx, user, cp.DeleteRecording, id)
	if err != nil {
		return err
	}
	if r.EndedAt == nil {
		if err := s.end(ctx, []cp.Recording{r}, ending{cp.RecordingStopped, user}); err != nil {
			return err
		}
	}
	gone, err := s.Store.DeleteRecording(ctx, id)
	if err == nil && gone {
		s.Platform.Audit(ctx, user, "recording.delete", r.SandboxID, "sessão="+r.Session+" gravação="+r.ID)
	}
	return err
}

// Content é o conteúdo de uma gravação, pronto para sair.
type Content struct {
	cp.Recording
	s     *Service
	key   []byte
	first []byte
}

// Read abre o conteúdo para a dona. download diz se ela o leva num arquivo ou só o vê: a
// auditoria separa os dois.
func (s *Service) Read(ctx context.Context, user cp.User, id string, download bool) (*Content, error) {
	r, err := s.find(ctx, user, cp.ReadRecording, id)
	if err != nil {
		return nil, err
	}
	// O prazo vale aqui também: a limpeza pode ainda não ter passado.
	until, err := s.policies().until(ctx, r)
	if err != nil {
		return nil, err
	}
	if !s.Now().Before(until) {
		return nil, cp.ErrNotFound
	}
	if r.Chunks == 0 {
		return nil, fmt.Errorf("%w: a gravação ainda não tem nada", cp.ErrConflict)
	}
	if s.Keys == nil {
		return nil, cp.ErrSecretsUnavailable
	}
	master, err := platformKey(ctx, s.Keys, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	c := &Content{Recording: r, s: s}
	if c.key, err = open(master, r.Key, keyPlace(r.ID, r.OwnerID)); err != nil {
		return nil, err
	}
	if c.first, err = c.chunk(ctx, 0); err != nil { // antes de responder, para poder dizer que falhou
		return nil, err
	}
	action := "recording.view"
	if download {
		action = "recording.download"
	}
	s.Platform.Audit(ctx, user, action, r.SandboxID, "sessão="+r.Session+" gravação="+r.ID)
	return c, nil
}

func (c *Content) chunk(ctx context.Context, seq int) ([]byte, error) {
	data, err := c.s.Store.RecordingChunk(ctx, c.ID, seq)
	if err != nil {
		return nil, err
	}
	return unpack(c.key, data, chunkPlace(c.ID, c.OwnerID, seq))
}

// Copy escreve o conteúdo. Um pedaço que falta ou não confere é um erro: a gravação nunca
// sai cortada como se estivesse inteira.
func (c *Content) Copy(ctx context.Context, w io.Writer) error {
	for seq := range c.Chunks {
		data := c.first
		if seq > 0 {
			var err error
			if data, err = c.chunk(ctx, seq); err != nil {
				return err
			}
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return nil
}
