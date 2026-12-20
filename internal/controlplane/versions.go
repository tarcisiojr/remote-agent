package controlplane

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

	"remote-agents/internal/controlplane/devcontainer"
	"remote-agents/internal/controlplane/provider"
)

const (
	minBlueprintMemoryMB = 512
	maxBlueprintMemoryMB = 16384
	maxBlueprintCPUs     = 16
	minBlueprintDiskGB   = 5
	maxBlueprintDiskGB   = 100
	maxBlueprintFile     = 24 << 10
	maxVersionsShown     = 20

	buildTimeout  = 30 * time.Minute
	buildMemoryMB = 4096
	buildLogLimit = 64 << 10
	buildLogEvery = 2 * time.Second
)

// UpdateBlueprintRequest é uma edição de blueprint.
type UpdateBlueprintRequest struct {
	Devcontainer string `json:"devcontainer"`
	Dockerfile   string `json:"dockerfile"`
	// BaseVersion é a versão aberta no editor: se outra pessoa salvou antes,
	// a edição é recusada em vez de passar por cima.
	BaseVersion int `json:"baseVersion"`
}

// BlueprintDetail é um blueprint com os arquivos que o definem.
type BlueprintDetail struct {
	Blueprint
	Devcontainer string `json:"devcontainer"`
	Dockerfile   string `json:"dockerfile"`
	// LatestVersion é a última salva, que pode não estar em vigor (Version).
	LatestVersion int                `json:"latestVersion"`
	Versions      []BlueprintVersion `json:"versions"`
	Editable      bool               `json:"editable"`
	CanBuild      bool               `json:"canBuild"`
	BaseImage     string             `json:"baseImage"`
}

func editable(b Blueprint, user User) bool {
	return user.IsAdmin() || (b.Source == BlueprintSnapshot && b.CreatedBy == user.ID)
}

// applyVersion sobrepõe ao blueprint a edição em vigor.
func applyVersion(b Blueprint, v BlueprintVersion) (Blueprint, error) {
	f, _, err := devcontainer.Parse([]byte(v.Devcontainer))
	if err != nil {
		return b, err
	}
	b.Name, b.Description, b.Image, b.Version = f.Name, f.Description, v.Image, v.Version
	b.Context, b.Setup, b.MemoryMB, b.CPUs, b.DiskGB, b.Docker = f.Instructions, f.Setup, f.MemoryMB, f.CPUs, f.DiskGB, f.Docker
	if f.Agent != "" {
		b.SessionInit = f.Agent
	}
	return b, nil
}

// findBlueprint é como blueprint, mas com ErrNotFound: o id é o próprio recurso.
func (s *Service) findBlueprint(ctx context.Context, user User, id string) (Blueprint, error) {
	b, err := s.userBlueprint(ctx, user, id)
	if errors.Is(err, ErrInvalidInput) {
		err = ErrNotFound
	}
	return b, err
}

// BlueprintDetail devolve o blueprint com os arquivos da última versão salva,
// mesmo que ela tenha falhado: é ela que se corrige.
func (s *Service) BlueprintDetail(ctx context.Context, user User, id string) (BlueprintDetail, error) {
	b, err := s.findBlueprint(ctx, user, id)
	if err != nil {
		return BlueprintDetail{}, err
	}
	versions, err := s.store.ListBlueprintVersions(ctx, id)
	if err != nil {
		return BlueprintDetail{}, err
	}
	_, canBuild := s.prov.(provider.ImageBuilder)
	d := BlueprintDetail{
		Blueprint: b, Devcontainer: s.render(b), Versions: versions[:min(len(versions), maxVersionsShown)],
		Editable: editable(b, user), CanBuild: canBuild, BaseImage: s.cfg.SandboxImage,
	}
	if len(versions) > 0 {
		d.Devcontainer, d.Dockerfile, d.LatestVersion = versions[0].Devcontainer, versions[0].Dockerfile, versions[0].Version
		for i := 1; i < len(d.Versions); i++ {
			d.Versions[i].Log = "" // só o da última interessa
		}
	}
	return d, nil
}

