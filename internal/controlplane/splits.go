package controlplane

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/ids"
)

// Este arquivo diz o que é uma tarefa dividida: as partes, a etapa que as junta e quem é
// cada sandbox delas. O pacote splits as cria, acompanha e reúne (ADR 0066).

// SplitState é em que ponto está uma tarefa dividida.
type SplitState string

// Os estados de uma divisão.
const (
	SplitProposed SplitState = "proposed" // um agente propôs; nada começa sem a pessoa
	SplitRunning  SplitState = "running"
	SplitJoining  SplitState = "joining" // a etapa final junta as partes
	SplitDone     SplitState = "done"
	SplitCanceled SplitState = "canceled"
)

// PartState é em que ponto está uma parte.
type PartState string

// Os estados de uma parte.
const (
	PartWaiting  PartState = "waiting"
	PartStarting PartState = "starting" // a sandbox existe, e o agente ainda não abriu
	PartRunning  PartState = "running"
	PartDone     PartState = "done"
	PartFailed   PartState = "failed"
	PartSkipped  PartState = "skipped"
	PartCanceled PartState = "canceled"
)

// Ended diz se a parte não trabalha mais.
func (s PartState) Ended() bool {
	return s == PartDone || s == PartFailed || s == PartSkipped || s == PartCanceled
}

// Tamanhos do que se escreve numa divisão. O comando de uma sessão precisa caber nos 16 KB
// do tmux, com o objetivo, o texto da parte e o que a plataforma acrescenta.
const (
	MaxSplitGoal     = 1500
	MaxPartText      = 4000
	MaxPartSummary   = 3000
	maxSplitGoalKB   = 3
	maxPartTextKB    = 8
	maxPartSummaryKB = 8
	maxPartAttempts  = 99
)

// JoinKey é a chave da etapa que junta as partes; a das partes é partKey.
const JoinKey = "join"

// PartKey é a chave da parte de número n, a partir de 1.
func PartKey(n int) string { return "p" + strconv.Itoa(n) }

// SplitBranches é o começo dos branches de todas as divisões.
const SplitBranches = "agent/spl-"

var partPattern = regexp.MustCompile(`^(spl-[a-z0-9]+)-(p[0-9]{1,2}|join)-([0-9]{1,2})$`)

// NewSplitID cria o id de uma divisão. É curto porque vai no nome dos branches.
func NewSplitID() string { return "spl-" + ids.Hex(5) }

// PartRef é uma tentativa de uma parte. Ela fica na sandbox (OriginTask), e basta para
// saber de quem é o branch: quem confere o git não depende de achar a divisão.
type PartRef struct {
	Split   string
	Key     string
	Attempt int
}

// PartOf diz de que parte é a sandbox com esta tarefa de origem; false, de nenhuma.
func PartOf(originTask string) (PartRef, bool) {
	m := partPattern.FindStringSubmatch(originTask)
	if m == nil {
		return PartRef{}, false
	}
	n, _ := strconv.Atoi(m[3]) // o padrão só deixa números curtos
	return PartRef{Split: m[1], Key: m[2], Attempt: n}, true
}

// Part diz de que parte de uma tarefa dividida a sandbox é.
func (sb Sandbox) Part() (PartRef, bool) { return PartOf(sb.OriginTask) }

// Task é a referência como a sandbox, os commits e a auditoria a guardam.
func (r PartRef) Task() string { return fmt.Sprintf("%s-%s-%d", r.Split, r.Key, r.Attempt) }

// Branch é onde esta tentativa publica. Cada uma tem o seu.
func (r PartRef) Branch() string { return fmt.Sprintf("agent/%s/%s-%d", r.Split, r.Key, r.Attempt) }

// Joins diz se é a etapa que junta as partes.
func (r PartRef) Joins() bool { return r.Key == JoinKey }

// Writes diz se esta parte pode mexer na referência do git.
func (r PartRef) Writes(ref string) bool { return ref == branchRef+r.Branch() }

