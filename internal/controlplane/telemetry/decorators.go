package telemetry

import (
	"context"
	"errors"
	"io"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/protocol"
)

// vaultError e providerError dizem de onde veio a falha de uma operação de
// sandbox, sem mudar a mensagem nem o que errors.Is reconhece.
type vaultError struct{ error }

func (e *vaultError) Unwrap() error { return e.error }

type providerError struct{ error }

func (e *providerError) Unwrap() error { return e.error }

// KV mede as chamadas ao cofre.
func (t *Telemetry) KV(inner secrets.KV) secrets.KV { return &kv{inner, t} }

type kv struct {
	inner secrets.KV
	t     *Telemetry
}

func (k *kv) done(operation string, err error) error {
	if err == nil {
		k.t.vault.Inc(operation, resultOK)
		return nil
	}
	if !errors.Is(err, context.Canceled) { // quem pediu desistiu
		k.t.vault.Inc(operation, resultError)
	}
	return &vaultError{err}
}

func (k *kv) Read(ctx context.Context, path string) (map[string]string, error) {
	data, err := k.inner.Read(ctx, path)
	return data, k.done("read", err)
}

func (k *kv) Write(ctx context.Context, path string, data map[string]string) error {
	return k.done("write", k.inner.Write(ctx, path, data))
}

func (k *kv) Create(ctx context.Context, path string, data map[string]string) (bool, error) {
	created, err := k.inner.Create(ctx, path, data)
	return created, k.done("write", err)
}

func (k *kv) Delete(ctx context.Context, path string) error {
	return k.done("delete", k.inner.Delete(ctx, path))
}

// Provider mede as chamadas a quem roda as sandboxes. O resultado constrói
// imagens se o original construir: o domínio pergunta isso pelo tipo.
func (t *Telemetry) Provider(inner provider.Provider) provider.Provider {
	p := &prov{inner, t}
	if builder, ok := inner.(provider.ImageBuilder); ok {
		scanner, _ := inner.(provider.ImageScanner)
		compactor, _ := inner.(provider.RegistryCompactor)
		return &buildingProv{p, builder, scanner, compactor}
	}
	return p
}

type prov struct {
	inner provider.Provider
	t     *Telemetry
}

func (p *prov) done(operation string, err error) error {
	if err == nil {
		p.t.providers.Inc(operation, resultOK)
		return nil
	}
	result := resultError
	for _, expected := range []error{provider.ErrNotFound, provider.ErrInUse, provider.ErrDockerUnavailable, provider.ErrCredentialsFound, provider.ErrNoSpace, provider.ErrVolumeMissing, provider.ErrVolumeDoubt, provider.ErrRemoving, provider.ErrNameTaken, provider.ErrRegistryBusy, context.Canceled} {
		if errors.Is(err, expected) {
			result = resultRefused
		}
	}
	p.t.providers.Inc(operation, result)
	return &providerError{err}
}

func (p *prov) Create(ctx context.Context, spec provider.Spec) (string, error) {
	ref, err := p.inner.Create(ctx, spec)
	return ref, p.done("create", err)
}

func (p *prov) Recreate(ctx context.Context, spec provider.Spec) (string, error) {
	ref, err := p.inner.Recreate(ctx, spec)
	return ref, p.done("recreate", err)
}

func (p *prov) Find(ctx context.Context, sandboxID string) (string, error) {
	ref, err := p.inner.Find(ctx, sandboxID)
	return ref, p.done("find", err)
}

func (p *prov) Start(ctx context.Context, ref string, size provider.Size) error {
	return p.done("start", p.inner.Start(ctx, ref, size))
}

func (p *prov) Stop(ctx context.Context, ref string) error {
	return p.done("stop", p.inner.Stop(ctx, ref))
}

func (p *prov) Delete(ctx context.Context, ref string) error {
	return p.done("delete", p.inner.Delete(ctx, ref))
}

func (p *prov) DeleteVolume(ctx context.Context, name string) error {
	return p.done("delete_volume", p.inner.DeleteVolume(ctx, name))
}

func (p *prov) VolumeExists(ctx context.Context, name string) (bool, error) {
	found, err := p.inner.VolumeExists(ctx, name)
	return found, p.done("volume_exists", err)
}

func (p *prov) Stopped(ctx context.Context, ref string) (bool, error) {
	stopped, err := p.inner.Stopped(ctx, ref)
	return stopped, p.done("stopped", err)
}

func (p *prov) Running(ctx context.Context, ref string) (bool, error) {
	running, err := p.inner.Running(ctx, ref)
	return running, p.done("running", err)
}

func (p *prov) InstantCopy() bool { return p.inner.InstantCopy() }

func (p *prov) CopyVolume(ctx context.Context, image, from, to string) error {
	return p.done("copy_volume", p.inner.CopyVolume(ctx, image, from, to))
}

