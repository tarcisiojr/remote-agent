package blueprints

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/devcontainer"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
	"remote-agents/internal/logging"
)

const (
	minBlueprintMemoryMB = 512
	maxBlueprintMemoryMB = 16384
	maxBlueprintCPUs     = 16
	maxBlueprintSizeName = 40
	minBlueprintDiskGB   = 5
	maxBlueprintDiskGB   = 100
	maxBlueprintFile     = 24 << 10
	maxVersionsShown     = 20

	buildTimeout  = 30 * time.Minute
	buildMemoryMB = 4096
	buildLogLimit = 64 << 10
	buildLogEvery = 2 * time.Second
)

// UpdateRequest é uma edição de blueprint.
type UpdateRequest struct {
	Devcontainer string `json:"devcontainer"`
	Dockerfile   string `json:"dockerfile"`
	// BaseVersion é a versão aberta no editor: se outra pessoa salvou antes,
	// a edição é recusada em vez de passar por cima.
	BaseVersion int `json:"baseVersion"`
	// TestRepo é o repositório do teste que a pessoa viu; exigido se outra o escolheu.
	TestRepo string `json:"testRepo"`
}

// Detail é um blueprint com os arquivos que o definem.
type Detail struct {
	cp.Blueprint
	Devcontainer string `json:"devcontainer"`
	Dockerfile   string `json:"dockerfile"`
	// LatestVersion é a última salva, que pode não estar em vigor (Version).
	LatestVersion int                   `json:"latestVersion"`
	Versions      []cp.BlueprintVersion `json:"versions"`
	Editable      bool                  `json:"editable"`
	CanBuild      bool                  `json:"canBuild"`
	BaseImage     string                `json:"baseImage"`
	// Check é o que se sabe da imagem em vigor.
	Check cp.ImageView `json:"imageCheck"`
}

func editable(b cp.Blueprint, user cp.User) bool {
	return cp.Can(user, cp.EditBlueprint, b.Resource())
}

// applyVersion sobrepõe ao blueprint a edição em vigor.
func applyVersion(b cp.Blueprint, v cp.BlueprintVersion) (cp.Blueprint, error) {
	if v.Workspace != "" { // b pode ter sido lido antes de a versão trazer um novo
		b.TemplateVolume = v.Workspace
	}
	f, _, err := devcontainer.Parse([]byte(v.Devcontainer))
	if err != nil {
		return b, err
	}
	b.Name, b.Description, b.Image, b.Version = f.Name, f.Description, v.Image, v.Version
	b.Proof, b.ImageSource = v.Proof, cp.ImageSource(v.Devcontainer, v.Dockerfile)
	b.Context, b.Setup, b.Checks, b.MemoryMB, b.CPUs, b.DiskGB, b.Docker, b.Browser, b.Size = f.Instructions, f.Setup, f.Checks, f.MemoryMB, f.CPUs, f.DiskGB, f.Docker, f.Browser, f.Size
	if f.Agent != "" {
		b.SessionInit = f.Agent
	}
	return b, nil
}

// find é como blueprint, mas com ErrNotFound: o id é o próprio recurso.
func (s *Service) find(ctx context.Context, user cp.User, id string) (cp.Blueprint, error) {
	b, err := s.UserBlueprint(ctx, user, id)
	if errors.Is(err, cp.ErrInvalidInput) {
		err = cp.ErrNotFound
	}
	return b, err
}

// Detail devolve o blueprint com os arquivos da última versão salva,
// mesmo que ela tenha falhado: é ela que se corrige.
func (s *Service) Detail(ctx context.Context, user cp.User, id string) (Detail, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return Detail{}, err
	}
	versions, err := s.store.ListBlueprintVersions(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	builder, canBuild := s.prov.(provider.ImageBuilder)
	canBuild = canBuild && builder.CanBuild()
	d := Detail{
		Blueprint: b, Devcontainer: s.render(b), Versions: versions[:min(len(versions), maxVersionsShown)],
		Editable: editable(b, user), CanBuild: canBuild, BaseImage: s.cfg.SandboxImage,
	}
	if len(versions) > 0 {
		if d.Versions[0].Log, err = s.store.BlueprintVersionLog(ctx, id, versions[0].Version); err != nil { // só o da última interessa
			return Detail{}, err
		}
		d.Devcontainer, d.Dockerfile, d.LatestVersion = versions[0].Devcontainer, versions[0].Dockerfile, versions[0].Version
	}
	return d, s.addChecks(ctx, &d)
}

