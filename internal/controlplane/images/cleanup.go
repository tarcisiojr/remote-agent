package images

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

const (
	// sweepEvery é o intervalo entre as listas, e sweepRetry, o depois de uma que falhou.
	sweepEvery = 24 * time.Hour
	sweepRetry = time.Hour
	// sweepBatch é quantas imagens uma passada apaga.
	sweepBatch = 50
	// auditNames é quantas imagens a auditoria cita pelo nome.
	auditNames = 20
)

// errInUse recusa apagar uma imagem que voltou a ter uso.
var errInUse = fmt.Errorf("%w: algo ainda usa esta imagem", cp.ErrConflict)

// Clean faz o que estiver na hora: religar o registry, listar, apagar e recuperar o disco.
func (s *Service) Clean(ctx context.Context) error {
	s.cleaning.Lock()
	defer s.cleaning.Unlock()
	builder, ok := s.builder()
	if !ok {
		return nil
	}
	c, err := s.Store.ImageCleanup(ctx)
	if err != nil {
		return err
	}
	if c.StoppedAt != nil { // antes de tudo: sem ele, nenhuma sandbox nova abre
		if c, err = s.restartRegistry(ctx, builder); err != nil {
			return err
		}
	}
	var failed []error
	if s.sweepDue(c) {
		failed = append(failed, s.sweep(ctx, builder))
	}
	if c, err = s.Store.ImageCleanup(ctx); err == nil && s.compactDue(c) {
		err = s.compact(ctx, builder)
	}
	return errors.Join(append(failed, err, s.measureLeftovers(ctx))...)
}

func (s *Service) sweepDue(c cp.ImageCleanup) bool {
	if c.Mode == cp.CleanupOff {
		return false
	}
	if c.LastError != "" {
		return s.now().Sub(s.tried) >= sweepRetry
	}
	return c.LastRunAt == nil || s.now().Sub(*c.LastRunAt) >= sweepEvery
}

// sweep refaz a lista e, no modo de apagar, tira o que está nela há tempo bastante.
func (s *Service) sweep(ctx context.Context, builder provider.ImageBuilder) error {
	s.tried = s.now()
	at := s.now().UTC()
	found, err := s.findLeftovers(ctx, builder)
	if err == nil {
		err = s.Store.SyncImageLeftovers(ctx, found, at)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, saved := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		switch {
		case c.Mode == cp.CleanupOff: // desligada durante a leitura: a lista é apagada ao ligar
		case err != nil:
			c.LastError = shortError(err)
		default:
			c.LastRunAt, c.LastError = &at, ""
		}
		return nil
	})
	if err = errors.Join(err, saved); err != nil {
		return fmt.Errorf("listando as imagens sem uso: %w", err)
	}
	return s.deleteOld(ctx, builder)
}

func shortError(err error) string {
	const limit = 300
	text := []rune(err.Error())
	return string(text[:min(len(text), limit)])
}

