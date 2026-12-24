package cptest

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// Provider registra as chamadas e pode falhar sob demanda.
type Provider struct {
	mu      sync.Mutex
	Specs   []provider.Spec
	Calls   []string
	Fail    map[string]error  // pela primeira palavra da chamada
	Up      map[string]bool   // containers rodando
	Size    provider.Size     // os recursos do último Start
	Instant bool              // copia volumes sem gastar disco
	Gone    map[string]bool   // containers e volumes removidos por fora
	Named   map[string]string // o container de cada sandbox
	// Replaced são os volumes que nasceram vazios no lugar do original.
	Replaced map[string]bool
	// Hook, se houver, roda antes de cada chamada: é como um teste entra no meio de outra.
	Hook func(call string)
	// Reachable é quem está de pé na rede das sandboxes.
	Reachable []provider.Endpoint
	// Logins são os guardados em cada volume; ver SetLogin.
	Logins map[string][]protocol.SavedLogin
}

// Endpoints devolve Reachable.
func (f *Provider) Endpoints(context.Context, string) ([]provider.Endpoint, error) {
	if err := f.Record("endpoints"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Reachable, nil
}

// Join põe na rede das sandboxes quem ocupa os endereços, no lugar de quem estava.
func (f *Provider) Join(list ...provider.Endpoint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Reachable = list
}

// NewProvider cria um provider em que tudo funciona.
func NewProvider() *Provider {
	return &Provider{Fail: map[string]error{}, Up: map[string]bool{}, Gone: map[string]bool{}, Named: map[string]string{}, Replaced: map[string]bool{}}
}

// Record anota a chamada e devolve a falha programada para ela.
func (f *Provider) Record(call string) error {
	if f.Hook != nil {
		f.Hook(call)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, call)
	return f.Fail[strings.Fields(call)[0]]
}

func (f *Provider) setUp(ref string, up bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Up[ref] = up
}

func (f *Provider) Create(_ context.Context, s provider.Spec) (string, error) {
	if err := f.Record("create " + s.SandboxID); err != nil {
		return "", err
	}
	if s.TemplateVolume != "" {
		f.mu.Lock()
		err := f.Fail["template"]
		f.mu.Unlock()
		if err != nil {
			return "", err
		}
		if f.missing(s.TemplateVolume) != nil {
			return "", provider.ErrVolumeMissing
		}
	}
	ref := "ref-" + s.SandboxID
	f.setUp(ref, true)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Specs, f.Named[s.SandboxID] = append(f.Specs, s), ref
	return ref, nil
}

// Remove apaga por fora da plataforma um container ou um volume.
func (f *Provider) Remove(names ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, name := range names {
		f.Gone[name], f.Up[name] = true, false
	}
}

// missing é o erro de usar o que foi removido.
func (f *Provider) missing(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Gone[name] {
		return provider.ErrNotFound
	}
	return nil
}

// Recreate cobra o workspace, como os de verdade, e dá uma referência nova.
func (f *Provider) Recreate(_ context.Context, s provider.Spec) (string, error) {
	if err := f.Record("recreate " + s.SandboxID); err != nil {
		return "", err
	}
	if f.missing(s.WorkspaceVolume) != nil {
		return "", provider.ErrVolumeMissing
	}
	ref := "ref2-" + s.SandboxID
	f.setUp(ref, true)
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Gone, s.HomeVolume)
	delete(f.Gone, ref)
	f.Specs, f.Named[s.SandboxID] = append(f.Specs, s), ref
	return ref, nil
}

// Find devolve o container de Named que ainda existe.
func (f *Provider) Find(_ context.Context, sandboxID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ref := f.Named[sandboxID]
	if ref == "" || f.Gone[ref] {
		return "", cmp.Or(f.Fail["find"], provider.ErrNotFound)
	}
	return ref, f.Fail["find"]
}

// VolumeExists diz que sim, a menos que o volume tenha sido removido ou trocado.
func (f *Provider) VolumeExists(_ context.Context, name string) (bool, error) {
	if err := f.Record("volume " + name); err != nil {
		return false, err
	}
	f.mu.Lock()
	replaced := f.Replaced[name]
	f.mu.Unlock()
	if replaced {
		return false, provider.ErrVolumeReplaced
	}
	return f.missing(name) == nil, nil
}