// addChecks acrescenta o que se sabe da imagem em vigor e da de cada versão.
func (s *Service) addChecks(ctx context.Context, d *Detail) error {
	uses, versions := []cp.ImageUse{d.ImageUse()}, []int{}
	for i, v := range d.Versions {
		if v.Status != cp.VersionBuilding && v.Status != cp.VersionFailed {
			uses, versions = append(uses, v.ImageUse(d.TeamID)), append(versions, i)
		}
	}
	views, err := s.sandboxes.Images().Views(ctx, uses)
	if err != nil {
		return err
	}
	d.Check = views[0]
	for i, n := range versions {
		d.Versions[n].Check = &views[i+1]
	}
	return nil
}

// Blocked diz por que as regras impedem cada blueprint, pelo id. Os outros não aparecem.
func (s *Service) Blocked(ctx context.Context, list []cp.Blueprint) (map[string]string, error) {
	policies, err := s.sandboxes.Policies(ctx)
	if err != nil {
		return nil, err
	}
	var uses []cp.ImageUse
	for _, b := range list {
		if policies(b.TeamID).Blueprints.Blocks() {
			uses = append(uses, b.ImageUse())
		}
	}
	out := map[string]string{}
	if len(uses) == 0 {
		return out, nil
	}
	views, err := s.sandboxes.Images().Views(ctx, uses)
	for i, v := range views {
		if v.BlockedReason != "" {
			out[uses[i].ID] = v.BlockedReason
		}
	}
	return out, err
}

// versionImage é a imagem de uma versão; 0 é a do blueprint original.
func (s *Service) versionImage(ctx context.Context, b cp.Blueprint, version int) (cp.ImageUse, error) {
	if version == b.Version {
		return b.ImageUse(), nil
	}
	versions, err := s.store.ListBlueprintVersions(ctx, b.ID)
	if err != nil {
		return cp.ImageUse{}, err
	}
	i := slices.IndexFunc(versions, func(v cp.BlueprintVersion) bool { return v.Version == version })
	if i < 0 {
		return cp.ImageUse{}, cp.ErrNotFound
	}
	return versions[i].ImageUse(b.TeamID), nil
}

// Findings são as falhas da imagem de uma versão, para quem vê o blueprint.
func (s *Service) Findings(ctx context.Context, user cp.User, id string, version int) ([]cp.FindingView, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return nil, err
	}
	use, err := s.versionImage(ctx, b, version)
	if err != nil {
		return nil, err
	}
	return s.sandboxes.Images().Findings(ctx, use)
}

// Scan pede para verificar de novo a imagem de uma versão.
func (s *Service) Scan(ctx context.Context, user cp.User, id string, version int) error {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return err
	}
	if err := cp.Authorize(user, cp.EditBlueprint, b.Resource()); err != nil {
		return err
	}
	use, err := s.versionImage(ctx, b, version)
	if err != nil {
		return err
	}
	if err := s.sandboxes.Images().Request(ctx, use); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.scan", id, "versão "+strconv.Itoa(version))
	return nil
}

func (s *Service) render(b cp.Blueprint) string {
	image := b.Image
	if image == s.cfg.SandboxImage {
		image = ""
	}
	return devcontainer.Render(devcontainer.File{
		Name: b.Name, Description: b.Description, Image: image, Setup: b.Setup, MemoryMB: b.MemoryMB, CPUs: b.CPUs, DiskGB: b.DiskGB, Docker: b.Docker, Browser: b.Browser,
		Agent: b.SessionInit, Instructions: b.Context, Size: b.Size, Checks: b.Checks,
	})
}