// findLeftovers são as imagens construídas aqui que nada usa. Um nome que a plataforma
// não reconhece não entra: o registry pode guardar outras coisas.
func (s *Service) findLeftovers(ctx context.Context, builder provider.ImageBuilder) ([]cp.ImageLeftover, error) {
	stored, err := builder.ListImages(ctx)
	if err != nil {
		return nil, err
	}
	// Depois da lista: o que passou a ser usado durante a leitura dela já conta.
	u, err := s.inUse(ctx, builder)
	if err != nil {
		return nil, err
	}
	agents, err := s.agentIDs(ctx)
	if err != nil {
		return nil, err
	}
	var out []cp.ImageLeftover
	var free []provider.StoredImage
	taken := map[string]bool{} // as partes que ficam, ou já contadas em outra
	for _, image := range stored {
		ours := cp.IsBlueprintImage(image.Name) || slices.ContainsFunc(agents, func(id string) bool { return cp.IsAgentImage(image.Name, id) })
		if ours && !image.InUse && !u.holds(image.Name, image.Digest) {
			free = append(free, image)
			continue
		}
		for layer := range image.Layers {
			taken[layer] = true
		}
	}
	for _, image := range free {
		l := cp.ImageLeftover{Ref: image.Name, Digest: image.Digest}
		for layer, size := range image.Layers {
			if !taken[layer] {
				taken[layer] = true
				l.Bytes += size
				l.Layer = layer
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// agentIDs são os agentes que a organização cadastrou, com os apagados cuja imagem uma
// sandbox ainda segurava.
func (s *Service) agentIDs(ctx context.Context) ([]string, error) {
	agents, err := s.Store.CustomAgents(ctx)
	if err != nil {
		return nil, err
	}
	left, err := s.Store.AgentLeftovers(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, a := range agents {
		ids = append(ids, a.ID)
	}
	for _, image := range left {
		if id, ok := cp.AgentOfImage(image); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// deleteOld apaga as imagens que estão na lista há cp.CleanupWait. Entre uma e outra, o
// modo é lido de novo: desligar para na hora.
func (s *Service) deleteOld(ctx context.Context, builder provider.ImageBuilder) error {
	list, err := s.Store.ImageLeftovers(ctx)
	if err != nil {
		return err
	}
	var gone []cp.ImageLeftover
	for _, l := range list {
		if len(gone) == sweepBatch || s.now().Before(deletesAt(list, l)) {
			continue
		}
		c, stop := s.Store.ImageCleanup(ctx)
		if stop != nil || c.Mode != cp.CleanupDelete {
			err = stop
			break
		}
		removed, failure := s.remove(ctx, builder, l)
		if removed {
			gone = append(gone, l)
		}
		if failure != nil && !errors.Is(failure, provider.ErrInUse) {
			err = fmt.Errorf("apagando %s: %w", l.Ref, failure)
			break
		}
	}
	s.auditRemoved(ctx, platform, gone)
	return err
}

// deletesAt é quando a limpeza apaga l. O registry apaga pelo conteúdo: a que tem outro
// nome na lista espera pelo mais recente.
func deletesAt(list []cp.ImageLeftover, l cp.ImageLeftover) time.Time {
	since := l.FirstSeen
	for _, other := range list {
		if other.Digest == l.Digest && other.FirstSeen.After(since) {
			since = other.FirstSeen
		}
	}
	return since.Add(cp.CleanupWait)
}

// remove confere de novo o uso, apaga a imagem e a tira da lista; ErrInUse, se ela
// voltou a ser usada.
func (s *Service) remove(ctx context.Context, builder provider.ImageBuilder, l cp.ImageLeftover) (bool, error) {
	u, err := s.inUse(ctx, builder)
	if err != nil {
		return false, err
	}
	removed, err := discard(ctx, builder, u, l.Ref)
	if removed {
		probe := ""
		if l.Layer != "" {
			probe = l.Ref + "@" + l.Layer
		}
		s.owe(ctx, l.Bytes, probe)
	}
	if err == nil || errors.Is(err, provider.ErrInUse) {
		err = errors.Join(err, s.Store.DeleteImageLeftover(ctx, l.Ref))
	}
	return removed, err
}

// owe anota o que foi apagado e ainda ocupa o disco, onde ele só volta com o registry
// parado.
func (s *Service) owe(ctx context.Context, bytes int64, probe string) {
	if _, ok := s.compactor(); !ok {
		return
	}
	_, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		c.Pending, c.PendingBytes = true, c.PendingBytes+bytes
		if probe != "" {
			c.Probe = probe
		}
		return nil
	})
	if err != nil {
		s.Log.WarnContext(ctx, "imagem apagada sem anotar o disco a recuperar", "erro", err)
	}
}

func (s *Service) auditRemoved(ctx context.Context, by cp.User, gone []cp.ImageLeftover) {
	if len(gone) == 0 {
		return
	}
	s.Meter.ImagesRemoved(len(gone))
	var bytes int64
	var names []string
	for _, l := range gone {
		bytes += l.Bytes
		names = append(names, cp.ImageRepo(l.Ref))
	}
	more := ""
	if extra := len(names) - auditNames; extra > 0 {
		names, more = names[:auditNames], fmt.Sprintf(" e mais %d", extra)
	}
	s.Audit.Audit(ctx, by, "images.cleanup", "", fmt.Sprintf("apagadas=%d, MB=%d: %s%s", len(gone), bytes/1e6, strings.Join(names, ", "), more))
}

func (s *Service) measureLeftovers(ctx context.Context) error {
	c, err := s.Store.ImageCleanup(ctx)
	if err != nil {
		return err
	}
	var list []cp.ImageLeftover
	if c.Mode != cp.CleanupOff {
		if list, err = s.Store.ImageLeftovers(ctx); err != nil {
			return err
		}
	}
	var bytes int64
	for _, l := range list {
		bytes += l.Bytes
	}
	s.Meter.ImageLeftovers(len(list), bytes)
	return nil
}

// Cleanup é a situação da limpeza, para a tela.
type Cleanup struct {
	// Supported é falso quando as imagens ficam num registry de fora, que tem a própria
	// retenção.
	Supported bool   `json:"supported"`
	Mode      string `json:"mode"`
	// WaitDays é quantos dias seguidos sem uso a imagem espera.
	WaitDays  int        `json:"waitDays"`
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	LastError string     `json:"lastError,omitempty"`
	Leftovers []Leftover `json:"leftovers"`
	// TotalBytes é o que as imagens da lista ocupam.
	TotalBytes int64 `json:"totalBytes"`
	// Disk é a recuperação do disco; ausente onde apagar já o devolve.
	Disk *DiskRecovery `json:"disk,omitempty"`
}

// Leftover é uma imagem sem uso.
type Leftover struct {
	Ref   string    `json:"ref"`
	Bytes int64     `json:"bytes"`
	Since time.Time `json:"since"`
	// DeletesAt é quando a limpeza a apaga; ausente se ela só relata.
	DeletesAt *time.Time `json:"deletesAt,omitempty"`
}

// DiskRecovery é a recuperação do disco do registry do cluster.
type DiskRecovery struct {
	// Available diz que o chart deixa a plataforma parar o registry.
	Available bool `json:"available"`
	// Hour e TimeZone são quando ele pode parar sozinho.
	Hour     *int   `json:"hour,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
	// Pending diz que há o que recuperar, e PendingBytes, quanto se sabe.
	Pending      bool       `json:"pending"`
	PendingBytes int64      `json:"pendingBytes"`
	RequestedAt  *time.Time `json:"requestedAt,omitempty"`
	StoppedAt    *time.Time `json:"stoppedAt,omitempty"`
	LastAt       *time.Time `json:"lastAt,omitempty"`
	Error        string     `json:"error,omitempty"`
}

// CleanupSettings é o que quem administra escolhe.
type CleanupSettings struct {
	Mode string `json:"mode"`
	// CompactHour é a hora do dia, em TimeZone, em que o registry pode parar; sem ela,
	// só quando alguém pede.
	CompactHour *int   `json:"compactHour,omitempty"`
	TimeZone    string `json:"timeZone,omitempty"`
}

// Cleanup devolve a situação da limpeza e a última lista.
func (s *Service) Cleanup(ctx context.Context, user cp.User) (Cleanup, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return Cleanup{}, err
	}
	out := Cleanup{Mode: cp.CleanupOff, WaitDays: int(cp.CleanupWait / (24 * time.Hour)), Leftovers: []Leftover{}}
	if _, out.Supported = s.builder(); !out.Supported {
		return out, nil
	}
	c, err := s.Store.ImageCleanup(ctx)
	if err != nil {
		return Cleanup{}, err
	}
	out.Mode, out.LastRunAt, out.LastError = c.Mode, c.LastRunAt, c.LastError
	if compactor, ok := s.Provider.(provider.RegistryCompactor); ok && compactor.OnRegistry() {
		out.Disk = &DiskRecovery{Available: compactor.CanCompact(), Hour: c.CompactHour, TimeZone: c.TimeZone, Pending: c.Pending, PendingBytes: c.PendingBytes,
			RequestedAt: c.CompactAt, StoppedAt: c.StoppedAt, LastAt: c.CompactedAt, Error: c.CompactError}
	}
	if c.Mode == cp.CleanupOff {
		return out, nil
	}
	list, err := s.Store.ImageLeftovers(ctx)
	if err != nil {
		return Cleanup{}, err
	}
	for _, l := range list {
		item := Leftover{Ref: l.Ref, Bytes: l.Bytes, Since: l.FirstSeen}
		if c.Mode == cp.CleanupDelete {
			at := deletesAt(list, l)
			item.DeletesAt = &at
		}
		out.Leftovers = append(out.Leftovers, item)
		out.TotalBytes += l.Bytes
	}
	slices.SortStableFunc(out.Leftovers, func(a, b Leftover) int { return cmp.Compare(b.Bytes, a.Bytes) }) // as que mais ocupam
	return out, nil
}

// Configure muda o modo e a hora da recuperação do disco. Só apaga quem já relatou:
// quem liga precisa ter visto a lista.
func (s *Service) Configure(ctx context.Context, user cp.User, want CleanupSettings) error {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return err
	}
	if err := s.checkSettings(want); err != nil {
		return err
	}
	var before cp.ImageCleanup
	_, err := s.Store.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error {
		before = *c
		if want.Mode == cp.CleanupDelete && (c.Mode == cp.CleanupOff || c.LastRunAt == nil) {
			return fmt.Errorf("%w: ligue primeiro o relatório e leia a lista antes de deixar a plataforma apagar", cp.ErrConflict)
		}
		if want.Mode == cp.CleanupOff { // a lista de antes não vale para quem ligar depois
			c.LastRunAt, c.LastError = nil, ""
		}
		c.Mode, c.CompactHour, c.TimeZone = want.Mode, want.CompactHour, want.TimeZone
		return nil
	})
	if err != nil {
		return err
	}
	if want.Mode == cp.CleanupOff || before.Mode == cp.CleanupOff {
		if err := s.Store.SyncImageLeftovers(ctx, nil, s.now().UTC()); err != nil {
			return err
		}
	}
	s.Audit.Audit(ctx, user, "images.cleanup_mode", "", fmt.Sprintf("%s → %s", describeCleanup(before.Mode, before.CompactHour), describeCleanup(want.Mode, want.CompactHour)))
	signal(s.cleanWoken)
	return nil
}

// describeCleanup resume a configuração na auditoria.
func describeCleanup(mode string, hour *int) string {
	text := map[string]string{cp.CleanupOff: "desligada", cp.CleanupReport: "só relatar", cp.CleanupDelete: "apagar"}[mode]
	if hour != nil {
		text += fmt.Sprintf(", disco às %dh", *hour)
	}
	return text
}

func (s *Service) checkSettings(want CleanupSettings) error {
	if _, ok := s.builder(); !ok {
		return fmt.Errorf("%w: as imagens desta instalação ficam em um registry externo, e a limpeza é feita nele", cp.ErrConflict)
	}
	if !slices.Contains([]string{cp.CleanupOff, cp.CleanupReport, cp.CleanupDelete}, want.Mode) {
		return fmt.Errorf("%w: o modo é off, report ou delete", cp.ErrInvalidInput)
	}
	if want.CompactHour == nil {
		return nil
	}
	if *want.CompactHour < 0 || *want.CompactHour > 23 {
		return fmt.Errorf("%w: a hora vai de 0 a 23", cp.ErrInvalidInput)
	}
	if _, err := time.LoadLocation(want.TimeZone); err != nil || want.TimeZone == "" {
		return fmt.Errorf("%w: fuso horário desconhecido", cp.ErrInvalidInput)
	}
	return s.needCompactor()
}

// DeleteNow apaga uma imagem da lista sem esperar os dias: alguém olhou. O uso é
// conferido de novo.
func (s *Service) DeleteNow(ctx context.Context, user cp.User, ref string) error {
	if err := cp.Authorize(user, cp.CleanImages, cp.OrgWide); err != nil {
		return err
	}
	if !s.cleaning.TryLock() {
		return fmt.Errorf("%w: a limpeza está rodando; tente de novo em alguns minutos", cp.ErrConflict)
	}
	defer s.cleaning.Unlock()
	list, err := s.Store.ImageLeftovers(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(l cp.ImageLeftover) bool { return l.Ref == ref })
	builder, ok := s.builder()
	if i < 0 || !ok {
		return fmt.Errorf("%w: a imagem não está na lista", cp.ErrNotFound)
	}
	removed, err := s.remove(ctx, builder, list[i])
	if removed {
		s.auditRemoved(ctx, user, list[i:i+1])
	}
	if errors.Is(err, provider.ErrInUse) {
		return errInUse
	}
	return errors.Join(err, s.measureLeftovers(ctx))
}