// Stopped diz se o container está parado.
func (f *Provider) Stopped(_ context.Context, ref string) (bool, error) {
	if err := f.Record("stopped " + ref); err != nil {
		return false, err
	}
	if err := f.missing(ref); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.Up[ref], nil
}

func (f *Provider) Start(_ context.Context, ref string, size provider.Size) error {
	if err := f.missing(ref); err != nil {
		return err
	}
	f.setUp(ref, true)
	f.mu.Lock()
	f.Size = size
	f.mu.Unlock()
	return f.Record("start " + ref)
}

func (f *Provider) Stop(_ context.Context, ref string) error {
	if err := f.missing(ref); err != nil {
		return err
	}
	f.setUp(ref, false)
	return f.Record("stop " + ref)
}

func (f *Provider) Delete(_ context.Context, ref string) error {
	if err := f.Record("delete " + ref); err != nil {
		return err
	}
	f.Remove(ref)
	return nil
}

func (f *Provider) DeleteVolume(_ context.Context, name string) error {
	return f.Record("delvol " + name)
}

func (f *Provider) Running(_ context.Context, ref string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Up[ref], f.Fail["running"]
}

// InstantCopy diz se a cópia é instantânea.
func (f *Provider) InstantCopy() bool { return f.Instant }

func (f *Provider) CopyVolume(_ context.Context, _, from, to string) error {
	if f.missing(from) != nil {
		return provider.ErrVolumeMissing
	}
	return f.Record("copy " + from + " " + to)
}

func (f *Provider) SnapshotVolume(_ context.Context, _, from, to string) error {
	if f.missing(from) != nil {
		return provider.ErrVolumeMissing
	}
	return f.Record("snapshot " + from + " " + to)
}

// VolumeSize é sempre 3 GiB.
func (f *Provider) VolumeSize(_ context.Context, _, name string) (int64, error) {
	if f.missing(name) != nil {
		return 0, provider.ErrVolumeMissing
	}
	return 3 << 30, f.Record("size " + name)
}

// SavedLogins devolve Logins, por volume. Não entra em Calls: roda antes de tudo o que liga.
func (f *Provider) SavedLogins(_ context.Context, _, volume string) ([]protocol.SavedLogin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Logins[volume], f.Fail["logins"]
}

// EraseLogin tira de Logins o do agente, se ainda é da conta dita.
func (f *Provider) EraseLogin(_ context.Context, _, volume string, login protocol.SavedLogin) error {
	if err := f.Record("erase-login " + volume + " " + login.Agent); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.Logins[volume], func(l protocol.SavedLogin) bool { return l.Agent == login.Agent })
	if i < 0 {
		return nil
	}
	if f.Logins[volume][i].Account != login.Account {
		return provider.ErrOtherLogin
	}
	f.Logins[volume] = slices.Delete(slices.Clone(f.Logins[volume]), i, i+1)
	return nil
}

// SetLogin troca o login de um agente da pessoa, como uma sandbox dela faria.
func (f *Provider) SetLogin(userID, agent, account string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Logins == nil {
		f.Logins = map[string][]protocol.SavedLogin{}
	}
	f.Logins[cp.LoginVolume(userID)] = []protocol.SavedLogin{{Agent: agent, Account: account}}
}

// Builder é um provider que também constrói imagens; Build decide o resultado.
type Builder struct {
	*Provider
	Build func(req provider.BuildRequest, log io.Writer) error
	// Scan são as falhas de cada imagem, DBAt, a data da base (agora, sem ela), e
	// NoScanner tira o verificador da instalação.
	Scan      func(ref string) ([]provider.Vulnerability, error)
	DBAt      func() (time.Time, error)
	NoScanner bool
	// Content diz o que há na imagem construída: o mesmo texto dá o mesmo digest. Sem
	// ele, cada nome tem o próprio conteúdo.
	Content func(provider.BuildRequest) string

	// InUse são as imagens que o provider diz que uma sandbox usa, por nome, e Size, o
	// tamanho da parte própria de cada uma.
	InUse map[string]bool
	Size  int64
	// Parts são as partes das imagens que não têm só a base e a própria, por nome.
	Parts map[string]map[string]int64
	// Compactable liga a recuperação do disco, que Compact faz.
	Compactable bool
	Compact     func(stopping func() error) error
	// Kept são as partes que continuam no registry depois dela.
	Kept map[string]bool

	images sync.Map // nome da imagem → digest
}

func (f *Builder) CanBuild() bool { return true }