// checkVersion valida a edição e devolve os avisos e o conteúdo lido.
func (s *Service) checkVersion(ctx context.Context, user cp.User, req UpdateRequest) (devcontainer.File, []string, error) {
	invalid := func(format string, args ...any) (devcontainer.File, []string, error) {
		return devcontainer.File{}, nil, fmt.Errorf("%w: "+format, append([]any{cp.ErrInvalidInput}, args...)...)
	}
	if len(req.Devcontainer) > maxBlueprintFile || len(req.Dockerfile) > maxBlueprintFile {
		return invalid("cada arquivo pode ter até %d KB", maxBlueprintFile>>10)
	}
	f, warnings, err := devcontainer.Parse([]byte(req.Devcontainer))
	if err != nil {
		return invalid("%v", err)
	}
	if strings.ContainsFunc(req.Devcontainer+req.Dockerfile, cp.HiddenRune) {
		return invalid("os arquivos têm caracteres invisíveis ou de controle")
	}
	if err := validateBlueprintText(f.Name, f.Description, f.Instructions, f.Setup); err != nil {
		return devcontainer.File{}, nil, err
	}
	if f.CPUs > maxBlueprintCPUs {
		return invalid("o blueprint pode pedir até %d processadores", maxBlueprintCPUs)
	}
	if utf8.RuneCountInString(f.Size) > maxBlueprintSizeName {
		return invalid("o nome do tamanho pode ter até %d caracteres", maxBlueprintSizeName)
	}
	if f.DiskGB != 0 && (f.DiskGB < minBlueprintDiskGB || f.DiskGB > maxBlueprintDiskGB) {
		return invalid("o disco precisa ficar entre %d e %d GB", minBlueprintDiskGB, maxBlueprintDiskGB)
	}
	if f.MemoryMB != 0 && (f.MemoryMB < minBlueprintMemoryMB || f.MemoryMB > maxBlueprintMemoryMB) {
		return invalid("a memória precisa ficar entre %d MB e %d GB", minBlueprintMemoryMB, maxBlueprintMemoryMB>>10)
	}
	// Só agentes do catálogo: um texto livre aqui abriria um shell na sandbox.
	if f.Agent != "" && !s.hasAgent(f.Agent) {
		return invalid("o agente %q não está no catálogo da empresa", f.Agent)
	}
	if f.Build != (strings.TrimSpace(req.Dockerfile) != "") {
		return invalid(`o Dockerfile e "build": {"dockerfile": "Dockerfile"} precisam existir juntos`)
	}
	allowed, err := s.imagePolicy(ctx, user)
	if err != nil {
		return devcontainer.File{}, nil, err
	}
	if f.Image != "" && !allowed(f.Image) {
		return invalid("a imagem %q não está liberada; peça a quem administra a plataforma", f.Image)
	}
	if f.Build {
		if err := devcontainer.CheckDockerfile(req.Dockerfile, allowed); err != nil {
			return invalid("%v; a imagem base é %s", err, s.cfg.SandboxImage)
		}
	}
	return f, warnings, nil
}

// imagePolicy diz quais imagens a pessoa pode usar: administradores, qualquer
// uma; os demais, a base e as que já estão em algum blueprint.
func (s *Service) imagePolicy(ctx context.Context, user cp.User) (func(string) bool, error) {
	if cp.Can(user, cp.UseAnyImage, cp.OrgWide) {
		return func(image string) bool { return !strings.Contains(image, "$") }, nil
	}
	all, err := s.All(ctx)
	if err != nil {
		return nil, err
	}
	return func(image string) bool {
		return image != "" && (image == s.cfg.SandboxImage ||
			slices.ContainsFunc(all, func(b cp.Blueprint) bool { return b.Image == image }))
	}, nil
}

// Update salva uma versão nova e, se houver Dockerfile, constrói a
// imagem em segundo plano. Até ela ficar pronta, vale a versão anterior.
func (s *Service) Update(ctx context.Context, user cp.User, id string, req UpdateRequest) (cp.BlueprintVersion, []string, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	if err := cp.Authorize(user, cp.EditBlueprint, b.Resource()); err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	f, warnings, err := s.checkVersion(ctx, user, req)
	if err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	versions, err := s.store.ListBlueprintVersions(ctx, id)
	if err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	if len(versions) > 0 && versions[0].Version < req.BaseVersion || len(versions) == 0 && req.BaseVersion != 0 || editedAfter(versions, req.BaseVersion) {
		return cp.BlueprintVersion{}, nil, fmt.Errorf("%w: o blueprint mudou desde que você abriu; recarregue antes de salvar", cp.ErrConflict)
	}
	upkeep, err := s.store.Upkeep(ctx, id)
	if err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	e := edition{by: user, kind: cp.RunTest, reason: cp.RunByEdit, devcontainer: req.Devcontainer, dockerfile: req.Dockerfile, test: upkeep.Test}
	if e.test {
		if e.repo, err = s.repoOf(ctx, user, b, upkeep, req.TestRepo); err != nil {
			return cp.BlueprintVersion{}, nil, err
		}
	}
	if err := s.makeWay(ctx, id); err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	if len(versions) > 0 {
		e.after = versions[0].Version
	}
	v, _, blocked, err := s.publish(ctx, b, f, e)
	if err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	detail := "versão " + strconv.Itoa(v.Version)
	if v.Dockerfile != "" {
		detail += ", com Dockerfile"
	}
	s.sandboxes.Audit(ctx, user, "blueprint.update", id, detail)
	if blocked != "" {
		warnings = append(warnings, blocked)
	}
	return v, warnings, nil
}