func (s *Service) render(b Blueprint) string {
	image := b.Image
	if image == s.cfg.SandboxImage {
		image = ""
	}
	return devcontainer.Render(devcontainer.File{
		Name: b.Name, Description: b.Description, Image: image, Setup: b.Setup, MemoryMB: b.MemoryMB, CPUs: b.CPUs, DiskGB: b.DiskGB, Docker: b.Docker,
		Agent: b.SessionInit, Instructions: b.Context,
	})
}

// checkVersion valida a edição e devolve os avisos e o conteúdo lido.
func (s *Service) checkVersion(ctx context.Context, user User, req UpdateBlueprintRequest) (devcontainer.File, []string, error) {
	invalid := func(format string, args ...any) (devcontainer.File, []string, error) {
		return devcontainer.File{}, nil, fmt.Errorf("%w: "+format, append([]any{ErrInvalidInput}, args...)...)
	}
	if len(req.Devcontainer) > maxBlueprintFile || len(req.Dockerfile) > maxBlueprintFile {
		return invalid("cada arquivo pode ter até %d KB", maxBlueprintFile>>10)
	}
	f, warnings, err := devcontainer.Parse([]byte(req.Devcontainer))
	if err != nil {
		return invalid("%v", err)
	}
	if strings.ContainsFunc(req.Devcontainer+req.Dockerfile, hiddenRune) {
		return invalid("os arquivos têm caracteres invisíveis ou de controle")
	}
	if err := validateBlueprintText(f.Name, f.Description, f.Instructions, f.Setup); err != nil {
		return devcontainer.File{}, nil, err
	}
	if f.CPUs > maxBlueprintCPUs {
		return invalid("o blueprint pode pedir até %d processadores", maxBlueprintCPUs)
	}
	if f.DiskGB != 0 && (f.DiskGB < minBlueprintDiskGB || f.DiskGB > maxBlueprintDiskGB) {
		return invalid("o disco precisa ficar entre %d e %d GB", minBlueprintDiskGB, maxBlueprintDiskGB)
	}
	if f.MemoryMB != 0 && (f.MemoryMB < minBlueprintMemoryMB || f.MemoryMB > maxBlueprintMemoryMB) {
		return invalid("a memória precisa ficar entre %d MB e %d GB", minBlueprintMemoryMB, maxBlueprintMemoryMB>>10)
	}
	// Só agentes do catálogo: um texto livre aqui abriria um shell na sandbox.
	if f.Agent != "" && !slices.ContainsFunc(s.builtin, func(b Blueprint) bool { return b.SessionInit == f.Agent }) {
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
func (s *Service) imagePolicy(ctx context.Context, user User) (func(string) bool, error) {
	if user.IsAdmin() {
		return func(image string) bool { return !strings.Contains(image, "$") }, nil
	}
	all, err := s.Blueprints(ctx)
	if err != nil {
		return nil, err
	}
	return func(image string) bool {
		return image != "" && (image == s.cfg.SandboxImage ||
			slices.ContainsFunc(all, func(b Blueprint) bool { return b.Image == image }))
	}, nil
}

// UpdateBlueprint salva uma versão nova e, se houver Dockerfile, constrói a
// imagem em segundo plano. Até ela ficar pronta, vale a versão anterior.
func (s *Service) UpdateBlueprint(ctx context.Context, user User, id string, req UpdateBlueprintRequest) (BlueprintVersion, []string, error) {
	b, err := s.findBlueprint(ctx, user, id)
	if err != nil {
		return BlueprintVersion{}, nil, err
	}
	if !editable(b, user) {
		return BlueprintVersion{}, nil, ErrForbidden
	}
	f, warnings, err := s.checkVersion(ctx, user, req)
	if err != nil {
		return BlueprintVersion{}, nil, err
	}
	latest, err := s.latestVersion(ctx, id)
	if err != nil {
		return BlueprintVersion{}, nil, err
	}
	if latest != req.BaseVersion {
		return BlueprintVersion{}, nil, fmt.Errorf("%w: o blueprint mudou desde que você abriu; recarregue antes de salvar", ErrConflict)
	}
	v := BlueprintVersion{
		BlueprintID: id, Version: latest + 1, Devcontainer: req.Devcontainer, Image: f.Image,
		Status: VersionReady, Author: user.Name, CreatedAt: s.now().UTC(),
	}
	if !f.Build {
		if err := s.store.CreateBlueprintVersion(ctx, v); err != nil {
			return BlueprintVersion{}, nil, err
		}
		s.Audit(ctx, user, "blueprint.update", id, "versão "+strconv.Itoa(v.Version))
		return v, warnings, nil
	}
	builder, ok := s.prov.(provider.ImageBuilder)
	if !ok {
		return BlueprintVersion{}, nil, fmt.Errorf("%w: esta instalação ainda não constrói imagens; use \"image\"", ErrInvalidInput)
	}
	suffix, err := randomHex(4) // evita reusar a imagem de um blueprint restaurado
	if err != nil {
		return BlueprintVersion{}, nil, err
	}
	v.Dockerfile, v.Status = req.Dockerfile, VersionBuilding
	v.Image = fmt.Sprintf("remote-agents/blueprint-%s:%d-%s", id, v.Version, suffix)
	if err := s.store.CreateBlueprintVersion(ctx, v); err != nil {
		return BlueprintVersion{}, nil, err
	}
	s.Audit(ctx, user, "blueprint.update", id, "versão "+strconv.Itoa(v.Version)+", com Dockerfile")
	s.asyncFor(buildTimeout, func(ctx context.Context) { s.build(ctx, builder, v) })
	return v, warnings, nil
}

// latestVersion devolve o número da última versão; 0 se nunca foi editado. Um
// build em andamento precisa terminar antes de outra mudança.
func (s *Service) latestVersion(ctx context.Context, id string) (int, error) {
	versions, err := s.store.ListBlueprintVersions(ctx, id)
	if err != nil || len(versions) == 0 {
		return 0, err
	}
	if versions[0].Status == VersionBuilding {
		return 0, fmt.Errorf("%w: a imagem da versão %d ainda está sendo construída", ErrConflict, versions[0].Version)
	}
	return versions[0].Version, nil
}

func (s *Service) build(ctx context.Context, builder provider.ImageBuilder, v BlueprintVersion) {
	save := func(status, log string) {
		// O resultado precisa ser gravado mesmo se o prazo do build acabou.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.store.UpdateBlueprintVersion(ctx, v.BlueprintID, v.Version, status, log); err != nil {
			s.log.Error("falha ao gravar o build do blueprint", "blueprint", v.BlueprintID, "versao", v.Version, "erro", err)
		}
	}
	log := &buildLog{now: s.now, save: func(text string) { save(VersionBuilding, text) }}
	proxyHost, goProxy := s.proxyAddresses()
	err := builder.BuildImage(ctx, provider.BuildRequest{
		Tag: v.Image, Dockerfile: v.Dockerfile, Network: s.cfg.Network, Proxy: s.cfg.EgressProxy,
		NoProxy: proxyHost, GoProxy: goProxy, MemoryMB: buildMemoryMB,
	}, log)
	if err != nil {
		s.log.Warn("imagem de blueprint não construída", "blueprint", v.BlueprintID, "versao", v.Version, "erro", err)
		_, _ = log.Write([]byte("\nErro: " + err.Error() + "\n"))
		save(VersionFailed, log.text())
		return
	}
	save(VersionReady, log.text())
	// Contexto próprio: o build pode ter usado quase todo o prazo.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	versions, err := s.store.ListBlueprintVersions(cleanup, v.BlueprintID)
	if err != nil {
		s.log.Warn("imagens antigas não verificadas", "blueprint", v.BlueprintID, "erro", err)
		return
	}
	s.pruneImages(cleanup, versions)
}

// pruneImages apaga as imagens construídas para essas versões que nenhum
// blueprint usa mais. Cópias e blueprints salvos reaproveitam a imagem do de
// origem. Sandboxes existentes não são afetadas: conforme o armazenamento, o
// Docker recusa a remoção (ErrInUse) ou guarda o conteúdo até o container sair.
func (s *Service) pruneImages(ctx context.Context, versions []BlueprintVersion) {
	builder, ok := s.prov.(provider.ImageBuilder)
	if !ok {
		return
	}
	current, err := s.Blueprints(ctx)
	if err == nil {
		var saved []Blueprint // sem edições: é ao que "restaurar original" volta
		saved, err = s.store.ListBlueprints(ctx)
		current = append(current, saved...)
	}
	if err != nil {
		s.log.Warn("imagens antigas não verificadas", "erro", err)
		return
	}
	for _, v := range versions {
		if v.Dockerfile == "" || v.Status == VersionBuilding ||
			slices.ContainsFunc(current, func(b Blueprint) bool { return b.Image == v.Image }) {
			continue
		}
		err := builder.RemoveImage(ctx, v.Image)
		if err != nil && !errors.Is(err, provider.ErrNotFound) && !errors.Is(err, provider.ErrInUse) {
			s.log.Warn("imagem antiga não removida", "imagem", v.Image, "erro", err)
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

// cleanLog tira cores e caracteres de controle, que o banco e a tela não aceitam.
func cleanLog(data []byte) string {
	text := ansiPattern.ReplaceAllString(strings.ToValidUTF8(string(data), ""), "")
	return strings.Map(func(r rune) rune {
		if hiddenRune(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, text)
}

// RestoreBlueprint descarta as edições e volta ao blueprint original.
func (s *Service) RestoreBlueprint(ctx context.Context, user User, id string) error {
	b, err := s.findBlueprint(ctx, user, id)
	if err != nil {
		return err
	}
	if !editable(b, user) {
		return ErrForbidden
	}
	if _, err := s.latestVersion(ctx, id); err != nil {
		return err
	}
	if err := s.dropVersions(ctx, id); err != nil {
		return err
	}
	s.Audit(ctx, user, "blueprint.restore", id, "")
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
	s.pruneImages(ctx, versions)
	return nil
}

// DuplicateBlueprint cria uma cópia que a pessoa pode editar.
func (s *Service) DuplicateBlueprint(ctx context.Context, user User, id string) (Blueprint, error) {
	b, err := s.findBlueprint(ctx, user, id)
	if err != nil {
		return Blueprint{}, err
	}
	suffix, err := randomHex(4)
	if err != nil {
		return Blueprint{}, err
	}
	from := b.TemplateVolume
	const mark = " (cópia)"
	name := []rune(b.Name)
	b.Name = strings.TrimSpace(string(name[:min(len(name), maxBlueprintName-utf8.RuneCountInString(mark))])) + mark
	b.ID, b.Version, b.Source, b.CreatedBy, b.CreatedAt = "bp-"+suffix, 0, BlueprintSnapshot, user.ID, s.now().UTC()
	// Duplicar é como a pessoa compartilha o que o agente preparou só para ela.
	b.Private, b.Repo = false, ""
	if from != "" {
		b.TemplateVolume = TemplateVolume(b.ID)
		if err := s.prov.CopyVolume(ctx, s.cfg.SandboxImage, from, b.TemplateVolume); err != nil {
			s.dropTemplate(ctx, b.TemplateVolume)
			return Blueprint{}, fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	}
	if err := s.store.CreateBlueprint(ctx, b); err != nil {
		s.dropTemplate(ctx, b.TemplateVolume)
		return Blueprint{}, err
	}
	s.Audit(ctx, user, "blueprint.duplicate", b.ID, "origem="+id)
	return b, nil
}