func (f *Builder) ImageName(name string) string { return name }

func (f *Builder) BuildImage(_ context.Context, req provider.BuildRequest, log io.Writer) (provider.Built, error) {
	if err := f.Build(req, log); err != nil {
		return provider.Built{}, err
	}
	digest := DigestOf(req.Tag)
	if f.Content != nil {
		digest = DigestOf(f.Content(req))
	}
	f.Push(req.Tag, digest)
	return provider.Built{Digest: digest}, nil
}

// DigestOf é o digest que Builder dá à imagem construída com esse nome.
func DigestOf(image string) string {
	sum := sha256.Sum256([]byte(image))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Push põe outro conteúdo sob o nome; vazio, a imagem deixa de existir.
func (f *Builder) Push(image, digest string) { f.images.Store(image, digest) }

// CanScan diz se o ambiente de teste tem um verificador: basta não desligá-lo.
func (f *Builder) CanScan() bool { return !f.NoScanner }

// ScanImage devolve o que Scan disser da imagem, ou nenhuma falha, com a base de DBAt.
func (f *Builder) ScanImage(_ context.Context, ref string) (provider.ScanReport, error) {
	if err := f.Record("scan " + ref); err != nil {
		return provider.ScanReport{}, err
	}
	at, err := f.dbAt()
	if err != nil || f.Scan == nil {
		return provider.ScanReport{DBAt: at}, err
	}
	found, err := f.Scan(ref)
	return provider.ScanReport{DBAt: at, Vulnerabilities: found}, err
}

// UpdateScanDB diz a data da base.
func (f *Builder) UpdateScanDB(context.Context) (time.Time, error) {
	if err := f.Record("update-db"); err != nil {
		return time.Time{}, err
	}
	return f.dbAt()
}

func (f *Builder) dbAt() (time.Time, error) {
	if f.DBAt == nil {
		return time.Now(), nil
	}
	return f.DBAt()
}

// Take fica com as imagens de outro, como um control plane que reinicia.
func (f *Builder) Take(from *Builder) {
	from.images.Range(func(name, digest any) bool {
		f.images.Store(name, digest)
		return true
	})
}

func (f *Builder) ResolveImage(_ context.Context, image string) (string, error) {
	if err := f.Record("resolve " + image); err != nil {
		return "", err
	}
	digest, known := f.images.Load(image)
	if !known { // pelo digest, o conteúdo existe enquanto o nome apontar para ele
		name, exact, _ := strings.Cut(image, "@")
		if current, _ := f.images.Load(name); current == exact {
			digest = exact
		}
	}
	if digest == nil || digest == "" {
		return "", provider.ErrNotFound
	}
	return digest.(string), nil
}

func (f *Builder) ImageRef(image, digest string) string { return image + "@" + digest }

// RemoveImage apaga como o registry: o conteúdo sai do repositório, com todos os nomes
// que ele tem ali.
func (f *Builder) RemoveImage(_ context.Context, tag string) error {
	if err := f.Record("rmi " + tag); err != nil {
		return err
	}
	digest, known := f.images.Load(tag)
	repo := repoOf(tag)
	f.images.Range(func(name, other any) bool {
		if known && other == digest && repoOf(name.(string)) == repo {
			f.images.Delete(name)
		}
		return true
	})
	return nil
}

// baseLayer é a parte que todas as imagens dividem.
const baseLayer = "sha256:base"

// ListImages lista o que foi construído ou posto com Push, em ordem de nome.
func (f *Builder) ListImages(context.Context) ([]provider.StoredImage, error) {
	if err := f.Record("images"); err != nil {
		return nil, err
	}
	var out []provider.StoredImage
	f.images.Range(func(name, digest any) bool {
		if digest != "" {
			parts := f.Parts[name.(string)]
			if parts == nil {
				parts = map[string]int64{baseLayer: 1 << 30, digest.(string): f.Size}
			}
			out = append(out, provider.StoredImage{Name: name.(string), Digest: digest.(string), InUse: f.InUse[name.(string)], Layers: parts})
		}
		return true
	})
	slices.SortFunc(out, func(a, b provider.StoredImage) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// OnRegistry implementa provider.RegistryCompactor.
func (f *Builder) OnRegistry() bool { return f.Compactable }

// CanCompact implementa provider.RegistryCompactor.
func (f *Builder) CanCompact() bool { return f.Compactable }

// CompactRegistry implementa provider.RegistryCompactor.
func (f *Builder) CompactRegistry(_ context.Context, stopping func() error) error {
	if err := f.Record("compact"); err != nil {
		return err
	}
	if f.Compact != nil {
		return f.Compact(stopping)
	}
	return stopping()
}

// StartRegistry implementa provider.RegistryCompactor.
func (f *Builder) StartRegistry(context.Context) error { return f.Record("start-registry") }

// HasLayer implementa provider.RegistryCompactor.
func (f *Builder) HasLayer(_ context.Context, _, layer string) (bool, error) {
	return f.Kept[layer], f.Record("layer " + layer)
}

// repoOf tira a tag do nome da imagem.
func repoOf(image string) string {
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[:i]
	}
	return image
}

// Live é um Relay com as sandboxes de Connected.
type Live struct {
	Connected []cp.LiveSandbox
	Err       error
}

func (f Live) List(context.Context) ([]cp.LiveSandbox, error) { return f.Connected, f.Err }

// LiveAll considera conectada qualquer sandbox que o store diga estar rodando.
type LiveAll struct {
	Store cp.SandboxStore
	// Sessions são as sessões que toda sandbox ligada informa.
	Sessions []protocol.SessionInfo
}

func (l LiveAll) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	sbs, _ := l.Store.ListSandboxes(ctx, cp.Everything)
	out := []cp.LiveSandbox{}
	for _, s := range sbs {
		if s.State == cp.StateRunning {
			out = append(out, cp.LiveSandbox{ID: s.ID, Sessions: l.Sessions})
		}
	}
	return out, nil
}

// Secrets é um cofre com as variáveis e as contas de todas as pessoas.
type Secrets struct {
	Vars map[string]string
	// Scoped são os valores das cp.Variable, por id.
	Scoped map[string]string
	GitLab *Credential
	GitHub *Credential
	Err    error
}

// Credential é uma conta de código; o usuário é sempre "ana".
type Credential struct{ BaseURL, Token string }

func (f Secrets) credentials() map[string]*Credential {
	return map[string]*Credential{cp.ProviderGitLab: f.GitLab, cp.ProviderGitHub: f.GitHub}
}

// connect registra as contas para a pessoa.
func (f Secrets) connect(t *testing.T, db cp.ConnectionStore, ownerID string) {
	t.Helper()
	for provider, cred := range f.credentials() {
		if cred == nil {
			continue
		}
		c := cp.Connection{ID: "con-" + provider + "-" + ownerID, OwnerID: ownerID, Provider: provider, Name: provider, BaseURL: cred.BaseURL, Username: "ana", Repositories: cp.AllRepos}
		if err := db.CreateConnection(context.Background(), c, 0); err != nil {
			t.Fatal(err)
		}
	}
}

func (f Secrets) Env(context.Context, string) (map[string]string, error) { return f.Vars, f.Err }

// VariableValue devolve o valor de Scoped com o id.
func (f Secrets) VariableValue(_ context.Context, v cp.Variable) (string, bool, error) {
	value, ok := f.Scoped[v.ID]
	return value, ok, f.Err
}

// ConnectionToken devolve o token do servidor da conta.
func (f Secrets) ConnectionToken(_ context.Context, c cp.Connection) (string, error) {
	if cred := f.credentials()[c.Provider]; cred != nil {
		return cred.Token, nil
	}
	return "", nil
}

// Sessions registra as sessões criadas e os textos digitados.
type Sessions struct {
	mu        sync.Mutex
	Created   []string
	Trailers  [][]string               // de cada sessão criada
	Agents    []*protocol.SessionAgent // o de cada sessão de Created
	Inputs    []string
	InputErr  error
	InputErrs int // quantas das próximas entregas falham
	CreateErr error
	// Open são as sessões que já existem, "sandbox|nome": o agentd recusa abrir outra igual.
	Open map[string]bool
	// Answer é o que o agente faz assim que recebe a mensagem, antes de quem a
	// entregou continuar.
	Answer func()
}

func (f *Sessions) answer() {
	if f.Answer != nil {
		f.Answer()
	}
}

func (f *Sessions) CreateSession(_ context.Context, sandboxID, name string, launch cp.AgentLaunch, trailers []string) (string, error) {
	defer f.answer()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CreateErr != nil {
		return "", f.CreateErr
	}
	if f.Open[sandboxID+"|"+name] {
		return "", errors.New("sessão já existe")
	}
	f.Created = append(f.Created, sandboxID+"|"+name+"|"+launch.Command)
	f.Agents = append(f.Agents, launch.Agent)
	f.Trailers = append(f.Trailers, trailers)
	return name, nil
}

func (f *Sessions) SendInput(_ context.Context, sandboxID, session, text string) error {
	defer f.answer()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.InputErrs > 0 {
		f.InputErrs--
		return errors.New("sessão não encontrada")
	}
	if f.InputErr != nil {
		return f.InputErr
	}
	f.Inputs = append(f.Inputs, sandboxID+"|"+session+"|"+text)
	return nil
}

// Accounts conecta todas as pessoas, em todos os servidores, como Username.
type Accounts struct {
	Username string
	Auth     string // cp.AuthToken ou cp.AuthOAuth
	Err      error
}

// Connection devolve uma conta sem id, do servidor do repositório.
func (f Accounts) Connection(ctx context.Context, use cp.RepoUse) (cp.Connection, error) {
	if f.Err != nil {
		return cp.Connection{}, f.Err
	}
	if f.Username == "" { // ninguém conectou nada
		return cp.NewAccounts(memstore.New(), nil, SCM(nil)).Connection(ctx, cp.RepoUse{OwnerID: use.OwnerID, RepoURL: use.RepoURL})
	}
	c := cp.Connection{ID: use.ConnectionID, OwnerID: use.OwnerID, Provider: cp.ProviderGitLab, Name: "Teste", BaseURL: "https://" + scm.Host(use.RepoURL), Username: f.Username, Auth: f.Auth}
	if scm.Host(use.RepoURL) == "github.com" {
		c.Provider = cp.ProviderGitHub
	}
	return c, nil
}

// CheckRepo libera qualquer repositório.
func (f Accounts) CheckRepo(context.Context, cp.RepoUse) error { return nil }

func (f Accounts) CheckShared(context.Context, string, string) error { return nil }

// CheckTrigger libera qualquer gatilho.
func (f Accounts) CheckTrigger(context.Context, cp.Trigger) error { return nil }

// Commanders é a regra das contas pessoais: as daqui são todas de pessoas.
func (f Accounts) Commanders(_ context.Context, t cp.Trigger, c cp.Connection) (cp.Commanders, error) {
	return cp.PersonalCommanders(t, c), nil
}

func (f Accounts) TriggerStates(_ context.Context, list []cp.Trigger) ([]cp.TriggerState, error) {
	return make([]cp.TriggerState, len(list)), nil
}

func (f Accounts) TriggerConnection(ctx context.Context, t cp.Trigger) (cp.Connection, error) {
	c, err := f.Connection(ctx, t.RepoUse())
	if err == nil {
		err = cp.CheckTriggerServer(SCM(nil), t.Provider, c)
	}
	return c, err
}

func (f Accounts) TriggerAccount(ctx context.Context, t cp.Trigger) (cp.GitAccount, error) {
	c, err := f.TriggerConnection(ctx, t)
	return cp.GitAccount{Connection: c, Token: "tok", Commanders: cp.PersonalCommanders(t, c)}, err
}

func (f *Commenter) CurrentUser(context.Context, string, string) (string, error) { return "ana", nil }

// SearchRepositories acha sempre os mesmos dois.
func (f *Commenter) SearchRepositories(context.Context, string, string, scm.RepoQuery) (scm.RepoPage, error) {
	return scm.RepoPage{Paths: []string{"acme/api", "acme/site"}}, f.Err
}

// CreateMergeRequest guarda a descrição junto dos comentários.
func (f *Commenter) CreateMergeRequest(_ context.Context, _, _, project string, mr scm.MergeRequest) (scm.CreatedMR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return scm.CreatedMR{}, f.Err
	}
	f.Comments = append(f.Comments, project+"!MR "+mr.Description)
	return scm.CreatedMR{IID: 1, WebURL: "https://" + project + "/mr/1"}, nil
}