// Sees diz se esta parte pode saber da referência do git. Ficam de fora os branches das
// divisões que não são dela e o que os repete com outro nome, como os MRs.
func (r PartRef) Sees(ref string) bool {
	ref = strings.TrimSuffix(ref, "^{}")
	if ref == "HEAD" || strings.HasPrefix(ref, "refs/tags/") {
		return true
	}
	branch, ok := strings.CutPrefix(ref, branchRef)
	if !ok {
		return false
	}
	if !strings.HasPrefix(branch, SplitBranches) {
		return true
	}
	return branch == r.Branch() || r.Joins() && strings.HasPrefix(branch, "agent/"+r.Split+"/")
}

// SplitPart é uma parte da tarefa, ou a etapa que as junta.
type SplitPart struct {
	Key     string    `json:"key"`
	Title   string    `json:"title"`
	Text    string    `json:"text,omitempty"`
	State   PartState `json:"state"`
	Attempt int       `json:"attempt"`
	// Detail é por que ela espera ou falhou.
	Detail    string     `json:"detail,omitempty"`
	SandboxID string     `json:"sandboxId,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// OpenedAt é quando o agente dela abriu, e Paused diz que a sandbox foi suspensa antes
	// de ele terminar: ao religar, a conversa continua.
	OpenedAt *time.Time `json:"openedAt,omitempty"`
	Paused   bool       `json:"paused,omitempty"`
	EndedAt  *time.Time `json:"endedAt,omitempty"`
	// Summary é o que o agente da parte disse que fez, e Commit, onde o branch dela ficou;
	// vazio, ela não mudou nada.
	Summary string `json:"summary,omitempty"`
	Commit  string `json:"commit,omitempty"`
	// ChangeURL é o MR que ela abriu, e PastChanges, os das tentativas anteriores: refazer
	// não os fecha.
	ChangeURL   string   `json:"changeUrl,omitempty"`
	PastChanges []string `json:"pastChanges,omitempty"`
	// Released diz que a plataforma já desligou a sandbox de quem terminou: religada pela
	// pessoa, ela fica ligada.
	Released bool `json:"released,omitempty"`
	// Past são as sandboxes das tentativas anteriores, que já não existem. O gasto conta.
	Past []string `json:"past,omitempty"`
}

// Ref é a tentativa em andamento da parte.
func (p SplitPart) Ref(split string) PartRef { return PartRef{split, p.Key, p.Attempt} }

// Live diz se a parte ocupa uma sandbox.
func (p SplitPart) Live() bool { return p.State == PartStarting || p.State == PartRunning }

// End termina a parte.
func (p *SplitPart) End(state PartState, detail string, at time.Time) {
	p.State, p.Detail, p.EndedAt, p.Paused = state, detail, &at, false
	p.Released = p.SandboxID == ""
}

// Again põe a parte para nascer de novo, noutra sandbox e noutro branch.
func (p *SplitPart) Again() error {
	if p.Attempt >= maxPartAttempts {
		return fmt.Errorf("%w: esta parte já foi refeita vezes demais", ErrConflict)
	}
	past, changes := p.Past, p.PastChanges
	if p.SandboxID != "" {
		past = append(slices.Clone(past), p.SandboxID)
	}
	if p.ChangeURL != "" {
		changes = append(slices.Clone(changes), p.ChangeURL)
	}
	*p = SplitPart{Key: p.Key, Title: p.Title, Text: p.Text, State: PartWaiting, Attempt: p.Attempt + 1, Past: past, PastChanges: changes}
	return nil
}

// Split é uma tarefa dividida em partes. O que muda junto fica em SplitData, num campo só.
type Split struct {
	ID      string
	OwnerID string
	TeamID  string
	State   SplitState
	// Held diz que ela voltou de um backup: nada anda até a pessoa confirmar.
	Held      bool
	CreatedAt time.Time
	UpdatedAt time.Time
	// Version muda a cada gravação: quem leu antes não apaga o que outro gravou.
	Version int
	SplitData
}

// SplitData é o conteúdo de uma divisão.
type SplitData struct {
	Title string `json:"title"`
	// Goal é o que vale para todas as partes.
	Goal string `json:"goal,omitempty"`
	// Parent é a sandbox de onde ela saiu; vazio, a pessoa a criou do zero.
	Parent string `json:"parent,omitempty"`
	// ByAgent diz que foi um agente que a propôs.
	ByAgent bool `json:"byAgent,omitempty"`
	// Separate deixa um MR por parte, sem a etapa que as junta.
	Separate       bool   `json:"separate,omitempty"`
	RepoURL        string `json:"repoUrl"`
	Base           string `json:"base,omitempty"`
	ConnectionID   string `json:"connectionId,omitempty"`
	Blueprint      string `json:"blueprint"`
	Size           string `json:"size,omitempty"`
	Agent          string `json:"agent,omitempty"`
	PermissionMode string `json:"permissionMode"`
	// Variables são as da pessoa que as partes recebem.
	Variables VariableChoice `json:"variables"`
	// Ceiling é o que a sandbox de origem não deixa passar.
	Ceiling SplitCeiling `json:"ceiling"`
	Parts   []SplitPart  `json:"parts"`
	Join    SplitPart    `json:"join"`
}

// SplitCeiling é o que as partes herdam da sandbox de origem: nenhuma pode mais que ela.
type SplitCeiling struct {
	// Variables são as da pessoa que ela recebia; nil, todas.
	Variables    *VariableChoice `json:"variables,omitempty"`
	Network      []string        `json:"network"` // nil não limita
	NetworkExact []string        `json:"networkExact,omitempty"`
	// OriginTeam e AccountTeam são os times de onde veio o que ela leu.
	OriginTeam  string `json:"originTeam,omitempty"`
	AccountTeam string `json:"accountTeam,omitempty"`
}

// CeilingOf é o teto que a sandbox impõe ao que sai dela.
func CeilingOf(sb Sandbox) SplitCeiling {
	return SplitCeiling{Variables: sb.OwnVariables, Network: sb.NetworkLimit, NetworkExact: sb.NetworkLimitExact, OriginTeam: sb.OriginTeam, AccountTeam: sb.AccountTeam}
}

// Resource descreve a divisão para a autorização.
func (s Split) Resource() Resource { return Resource{OwnerID: s.OwnerID, TeamID: s.TeamID} }

// All são as partes e a etapa final, para quem as muda.
func (s *Split) All() []*SplitPart {
	out := make([]*SplitPart, 0, len(s.Parts)+1)
	for i := range s.Parts {
		out = append(out, &s.Parts[i])
	}
	return append(out, &s.Join)
}

// Find acha a parte, ou a etapa final, pela chave.
func (s *Split) Find(key string) (*SplitPart, error) {
	for _, p := range s.All() {
		if p.Key == key && key != "" {
			return p, nil
		}
	}
	return nil, ErrNotFound
}

// Active diz se a divisão ainda anda.
func (s Split) Active() bool { return s.State == SplitRunning || s.State == SplitJoining }

// Open diz se a plataforma ainda tem o que fazer nela: andar, ou desligar as sandboxes de
// quem já terminou.
func (s Split) Open() bool {
	return s.Active() || slices.ContainsFunc(s.All(), func(p *SplitPart) bool { return p.SandboxID != "" && !p.Released })
}

// ToCome é quantas sandboxes a divisão ainda vai criar.
func (s Split) ToCome() int {
	if !s.Active() {
		return 0
	}
	n := 0
	for _, p := range s.Parts {
		if p.State == PartWaiting {
			n++
		}
	}
	if !s.Separate && (s.Join.Key == "" || s.Join.State == PartWaiting) {
		n++
	}
	return n
}

// Failed conta as partes que falharam e esperam a pessoa decidir.
func (s Split) Failed() int {
	n := 0
	for _, p := range s.All() {
		if p.State == PartFailed {
			n++
		}
	}
	return n
}

// ErrSplitChanged recusa uma mudança feita sobre uma divisão que já não é a que se viu.
var ErrSplitChanged = fmt.Errorf("%w: a tarefa dividida mudou; confira como está e tente de novo", ErrConflict)

// SplitStore guarda as tarefas divididas.
type SplitStore interface {
	// PutSplit grava a divisão, nova com Version zero, e devolve a versão gravada.
	// ErrSplitChanged se outro a gravou desde a leitura, e ErrNotFound se ela não existe.
	PutSplit(ctx context.Context, s Split) (int, error)
	// StartPart grava a divisão e cria a sandbox de uma parte dela: ou tudo acontece, ou
	// nada. As recusas são as de PutSplit e as de CreateSandbox.
	StartPart(ctx context.Context, s Split, sb Sandbox, quota Quota) error
	GetSplit(ctx context.Context, id string) (Split, error)
	// ListSplits traz as da pessoa, da mais nova para a mais antiga.
	ListSplits(ctx context.Context, ownerID string) ([]Split, error)
	// OpenSplits traz as que a plataforma ainda leva (Open) e não estão paradas (Held), da
	// que espera há mais tempo sem mudar.
	OpenSplits(ctx context.Context) ([]Split, error)
	DeleteSplit(ctx context.Context, id string) error
}

// splitText apara e confere um texto de até limit caracteres.
func splitText(what, text string, limit, kb int) (string, error) {
	text = plainText(text)
	switch {
	case utf8.RuneCountInString(text) > limit || len(text) > kb<<10:
		return "", fmt.Errorf("%w: %s pode ter até %d caracteres; emojis contam mais", ErrInvalidInput, what, limit)
	case !utf8.ValidString(text) || hasHidden(strings.NewReplacer("\n", " ", "\t", " ").Replace(text)):
		return "", fmt.Errorf("%w: %s tem caracteres que não aparecem para quem lê; tire-os e tente de novo", ErrInvalidInput, what)
	}
	return text, nil
}

// Clean apara e confere o que a pessoa ou o agente escreveu.
func (d *SplitData) Clean() error {
	var err error
	if d.Title, err = cleanTitle(d.Title); err != nil {
		return err
	}
	if d.Title == "" {
		return fmt.Errorf("%w: dê um título à tarefa", ErrInvalidInput)
	}
	if d.Goal, err = splitText("o que vale para todas as partes", d.Goal, MaxSplitGoal, maxSplitGoalKB); err != nil {
		return err
	}
	if len(d.Parts) < MinSplitParts {
		return fmt.Errorf("%w: divida em pelo menos %d partes", ErrInvalidInput, MinSplitParts)
	}
	for i := range d.Parts {
		p := &d.Parts[i]
		title, err := cleanTitle(p.Title)
		if err != nil {
			return err
		}
		text, err := splitText(fmt.Sprintf("o texto da parte %d", i+1), p.Text, MaxPartText, maxPartTextKB)
		if err != nil {
			return err
		}
		if title == "" || text == "" {
			return fmt.Errorf("%w: a parte %d precisa de título e texto", ErrInvalidInput, i+1)
		}
		*p = SplitPart{Key: PartKey(i + 1), Title: title, Text: text, State: PartWaiting, Attempt: 1}
	}
	d.Join = SplitPart{}
	return nil
}

// CheckPartSummary devolve o resumo de uma parte, se ele pode chegar à etapa final. Quem o
// escreve é um agente que leu o que não é de confiança.
func (s *Service) CheckPartSummary(ctx context.Context, ownerID, text string) (string, error) {
	text, err := splitText("o resumo", text, MaxPartSummary, maxPartSummaryKB)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", fmt.Errorf("%w: conte em poucas linhas o que foi feito", ErrInvalidInput)
	}
	return text, s.checkNoSecret(ctx, ownerID, "o resumo", text)
}

// PartBirth é a parte de que uma sandbox nasce (só o pacote splits).
type PartBirth struct {
	Task    string
	Ceiling SplitCeiling
	// Place devolve a divisão como fica com a sandbox nova na parte.
	Place func(sandboxID string) Split
}

// inherit põe na sandbox o que a parte traz da de origem.
func (b PartBirth) inherit(sb *Sandbox) {
	c := b.Ceiling
	sb.OriginTask = b.Task
	sb.OriginTeam, sb.AccountTeam = JoinOrigins(sb.OriginTeam, c.OriginTeam), JoinOrigins(sb.AccountTeam, c.AccountTeam)
	sb.NetworkLimit, sb.NetworkLimitExact = BothLimits(sb.NetworkLimit, c.Network), c.NetworkExact
	if c.Variables != nil && sb.OwnVariables != nil {
		own := sb.OwnVariables.Within(*c.Variables)
		sb.OwnVariables = &own
	}
}

// PartsShareError é a espera de uma parte quando as outras já usam o que podem do limite. É um ErrConflict.
type PartsShareError struct{ Team string }

func (e *PartsShareError) Error() string {
	if e.Team != "" {
		return "as partes não ocupam sozinhas todas as vagas do time " + e.Team + "; esta começa quando outra terminar"
	}
	return "as partes não ocupam sozinhas todas as suas vagas; esta começa quando outra terminar"
}

func (e *PartsShareError) Unwrap() error { return ErrConflict }

// PartRoom é Room para uma parte. As partes de uma pessoa, e as de um time, nunca ocupam
// sozinhas todas as vagas de um limite maior que um. As outras sandboxes ligadas não entram
// na conta: com elas, a origem ligada e um limite de dois parariam todas as partes.
func (s *Service) PartRoom(ctx context.Context, ownerID, teamID string) error {
	limits, err := s.Limits(ctx)
	if err != nil {
		return err
	}
	budget, err := s.teamBudget(ctx, teamID)
	if err != nil {
		return err
	}
	all, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return err
	}
	if full(all, limits.RunningPerUser, func(sb Sandbox) bool { return sb.OwnerID == ownerID }) {
		return &PartsShareError{}
	}
	if teamID != "" && full(all, budget.Running, func(sb Sandbox) bool { return sb.TeamID == teamID }) {
		team, err := s.store.GetTeam(ctx, teamID)
		if err != nil {
			return err
		}
		return &PartsShareError{Team: team.Name}
	}
	return s.Room(ctx, ownerID, teamID, true)
}

// full diz se as partes ligadas entre as escolhidas já chegaram ao que podem usar do limite.
func full(all []Sandbox, limit int, mine func(Sandbox) bool) bool {
	n := 0
	for _, sb := range all {
		if _, part := sb.Part(); part && mine(sb) && sb.State.On() {
			n++
		}
	}
	return limit > 1 && n >= limit-1
}

// SplitRoom é a conta das sandboxes da pessoa para uma divisão nova.
type SplitRoom struct {
	// Need são as que ela vai criar: uma por parte e a da etapa final.
	Need int `json:"need"`
	// Have são as que a pessoa já tem, também as suspensas.
	Have int `json:"have"`
	// Reserved são as que as outras divisões em andamento ainda vão criar.
	Reserved int `json:"reserved"`
	Limit    int `json:"limit"`
	// Missing é quantas faltam; zero, cabe.
	Missing int `json:"missing"`
}

// SplitRoom faz a conta para uma divisão de tantas partes, sem criar nada.
func (s *Service) SplitRoom(ctx context.Context, ownerID string, parts int, separate bool) (SplitRoom, error) {
	limits, err := s.Limits(ctx)
	if err != nil {
		return SplitRoom{}, err
	}
	list, err := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if err != nil {
		return SplitRoom{}, err
	}
	splits, err := s.store.ListSplits(ctx, ownerID)
	if err != nil {
		return SplitRoom{}, err
	}
	room := SplitRoom{Need: parts, Limit: limits.SandboxesPerUser}
	if !separate {
		room.Need++
	}
	for _, sb := range list {
		if sb.Pool == "" && sb.State != StateDeleting {
			room.Have++
		}
	}
	for _, sp := range splits {
		room.Reserved += sp.ToCome()
	}
	room.Missing = max(0, room.Have+room.Reserved+room.Need-room.Limit)
	return room, nil
}

// SplitFits recusa a divisão nova que não cabe no limite da pessoa: a etapa final esperaria
// para sempre.
func (s *Service) SplitFits(ctx context.Context, ownerID string, parts int, separate bool) error {
	room, err := s.SplitRoom(ctx, ownerID, parts, separate)
	if err != nil || room.Missing == 0 {
		return err
	}
	reserved := ""
	if room.Reserved > 0 {
		reserved = fmt.Sprintf(", e as outras tarefas divididas ainda vão criar %d", room.Reserved)
	}
	return fmt.Errorf("%w: esta tarefa precisa de %d sandboxes, e você tem %d de %d%s; apague as que não usa, divida em menos partes ou fale com a administração", ErrConflict, room.Need, room.Have, room.Limit, reserved)
}

// LiveSandboxes é o estado ao vivo de todas; o erro diz que não se sabe.
func (s *Service) LiveSandboxes(ctx context.Context) (map[string]LiveSandbox, error) {
	out := map[string]LiveSandbox{}
	if s.live == nil {
		return out, nil
	}
	list, err := s.live.List(ctx)
	for _, l := range list {
		out[l.ID] = l
	}
	return out, err
}

// SuspendForSplit desliga uma sandbox para devolver a vaga: a da parte que terminou, ou a
// de origem, que não pode segurar a vaga que as partes esperam. O trabalho fica no disco.
func (s *Service) SuspendForSplit(ctx context.Context, sandboxID string) error {
	_, err := s.suspend(ctx, platformUser, sandboxID, "sandbox.suspend_split", "", nil)
	return err
}

// SplitCost é o gasto das sandboxes de uma divisão, também das que já não existem. Sem
// preço, vem vazio.
func (s *Service) SplitCost(ctx context.Context, sandboxIDs []string) (SandboxCost, error) {
	price, err := s.store.UsagePrice(ctx)
	if err != nil || price == nil {
		return SandboxCost{}, err
	}
	var sum UsageTime
	for _, id := range sandboxIDs {
		t, err := s.store.SandboxTime(ctx, id)
		if err != nil {
			return SandboxCost{}, fmt.Errorf("somando o custo da tarefa: %w", err)
		}
		sum.Add(t)
	}
	return SandboxCost{Cost: new(price.Cost(sum)), Currency: price.Currency, UnknownResources: sum.Unknown}, nil
}

// checkPartChange diz se o agente de uma parte pode abrir este MR: só do branch dela, para o
// destino que a pessoa escolheu, só um e, na tarefa que se junta no fim, só a etapa final.
func (s *Service) checkPartChange(ctx context.Context, sb Sandbox, source, target string) error {
	ref, ok := sb.Part()
	if !ok {
		return nil
	}
	if source != ref.Branch() {
		return fmt.Errorf("%w: esta parte só abre o MR do branch dela, %s", ErrInvalidInput, ref.Branch())
	}
	sp, err := s.store.GetSplit(ctx, ref.Split)
	if err != nil {
		return err
	}
	p, err := sp.Find(ref.Key)
	switch {
	case err != nil:
		return err
	case p.SandboxID != sb.ID || !p.Live():
		return fmt.Errorf("%w: esta parte já terminou", ErrConflict)
	case !ref.Joins() && !sp.Separate:
		return fmt.Errorf("%w: as partes desta tarefa são reunidas num MR só, que a etapa final abre; envie o branch e termine com finish_part", ErrConflict)
	case p.ChangeURL != "":
		return fmt.Errorf("%w: esta parte já abriu o MR %s; envie as mudanças para o mesmo branch", ErrConflict, p.ChangeURL)
	}
	want := sp.Base
	if want == "" {
		if want, err = s.RepoDefaultBranch(ctx, sb); err != nil {
			return err
		}
	}
	if target != want {
		return fmt.Errorf("%w: o destino do MR desta tarefa é o branch %s, que a pessoa escolheu", ErrInvalidInput, want)
	}
	return nil
}

// PartChange procura no servidor o MR aberto do branch da parte; vazio, não há. É para
// quando ele abriu e a gravação do endereço falhou.
func (s *Service) PartChange(ctx context.Context, sb Sandbox, ref PartRef) (string, error) {
	place, err := s.printPlace(ctx, sb)
	if err != nil {
		return "", err
	}
	list, err := place.provider.Client.OpenChanges(ctx, place.account.BaseURL, place.account.Token, place.project, ref.Branch())
	if err != nil {
		return "", &SCMError{place.provider.ID, err}
	}
	for _, c := range list {
		if c.Open && !c.Fork && c.SourceBranch == ref.Branch() {
			return c.URL, nil
		}
	}
	return "", nil
}

// notePartChange guarda na divisão o MR que saiu de uma parte.
func (s *Service) notePartChange(ctx context.Context, sb Sandbox, source, url string) {
	ref, ok := sb.Part()
	if !ok || source != ref.Branch() {
		return
	}
	_, err := ChangeSplit(ctx, s.store, ref.Split, func(sp *Split) error {
		p, err := sp.Find(ref.Key)
		if err == nil && p.SandboxID == sb.ID {
			p.ChangeURL = url
		}
		return err
	})
	if err != nil {
		s.log.WarnContext(ctx, "o MR da parte não ficou na tarefa dividida", "sandbox", sb.ID, "erro", err)
	}
}

// changeTries é quantas vezes uma mudança tenta de novo quando outro grava no meio.
const changeTries = 8

// ChangeSplit lê, muda e grava a divisão, de novo se outro a gravou no meio.
func ChangeSplit(ctx context.Context, store SplitStore, id string, change func(*Split) error) (Split, error) {
	for try := 1; ; try++ {
		sp, err := store.GetSplit(ctx, id)
		if err != nil {
			return Split{}, err
		}
		if err := change(&sp); err != nil {
			return Split{}, err
		}
		version, err := store.PutSplit(ctx, sp)
		if err == nil {
			sp.Version = version
			return sp, nil
		}
		if !errors.Is(err, ErrSplitChanged) || try == changeTries {
			return Split{}, err
		}
	}
}

// CheckBranch confere um nome de branch; vazio passa.
func CheckBranch(name string) error { return validateBranch(name) }

// RepoDefaultBranch pergunta ao servidor de código o branch padrão do repositório da
// sandbox, com a conta dela.
func (s *Service) RepoDefaultBranch(ctx context.Context, sb Sandbox) (string, error) {
	place, err := s.printPlace(ctx, sb)
	if err != nil {
		return "", err
	}
	name, err := s.branches.Get(ctx, place.provider.Client, place.account.BaseURL, place.account.Token, place.project)
	if err != nil {
		return "", &SCMError{place.provider.ID, err}
	}
	return name, nil
}

// NotifySplit avisa a pessoa do que aconteceu com uma tarefa dividida. O título e o que
// detail conta podem ser de um agente: a regra do conteúdo diz se saem da plataforma.
func (s *Service) NotifySplit(ctx context.Context, sp Split, news, detail string) {
	title := RepoName(sp.RepoURL)
	if s.noticeContent(ctx, Sandbox{ID: sp.ID, OwnerID: sp.OwnerID, TeamID: sp.TeamID, OriginTeam: sp.Ceiling.OriginTeam}) {
		title, news = sp.Title, news+detail
	}
	s.Notify(sp.OwnerID, "*Tarefa dividida* · "+notify.Plain(title)+": "+notify.Plain(news))
}