// edition é uma versão a publicar: a que uma pessoa salvou ou a que a manutenção refaz.
type edition struct {
	by                       cp.User // empresta a conta e a vaga do teste
	kind, reason             string  // da rodada
	fixDigest                string
	devcontainer, dockerfile string
	test                     bool
	automatic                bool // com os mesmos arquivos da que vale
	repo                     trialRepo
	after                    int // a última versão que quem chama conferiu; se não é mais, há conflito
}

// publish grava a versão seguinte e a leva a valer: sem Dockerfile, na hora ou depois do
// teste; com um, depois de construída também. Quem chama já conferiu quem pode. blocked é
// por que as regras impedem a imagem escolhida.
func (s *Service) publish(ctx context.Context, b cp.Blueprint, f devcontainer.File, e edition) (v cp.BlueprintVersion, run cp.BlueprintRun, blocked string, err error) {
	if latest, err := s.latestVersion(ctx, b.ID); err != nil {
		return v, run, "", err
	} else if latest != e.after {
		return v, run, "", fmt.Errorf("%w: o blueprint mudou neste instante; recarregue antes de salvar", cp.ErrConflict)
	}
	author := e.by.Name
	if e.automatic {
		author = platform.Name
	}
	next := cp.BlueprintVersion{
		BlueprintID: b.ID, Version: e.after + 1, Devcontainer: e.devcontainer, Image: f.Image,
		Status: published(e.test), Author: author, NeedsTest: e.test, Automatic: e.automatic, CreatedAt: s.now().UTC(),
	}
	if !f.Build {
		if next.Proof, err = s.sealChoice(ctx, next, b.TeamID); err != nil {
			return v, run, "", err
		}
		if blocked, err = s.blocked(ctx, next, b.TeamID); err != nil {
			return v, run, "", err
		}
		if blocked != "" {
			next.Status = cp.VersionBlocked
		}
		run, err = s.publishChoice(ctx, e, next, b.TeamID)
		return next, run, blocked, err
	}
	builder, ok := s.prov.(provider.ImageBuilder)
	if !ok || !builder.CanBuild() {
		return v, run, "", fmt.Errorf("%w: esta instalação ainda não constrói imagens; use \"image\"", cp.ErrInvalidInput)
	}
	next.Dockerfile, next.Status = e.dockerfile, cp.VersionBuilding
	fresh := e.automatic
	if !fresh {
		if fresh, err = s.rebuilds(ctx, b, next); err != nil {
			return v, run, "", err
		}
	}
	next.Image = builder.ImageName(cp.BlueprintImageName(b.ID, next.Version, ids.Hex(4)))
	if run, err = s.createVersion(ctx, e, next); err != nil {
		return v, run, "", err
	}
	s.goBuild(ctx, builder, next, b.TeamID, fresh)
	return next, run, "", nil
}

// published é a situação da versão a que não falta mais nada: valer ou, com o teste
// ligado, ser testada.
func published(needsTest bool) string {
	if needsTest {
		return cp.VersionTesting
	}
	return cp.VersionReady
}

// createVersion grava a versão e, se ela precisa de um teste, a rodada dele.
func (s *Service) createVersion(ctx context.Context, e edition, v cp.BlueprintVersion) (cp.BlueprintRun, error) {
	if !v.NeedsTest {
		return cp.BlueprintRun{}, s.store.CreateBlueprintVersion(ctx, v)
	}
	run := cp.BlueprintRun{
		ID: ids.New("run-"), BlueprintID: v.BlueprintID, Kind: e.kind, Reason: e.reason, FixDigest: e.fixDigest, State: cp.RunQueued, Version: v.Version,
		ResponsibleID: e.by.ID, RepoURL: e.repo.url, RepoBranch: e.repo.branch, ConnectionID: e.repo.connectionID, CreatedAt: v.CreatedAt,
	}
	return run, s.startRun(ctx, run, &v)
}