// LabelMergeRequest recusa a label "negada".
func (f *Commenter) LabelMergeRequest(_ context.Context, _, _, project string, iid int, label string) error {
	if label == "negada" {
		return scm.ErrUnauthorized
	}
	return f.CommentMergeRequest(context.Background(), "", "", project, iid, "label "+label)
}

// Commenter é um servidor de código que guarda os comentários.
type Commenter struct {
	FakeReviews
	FakeChecks
	FakeBoard
	FakeImages
	mu       sync.Mutex
	Err      error
	Comments []string
	Empty    bool   // o repositório ainda não tem commits
	Opener   string // quem escreveu as issues; vazio, "visitante"
	// Edit muda a issue que GetIssue devolve; nil, não muda.
	Edit func(iid int, issue *scm.Issue) error
	// Closing são os MRs abertos que fecham as issues.
	Closing []scm.ClosingChange
}

func (f *Commenter) CommentMergeRequest(_ context.Context, _, _, project string, _ int, text string) error {
	if err := f.checkErr("CommentMergeRequest"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Comments = append(f.Comments, project+"!"+text)
	return nil
}

// GetIssue devolve uma issue com os comentários já feitos por CommentIssue.
func (f *Commenter) GetIssue(_ context.Context, _, _, project string, iid int) (scm.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return scm.Issue{}, f.Err
	}
	out := scm.Issue{Title: "Bug", Body: strings.Repeat("x", 30000), State: scm.IssueOpen, Labels: []string{"agent"}, Author: cmp.Or(f.Opener, "visitante"), URL: fmt.Sprintf("https://%s/issues/%d", project, iid)}
	for _, c := range f.Comments {
		out.Comments = append(out.Comments, scm.IssueComment{Author: "ana", Body: c})
	}
	if f.Edit != nil {
		if err := f.Edit(iid, &out); err != nil {
			return scm.Issue{}, err
		}
	}
	return out, nil
}