func (p *prov) SnapshotVolume(ctx context.Context, image, from, to string) error {
	return p.done("snapshot_volume", p.inner.SnapshotVolume(ctx, image, from, to))
}

func (p *prov) VolumeSize(ctx context.Context, image, name string) (int64, error) {
	size, err := p.inner.VolumeSize(ctx, image, name)
	return size, p.done("volume_size", err)
}

func (p *prov) SavedLogins(ctx context.Context, image, volume string) ([]protocol.SavedLogin, error) {
	logins, err := p.inner.SavedLogins(ctx, image, volume)
	return logins, p.done("saved_logins", err)
}

func (p *prov) EraseLogin(ctx context.Context, image, volume string, login protocol.SavedLogin) error {
	return p.done("erase_login", p.inner.EraseLogin(ctx, image, volume, login))
}

// Endpoints diz de quem é cada endereço, se o provider souber.
func (p *prov) Endpoints(ctx context.Context, network string) ([]provider.Endpoint, error) {
	finder, ok := p.inner.(provider.CallerFinder)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	list, err := finder.Endpoints(ctx, network)
	return list, p.done("endpoints", err)
}

type buildingProv struct {
	*prov
	builder provider.ImageBuilder
	scanner provider.ImageScanner // nil se o provider não verifica
	// compactor é nil se apagar uma imagem já devolve o disco.
	compactor provider.RegistryCompactor
}

func (p *buildingProv) CanBuild() bool { return p.builder.CanBuild() }

func (p *buildingProv) ImageName(name string) string { return p.builder.ImageName(name) }

func (p *buildingProv) BuildImage(ctx context.Context, req provider.BuildRequest, log io.Writer) (provider.Built, error) {
	built, err := p.builder.BuildImage(ctx, req, log)
	return built, p.done("build_image", err)
}

func (p *buildingProv) ResolveImage(ctx context.Context, image string) (string, error) {
	digest, err := p.builder.ResolveImage(ctx, image)
	return digest, p.done("resolve_image", err)
}

func (p *buildingProv) ImageRef(image, digest string) string {
	return p.builder.ImageRef(image, digest)
}

func (p *buildingProv) RemoveImage(ctx context.Context, tag string) error {
	return p.done("remove_image", p.builder.RemoveImage(ctx, tag))
}

func (p *buildingProv) ListImages(ctx context.Context) ([]provider.StoredImage, error) {
	list, err := p.builder.ListImages(ctx)
	return list, p.done("list_images", err)
}

func (p *buildingProv) OnRegistry() bool { return p.compactor != nil && p.compactor.OnRegistry() }

func (p *buildingProv) CanCompact() bool { return p.compactor != nil && p.compactor.CanCompact() }

func (p *buildingProv) CompactRegistry(ctx context.Context, stopping func() error) error {
	return p.done("compact_registry", p.compactor.CompactRegistry(ctx, stopping))
}

func (p *buildingProv) StartRegistry(ctx context.Context) error {
	return p.done("start_registry", p.compactor.StartRegistry(ctx))
}

func (p *buildingProv) HasLayer(ctx context.Context, image, layer string) (bool, error) {
	found, err := p.compactor.HasLayer(ctx, image, layer)
	return found, p.done("has_layer", err)
}

func (p *buildingProv) CanScan() bool { return p.scanner != nil && p.scanner.CanScan() }

func (p *buildingProv) ScanImage(ctx context.Context, ref string) (provider.ScanReport, error) {
	report, err := p.scanner.ScanImage(ctx, ref)
	return report, p.done("scan_image", err)
}

func (p *buildingProv) UpdateScanDB(ctx context.Context) (time.Time, error) {
	at, err := p.scanner.UpdateScanDB(ctx)
	return at, p.done("update_scan_db", err)
}

// AutomationStore acompanha as rotinas da automação pela primeira leitura de
// cada rodada: se ela para de acontecer, a rotina parou.
func (t *Telemetry) AutomationStore(inner automation.Store) automation.Store {
	return &automationStore{inner, t}
}

type automationStore struct {
	automation.Store
	t *Telemetry
}

func (s *automationStore) DueSchedules(ctx context.Context, now time.Time) ([]cp.Trigger, error) {
	due, err := s.Store.DueSchedules(ctx, now)
	s.round(ctx, routineSchedules, err)
	return due, err
}

func (s *automationStore) DoneTasks(ctx context.Context) ([]cp.Task, error) {
	tasks, err := s.Store.DoneTasks(ctx)
	s.round(ctx, routineDoneTasks, err)
	return tasks, err
}

func (s *automationStore) round(ctx context.Context, routine string, err error) {
	if ctx.Err() == nil { // o desligamento não é falha
		s.t.Routine(routine, err)
	}
}