// goBuild constrói a imagem em segundo plano; builds.stop a encerra antes do fim.
func (s *Service) goBuild(ctx context.Context, builder provider.ImageBuilder, v cp.BlueprintVersion, teamID string, fresh bool) {
	s.sandboxes.GoFrom(ctx, buildTimeout, func(ctx context.Context) {
		ctx, stop := s.builds.start(ctx, v.Image)
		defer stop()
		s.build(ctx, builder, v, teamID, fresh)
		s.wake()
	})
}

// rebuilds diz se a versão nova precisa refazer todos os passos. Com o cache, os mesmos
// arquivos dariam a mesma imagem, e o pacote que ganhou correção não seria baixado.
func (s *Service) rebuilds(ctx context.Context, b cp.Blueprint, v cp.BlueprintVersion) (bool, error) {
	versions, err := s.store.ListBlueprintVersions(ctx, v.BlueprintID)
	if err != nil {
		return false, err
	}
	if len(versions) > 0 && versions[0].Devcontainer == v.Devcontainer && versions[0].Dockerfile == v.Dockerfile {
		return true, nil
	}
	uses := []cp.ImageUse{b.ImageUse()} // a em vigor e, se for outra, a última construída
	if i := slices.IndexFunc(versions, func(v cp.BlueprintVersion) bool { return v.Dockerfile != "" && v.Status != cp.VersionFailed }); i >= 0 {
		uses = append(uses, versions[i].ImageUse(b.TeamID))
	}
	views, err := s.sandboxes.Images().Views(ctx, uses)
	return slices.ContainsFunc(views, func(v cp.ImageView) bool { return v.Own.Fixable+v.Excepted.Fixable > 0 }), err
}

// sealChoice assina a escolha de uma imagem que não sai de um Dockerfile da versão.
// Se outro blueprint a construiu, vale o conteúdo que já foi conferido nele.
func (s *Service) sealChoice(ctx context.Context, v cp.BlueprintVersion, teamID string) (cp.ImageProof, error) {
	use := v.ImageUse(teamID)
	if v.Image == "" {
		return cp.ImageProof{}, nil
	}
	if !cp.BuiltImage(v.Image) {
		return s.sandboxes.Images().Seal(ctx, use)
	}
	all, err := s.All(ctx)
	if err != nil {
		return cp.ImageProof{}, err
	}
	i := slices.IndexFunc(all, func(b cp.Blueprint) bool { return b.Image == v.Image })
	if i < 0 {
		return cp.ImageProof{}, fmt.Errorf("%w: nenhum blueprint em vigor usa a imagem %q, construída por esta instalação", cp.ErrInvalidInput, v.Image)
	}
	return s.sandboxes.Images().Reseal(ctx, all[i].ImageUse(), use)
}