// ClosingChanges devolve sempre os de Closing.
func (f *Commenter) ClosingChanges(context.Context, string, string, string, int) ([]scm.ClosingChange, error) {
	if err := f.checkErr("ClosingChanges"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Closing, nil
}

func (f *Commenter) CommentIssue(_ context.Context, _, _, project string, iid int, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	if strings.HasPrefix(text, "recusado") {
		return errors.New("sem permissão")
	}
	f.Comments = append(f.Comments, fmt.Sprintf("%s#%d!%s", project, iid, text))
	return nil
}

func (f *Commenter) UpdateIssue(ctx context.Context, _, _, project string, iid int, change scm.IssueChange) error {
	if change.State == scm.IssueOpen {
		return scm.ErrUnauthorized
	}
	return f.CommentIssue(ctx, "", "", project, iid, fmt.Sprintf("%+v", change))
}

// MoveIssue aceita as colunas "Pronto" e "Em revisão"; "negada" simula falta de permissão.
func (f *Commenter) MoveIssue(ctx context.Context, _, _, project string, iid int, column string) ([]string, error) {
	switch column {
	case "negada":
		return nil, scm.ErrUnauthorized
	case "Pronto", "Em revisão":
		f.moved(iid, column)
		return []string{"Quadro"}, f.CommentIssue(ctx, "", "", project, iid, "coluna "+column)
	}
	return nil, &scm.ColumnError{Column: column, Available: []string{"Pronto", "Em revisão"}}
}

// Permissions devolve um token clássico sem o escopo project.
func (f *Commenter) Permissions(context.Context, string, string, []string) (scm.TokenReport, error) {
	if f.Err != nil {
		return scm.TokenReport{}, f.Err
	}
	return scm.TokenReport{Kind: "clássico", Permissions: []scm.Permission{
		{Key: scm.KeyIssues, State: scm.PermissionGranted, Detail: "Escopo repo."},
		{Key: scm.KeyMergeRequests, State: f.writes(), Detail: "Escopo repo."},
		{Key: scm.KeyBoards, State: scm.PermissionMissing, Detail: "Inclua o escopo project."},
	}}, nil
}

// DefaultBranch devolve main.
func (f *Commenter) DefaultBranch(context.Context, string, string, string) (string, error) {
	if f.Empty {
		return "", f.Err
	}
	return "main", f.Err
}

func (f *Commenter) MergeRequestBranch(_ context.Context, _, _, _ string, iid int) (string, error) {
	if iid == 404 {
		return "", errors.New("PR não encontrado")
	}
	return fmt.Sprintf("agent/issue-%d", iid), nil
}

// NoAccounts são times sem contas de código: apagar um não mexe no cofre.
type NoAccounts struct{}

// DropTeam apaga o time.
func (NoAccounts) DropTeam(_ context.Context, _ string, then func() error) error { return then() }