// publishChoice grava a versão que usa uma imagem pronta. A construída aqui pode estar
// sendo apagada, porque o blueprint de onde ela vem trocou de versão: a escolha só vale
// depois de conferida, e até lá a versão anterior continua em vigor.
func (s *Service) publishChoice(ctx context.Context, e edition, v cp.BlueprintVersion, teamID string) (cp.BlueprintRun, error) {
	if !cp.BuiltImage(v.Image) {
		return s.createVersion(ctx, e, v)
	}
	status := v.Status
	v.Status = cp.VersionBuilding // já segura a imagem
	run, err := s.createVersion(ctx, e, v)
	if err != nil {
		return run, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	refused := s.confirm(ctx, v.ImageUse(teamID))
	if v.Status = status; refused != nil {
		v.Status, v.Log = cp.VersionFailed, "Erro: "+refused.Error()+"\n"
	}
	saved, err := s.store.SaveBuild(ctx, v)
	if err == nil && refused == nil && !saved {
		err = fmt.Errorf("%w: o blueprint mudou enquanto a imagem era conferida; tente de novo", cp.ErrConflict)
	}
	s.wake() // o teste dela esperava a conferência
	return run, errors.Join(refused, err)
}

// confirm diz se a imagem que acabou de ser reaproveitada ainda existe.
func (s *Service) confirm(ctx context.Context, use cp.ImageUse) error {
	err := s.sandboxes.Images().Confirm(ctx, use)
	var gone *cp.ImageError
	if errors.As(err, &gone) {
		return fmt.Errorf("%w: a imagem foi trocada por uma versão nova enquanto era copiada; tente de novo", cp.ErrConflict)
	}
	return err
}

// createCopy grava o blueprint que aproveita a imagem de outro. Se ela foi apagada nesse
// meio-tempo, ou se não dá para saber, desfaz: ele nunca abriria uma sandbox.
func (s *Service) createCopy(ctx context.Context, b cp.Blueprint) error {
	if err := s.store.CreateBlueprint(ctx, b); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	err := s.confirm(ctx, b.ImageUse())
	if err == nil {
		return nil
	}
	return errors.Join(err, s.store.DeleteBlueprint(ctx, b.ID))
}

// blocked diz por que as regras impedem a imagem escolhida; vazio, se não impedem.
func (s *Service) blocked(ctx context.Context, v cp.BlueprintVersion, teamID string) (string, error) {
	policy, err := s.sandboxes.PolicyFor(ctx, teamID)
	if err != nil {
		return "", err
	}
	_, err = s.sandboxes.Images().Resolve(ctx, v.ImageUse(teamID), policy.Rules)
	var refusal *cp.ImageError
	if errors.As(err, &refusal) && refusal.ByRules() {
		return refusal.Message, nil
	}
	return "", err
}

// reuse prepara o blueprint novo que aproveita a imagem de from.
func (s *Service) reuse(ctx context.Context, from cp.Blueprint, to *cp.Blueprint) (err error) {
	to.Proof, to.ImageSource = cp.ImageProof{}, ""
	if to.Image == "" {
		return nil
	}
	to.Proof, err = s.sandboxes.Images().Reseal(ctx, from.ImageUse(), to.ImageUse())
	return err
}

// latestVersion devolve o número da última versão; 0 se nunca foi editado. Um
// build em andamento precisa terminar antes de outra mudança.
func (s *Service) latestVersion(ctx context.Context, id string) (int, error) {
	versions, err := s.store.ListBlueprintVersions(ctx, id)
	if err != nil || len(versions) == 0 {
		return 0, err
	}
	switch versions[0].Status {
	case cp.VersionBuilding:
		return 0, fmt.Errorf("%w: a imagem da versão %d ainda está sendo construída", cp.ErrConflict, versions[0].Version)
	case cp.VersionScanning:
		return 0, fmt.Errorf("%w: a imagem da versão %d ainda está sendo verificada", cp.ErrConflict, versions[0].Version)
	case cp.VersionTesting:
		return 0, &TrialRunningError{versions[0].Version}
	}
	return versions[0].Version, nil
}

// inspectTimeout cobre a verificação da imagem, a da base e a espera por outras.
const inspectTimeout = 30 * time.Minute

// inspect põe em vigor a versão construída, depois de verificá-la se as regras impedem
// imagens, e diz se ela passou a valer. A que não se conseguiu decidir continua à
// espera: a rotina das imagens termina o trabalho, também depois de um reinício.
func (s *Service) inspect(ctx context.Context, v cp.BlueprintVersion, teamID string, save func(status string) bool) bool {
	// Contexto próprio: o build pode ter usado quase todo o prazo.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), inspectTimeout)
	defer cancel()
	policy, err := s.sandboxes.PolicyFor(ctx, teamID)
	waits := err != nil || policy.Blueprints.Blocks()
	status := published(v.NeedsTest)
	if waits {
		status = cp.VersionScanning
	}
	if !save(status) {
		return false
	}
	if err == nil {
		err = s.sandboxes.Images().Inspect(ctx, v.ImageUse(teamID), policy.Rules)
	}
	to := published(v.NeedsTest)
	var refusal *cp.ImageError
	if errors.As(err, &refusal) {
		to, err = cp.VersionBlocked, nil
	}
	moved := false
	if err == nil && waits {
		moved, err = s.store.SetVersionStatus(ctx, v.BlueprintID, v.Version, cp.VersionScanning, to)
	}
	if err != nil {
		s.log.WarnContext(ctx, "imagem de blueprint ainda não verificada", "blueprint", v.BlueprintID, "versao", v.Version, "erro", err)
		return !waits
	}
	if moved && refusal != nil {
		s.sandboxes.Audit(ctx, cp.User{ID: "platform", Name: "Plataforma"}, "blueprint.blocked", v.BlueprintID, "versão "+strconv.Itoa(v.Version)+": "+refusal.Message)
	}
	return to == cp.VersionReady
}

func (s *Service) build(ctx context.Context, builder provider.ImageBuilder, v cp.BlueprintVersion, teamID string, fresh bool) {
	save := func(status, log string) (bool, error) {
		// O resultado precisa ser gravado mesmo se o prazo do build acabou.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		done := v
		done.Status, done.Log = status, log
		saved, err := s.store.SaveBuild(ctx, done)
		if err != nil {
			s.log.ErrorContext(ctx, "falha ao gravar o build do blueprint", "blueprint", v.BlueprintID, "versao", v.Version, "erro", err)
		} else if !saved && status != cp.VersionBuilding { // cancelado, ou a versão saiu: ninguém mais acharia a imagem
			s.discard(ctx, v.Image)
		}
		return saved, err
	}
	log := &buildLog{now: s.now, save: func(text string) { _, _ = save(cp.VersionBuilding, text) }}
	proxyHost, goProxy := s.cfg.ProxyAddresses()
	built, err := builder.BuildImage(ctx, provider.BuildRequest{
		Tag: v.Image, Dockerfile: v.Dockerfile, Network: s.cfg.Network, Proxy: s.cfg.EgressProxy,
		NoProxy: proxyHost, GoProxy: goProxy, MemoryMB: buildMemoryMB, Base: s.cfg.SandboxImage, NoCache: fresh,
	}, log)
	if err == nil {
		v.Proof.Digest = built.Digest
		v.Proof, err = s.sandboxes.Images().Seal(ctx, v.ImageUse(teamID))
	}
	if err == nil { // a prova gravada já segura o conteúdo
		_, err = save(cp.VersionBuilding, log.text())
	}
	if err == nil { // ele podia estar sendo apagado com o nome de uma versão antiga
		err = s.sandboxes.Images().Confirm(context.WithoutCancel(ctx), v.ImageUse(teamID))
	}
	if err != nil {
		s.log.WarnContext(ctx, "imagem de blueprint não construída", "blueprint", v.BlueprintID, "versao", v.Version, "erro", err)
		_, _ = log.Write([]byte("\nErro: " + err.Error() + "\n"))
		_, _ = save(cp.VersionFailed, log.text())
		return
	}
	if err := s.sandboxes.Images().KeepBase(ctx, built.Base, built.BaseDigest); err != nil {
		s.log.WarnContext(ctx, "imagem base não guardada para verificar", "erro", err)
	}
	if !s.inspect(ctx, v, teamID, func(status string) bool {
		saved, _ := save(status, log.text())
		return saved
	}) {
		return
	}
	// Contexto próprio: o build pode ter usado quase todo o prazo.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	versions, err := s.store.ListBlueprintVersions(cleanup, v.BlueprintID)
	if err != nil {
		s.log.WarnContext(ctx, "imagens antigas não verificadas", "blueprint", v.BlueprintID, "erro", err)
		return
	}
	s.pruneImages(cleanup, versions)
}

// pruneImages apaga as imagens construídas para essas versões que nada usa mais.
// Cópias e blueprints salvos reaproveitam a imagem do de origem, e uma sandbox segura a
// dela: a que fica sai numa próxima vez, ou na limpeza das imagens.
func (s *Service) pruneImages(ctx context.Context, versions []cp.BlueprintVersion) {
	var images []string
	for _, v := range versions {
		if v.Dockerfile != "" {
			images = append(images, v.Image)
		}
	}
	s.discard(ctx, images...)
}

// discard apaga as imagens que nada usa.
func (s *Service) discard(ctx context.Context, images ...string) {
	for i, err := range s.sandboxes.Images().Discard(ctx, images) {
		if err != nil && !errors.Is(err, provider.ErrInUse) {
			s.log.WarnContext(ctx, "imagem não removida", "imagem", images[i], "erro", err)
		}
	}
}

// buildLog acumula o fim da saída do build e a grava de tempos em tempos.
type buildLog struct {
	mu   sync.Mutex
	data []byte
	last time.Time
	now  func() time.Time
	save func(text string)
}

func (l *buildLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.data = append(l.data, p...)
	if extra := len(l.data) - buildLogLimit; extra > 0 {
		l.data = append(l.data[:0], l.data[extra:]...)
	}
	if now := l.now(); now.Sub(l.last) >= buildLogEvery {
		l.last = now
		l.save(cleanLog(l.data))
	}
	return len(p), nil
}

func (l *buildLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return cleanLog(l.data)
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// cleanLog tira cores e caracteres de controle, que o banco e a tela não aceitam, e esconde
// as credenciais de formato conhecido.
func cleanLog(data []byte) string {
	text := ansiPattern.ReplaceAllString(strings.ToValidUTF8(string(data), ""), "")
	return logging.Redact(strings.Map(func(r rune) rune {
		if cp.HiddenRune(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, text))
}

// Restore descarta as edições e volta ao blueprint original.
func (s *Service) Restore(ctx context.Context, user cp.User, id string) error {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return err
	}
	if err := cp.Authorize(user, cp.EditBlueprint, b.Resource()); err != nil {
		return err
	}
	if err := s.makeWay(ctx, id); err != nil {
		return err
	}
	if _, err := s.latestVersion(ctx, id); err != nil {
		return err
	}
	if err := s.dropVersions(ctx, id); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.restore", id, "")
	return nil
}

// dropVersions apaga as edições do blueprint e as imagens delas.
func (s *Service) dropVersions(ctx context.Context, id string) error {
	versions, err := s.store.ListBlueprintVersions(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteBlueprintVersions(ctx, id); err != nil {
		return err
	}
	for _, v := range versions {
		s.builds.stop(v.Image)
	}
	s.pruneImages(ctx, versions)
	return nil
}

// Duplicate cria uma cópia que a pessoa pode editar.
func (s *Service) Duplicate(ctx context.Context, user cp.User, id string) (cp.Blueprint, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return cp.Blueprint{}, err
	}
	if err := cp.CheckOperator(user); err != nil {
		return cp.Blueprint{}, err
	}
	original, from := b, b.TemplateVolume
	const mark = " (cópia)"
	name := []rune(b.Name)
	b.Name = strings.TrimSpace(string(name[:min(len(name), maxBlueprintName-utf8.RuneCountInString(mark))])) + mark
	b.ID, b.Version, b.Source, b.CreatedBy, b.CreatedAt = ids.New("bp-"), 0, cp.BlueprintSnapshot, user.ID, s.now().UTC()
	// Duplicar é como a pessoa compartilha o que o agente preparou só para ela.
	// O que é de um time continua nele: o workspace não é só de quem duplica.
	b.OriginTeam = b.Origin()
	team := copyTeam(user, b.OriginTeam)
	if b.Repo != "" { // sai de só da pessoa: o repositório ainda precisa estar liberado
		use := cp.RepoUse{OwnerID: user.ID, TeamID: team, RepoURL: "https://" + b.Repo}
		if err := s.sandboxes.Accounts().CheckRepo(ctx, use); err != nil {
			return cp.Blueprint{}, err
		}
	}
	b.TeamID, b.Private, b.Repo = team, b.OriginTeam != "", ""
	if err := s.reuse(ctx, original, &b); err != nil {
		return cp.Blueprint{}, err
	}
	if from != "" {
		b.TemplateVolume = TemplateVolume(b.ID)
		if err := s.prov.CopyVolume(ctx, s.cfg.SandboxImage, from, b.TemplateVolume); err != nil {
			cp.DropVolume(ctx, s.prov, s.log, b.TemplateVolume)
			if errors.Is(err, provider.ErrVolumeMissing) {
				return cp.Blueprint{}, fmt.Errorf("%w: o workspace deste blueprint não existe mais", cp.ErrConflict)
			}
			return cp.Blueprint{}, fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	}
	b.Network, err = s.sandboxes.Network().CopyList(ctx, id, nil)
	if err == nil {
		err = s.createCopy(ctx, b)
	}
	if err != nil {
		cp.DropVolume(ctx, s.prov, s.log, b.TemplateVolume)
		return cp.Blueprint{}, err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.duplicate", b.ID, "origem="+id)
	return b, nil
}
