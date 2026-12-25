package controlplane

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

// Este arquivo decide se o agentd de uma sandbox entra na plataforma: a
// credencial que vai no ambiente do container, a renovação e a revogação.

// DefaultBootTokenTTL é quanto vale o token do ambiente do container. É longo
// porque só serve a um agentd que não sabe renovar; o de quem renova é recusado
// desde a primeira renovação.
const DefaultBootTokenTTL = 30 * 24 * time.Hour

// AgentCredential é o que se guarda da credencial de renovação de uma sandbox.
// Cada uso a troca pela seguinte, e as de um container formam uma cadeia.
type AgentCredential struct {
	// Current é o hash da última credencial usada, e Pending, o da última
	// entregue. As duas valem: a resposta que levava a nova pode ter se perdido.
	Current, Pending string
	// Held são as que esperavam ser usadas quando um container novo foi criado. O
	// provider pode ter achado um que já existia, com uma delas, e só o ligado.
	Held []string
	// Generation é o número da última emitida, e Start, o da primeira da cadeia.
	Generation, Start int64
	// Revoked recusa todas até a sandbox ganhar outro container.
	Revoked bool
	// RenewedAt é a última renovação deste container; nil se ele nunca renovou.
	RenewedAt *time.Time
	// Repeats conta as renovações seguidas com a mesma credencial, e RepeatedAt é
	// quando foi a última que contou, ou o primeiro uso dela.
	Repeats    int
	RepeatedAt *time.Time
	// BootExpires é até quando vale o token do ambiente (zero se não há um), e
	// BootKey, o id da chave que o assinou.
	BootExpires time.Time
	BootKey     string
	// BootSince recusa os tokens do ambiente emitidos antes; nil aceita todos.
	BootSince *time.Time
}

const (
	// maxHeld basta para várias criações que falharam em seguida.
	maxHeld = 10
	// maxAhead é quanto o banco pode estar atrás da sandbox, depois de uma
	// restauração: anos de renovações no menor prazo. Sem ele, quem tivesse a chave
	// levaria o número ao fim.
	maxAhead = 10_000_000
)

// accept troca a credencial usada, de hash used, pela next, que acabou de ser
// emitida. Repetir a mesma só conta uma vez a cada every: insistir depois de
// respostas perdidas não é o mesmo que nunca guardar a nova.
func (c AgentCredential) accept(used, next string, generation int64, now time.Time, every time.Duration) AgentCredential {
	switch {
	case !sameHash(used, c.Current):
		c.Repeats, c.RepeatedAt = 0, &now
	case c.RepeatedAt == nil || now.Sub(*c.RepeatedAt) >= every:
		c.Repeats, c.RepeatedAt = c.Repeats+1, &now
	}
	c.Current, c.Pending, c.Held, c.Generation, c.RenewedAt = used, next, nil, generation, &now
	return c
}

type verdict int

const (
	credentialRefused verdict = iota // não diz nada: inventada, ou a sandbox já está cortada
	credentialAccepted
	credentialStale  // de um container que a sandbox não usa mais
	credentialReused // já trocada: alguém tem uma cópia
)

// judge decide sobre a credencial de número generation. genuine diz que a
// assinatura é de uma chave de agora. A tabela está no ADR 0020.
func (c AgentCredential) judge(hash string, genuine bool, generation int64) verdict {
	known := sameHash(hash, c.Current) || sameHash(hash, c.Pending) || slices.ContainsFunc(c.Held, func(h string) bool { return sameHash(hash, h) })
	switch {
	case c.Revoked:
		return credentialRefused
	case known: // sem olhar a assinatura: a chave pode ter sido trocada com ela suspensa
		return credentialAccepted
	case !genuine:
		return credentialRefused
	case generation > c.Generation: // o banco voltou no tempo, numa restauração
		if generation-c.Generation > maxAhead {
			return credentialRefused
		}
		return credentialAccepted
	case generation < c.Start:
		return credentialStale
	}
	return credentialReused
}

// AgentAccess derruba o acesso de uma sandbox no Relay.
type AgentAccess interface {
	// Revoke recusa os tokens emitidos até before e fecha as conexões.
	Revoke(ctx context.Context, sandboxID string, before time.Time) error
}

// UseAgentAccess liga a revogação ao Relay. Chame antes de atender requisições.
func (s *Service) UseAgentAccess(a AgentAccess) { s.access = a }

// ErrAccessRefused é a recusa de uma credencial. Não diz o motivo a quem a trouxe.
var ErrAccessRefused = fmt.Errorf("%w: a credencial da sandbox não vale mais", ErrForbidden)

// create cria a sandbox com a credencial dela. Se o acesso foi cortado, o
// container que uma tentativa anterior tenha deixado sai antes: o provider o
// acharia e só o ligaria.
func (s *Service) create(ctx context.Context, spec provider.Spec) (string, error) {
	c, err := s.store.AgentCredential(ctx, spec.SandboxID)
	if err != nil {
		return "", fmt.Errorf("conferindo a credencial da sandbox: %w", err)
	}
	if c.Revoked {
		ref, err := s.prov.Find(ctx, spec.SandboxID)
		if err == nil {
			err = s.discard(ctx, Sandbox{ID: spec.SandboxID, ProviderRef: ref})
		}
		if err != nil && !errors.Is(err, provider.ErrNotFound) {
			return "", err
		}
	}
	if err := s.identify(ctx, spec, c.Revoked); err != nil {
		return "", err
	}
	return s.recordDocker(ctx, spec, func() (string, error) { return s.prov.Create(ctx, spec) })
}

// identify põe no ambiente do container a credencial da sandbox. É o último
// passo antes de criá-lo. fresh diz que o container de antes saiu: a credencial
// começa outra cadeia, e as dele não valem mais. Sem isso, elas valem até a nova
// ser usada, porque o provider pode achar o container e só ligá-lo.
func (s *Service) identify(ctx context.Context, spec provider.Spec, fresh bool) error {
	now, sandboxID, env := s.now(), spec.SandboxID, spec.Env
	if s.cfg.BootTokenTTL > 0 {
		token, err := s.cfg.AgentKeys.Issue(agenttoken.Boot, sandboxID, s.cfg.BootTokenTTL, now)
		if err != nil {
			return err
		}
		env["AGENTD_TOKEN"] = token
	}
	var issueErr error
	// O provider pode achar um container e só ligá-lo, com o token de antes. Se não
	// há nenhum, esse token só estaria na mão de outro.
	_, findErr := s.prov.Find(ctx, sandboxID)
	gone := fresh || errors.Is(findErr, provider.ErrNotFound)
	err := s.store.UpdateAgentCredential(ctx, sandboxID, func(c AgentCredential) AgentCredential {
		latest := c.Generation + 1
		credential, err := s.cfg.AgentKeys.NewCredential(sandboxID, latest)
		if err != nil {
			issueErr = err
			return c
		}
		env["AGENTD_CREDENTIAL"] = credential
		if fresh || c.Revoked {
			c.Current, c.Held, c.Start, c.Revoked, c.Repeats = "", nil, latest, false, 0
		} else if c.Pending != "" {
			held := append(slices.Clone(c.Held), c.Pending)
			c.Held = held[max(0, len(held)-maxHeld):]
		}
		if gone || c.RenewedAt != nil { // o token do ambiente de antes já não valia
			since := now.Truncate(time.Millisecond) // a precisão do token
			c.BootSince = &since
		}
		c.Pending, c.Generation, c.RenewedAt = agenttoken.HashCredential(credential), latest, nil
		c.BootKey, c.BootExpires = s.cfg.AgentKeys.CurrentID(), time.Time{}
		if s.cfg.BootTokenTTL > 0 {
			c.BootExpires = now.Add(s.cfg.BootTokenTTL)
		}
		return c
	})
	if err = errors.Join(issueErr, err); err != nil {
		return fmt.Errorf("criando a credencial da sandbox: %w", err)
	}
	return nil
}

// RenewAgent troca a credencial da sandbox por um token novo e pela próxima
// credencial. Só a sandbox ligada de quem ainda tem acesso renova; suspensa, a
// credencial espera, sem prazo.
//
// Uma credencial que já foi trocada só volta se alguém a copiou: ela derruba a
// cadeia inteira, porque não dá para saber qual dos dois é a sandbox.
func (s *Service) RenewAgent(ctx context.Context, sandboxID, credential string) (protocol.RenewReply, error) {
	now := s.now() // antes de ler o estado: uma suspensão no meio recusa este token
	id, generation, ok := agenttoken.ParseCredential(credential)
	if !ok || id != sandboxID {
		return protocol.RenewReply{}, ErrAccessRefused
	}
	sb, _, err := s.StartingSandbox(ctx, sandboxID)
	if err != nil {
		return protocol.RenewReply{}, err
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return protocol.RenewReply{}, err
	}
	ttl := time.Duration(policy.AgentTokenTTL.Value) * time.Second
	token, err := s.cfg.AgentKeys.Issue(agenttoken.Access, sandboxID, ttl, now)
	if err != nil {
		return protocol.RenewReply{}, err
	}
	reply := protocol.RenewReply{Token: token, ExpiresIn: int64(ttl / time.Second)}
	hash, genuine := agenttoken.HashCredential(credential), s.cfg.AgentKeys.Genuine(credential)
	var decided verdict
	var before, after AgentCredential
	var issueErr error
	err = s.store.UpdateAgentCredential(ctx, sandboxID, func(c AgentCredential) AgentCredential {
		decided = c.judge(hash, genuine, generation)
		c.Revoked = c.Revoked || decided == credentialReused
		if decided != credentialAccepted {
			return c
		}
		latest := max(c.Generation, generation) + 1
		next, err := s.cfg.AgentKeys.NewCredential(sandboxID, latest)
		if err != nil {
			issueErr = err
			return c
		}
		reply.Credential = next
		// O agentd nunca renova antes da metade do prazo.
		before, after = c, c.accept(hash, agenttoken.HashCredential(next), latest, now, ttl/2)
		return after
	})
	if err = errors.Join(issueErr, err); err != nil {
		return protocol.RenewReply{}, err
	}
	switch decided {
	case credentialAccepted:
		s.watchRepeats(ctx, sb, before.Repeats, after.Repeats)
		return reply, nil
	case credentialReused:
		// O corte já está gravado: quem pediu desistir não pode calar o resto.
		s.async(ctx, func(ctx context.Context) { s.reusedCredential(ctx, sandboxID, "acesso revogado") })
	case credentialStale:
		s.staleCredential(ctx, sandboxID, now)
	}
	return protocol.RenewReply{}, ErrAccessRefused
}

func sameHash(a, b string) bool {
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// DefaultRepeatLimit é o padrão de Config.RepeatLimit: umas duas horas, com o
// prazo padrão do token.
const DefaultRepeatLimit = 3

const repeatedNote = "Esta sandbox não está guardando a credencial nova com que se identifica na plataforma, e uma cópia da atual não seria percebida. Veja se o disco está cheio ou se a pasta " + DefaultHomeMount + "/agentd perdeu a permissão de escrita."

// watchRepeats avisa que a sandbox segue com a mesma credencial, de before para
// after repetições. Ela continua entrando: quase sempre é o disco cheio. O dono é
// avisado uma vez, e a auditoria e a interface, a cada RepeatLimit repetições.
func (s *Service) watchRepeats(ctx context.Context, sb Sandbox, before, after int) {
	limit := s.cfg.RepeatLimit
	switch {
	case after > before && after%limit == 0:
		// A contagem já está gravada: quem pediu desistir não pode calar o aviso.
		s.async(ctx, func(ctx context.Context) {
			s.log.WarnContext(ctx, "a sandbox renova sempre com a mesma credencial", "sandbox", sb.ID, "vezes", after)
			s.Audit(ctx, platformUser, "sandbox.access_repeated", sb.ID, fmt.Sprintf("%d renovações seguidas com a mesma credencial", after))
			s.noteRunning(ctx, sb, repeatedNote)
			if after == limit {
				s.Notify(sb.OwnerID, s.retentionText(ctx, sb, "não está guardando a credencial nova com que se identifica, e uma cópia da atual não seria percebida. Veja se o disco dela está cheio"))
			}
		})
	case after == 0 && before >= limit && sb.LastError == repeatedNote: // voltou a guardar
		s.noteRunning(ctx, sb, "")
	}
}

// noteRunning troca o recado da sandbox ligada. Se ela já não está, outra operação
// decide o que mostrar.
func (s *Service) noteRunning(ctx context.Context, sb Sandbox, note string) {
	err := s.store.UpdateSandbox(ctx, sb.ID, StateRunning, StateRunning, "", note)
	if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) {
		s.log.WarnContext(ctx, "o recado da sandbox não foi guardado", "sandbox", sb.ID, "erro", err)
	}
}

const reusedNote = "Uma credencial antiga desta sandbox foi usada de novo, o que indica uma cópia. O acesso foi cortado e ela foi suspensa. Ao retomar, o ambiente é recriado com outra credencial: o código e as conversas ficam, e o que foi instalado fora do workspace se perde."

// reusedCredential corta a sandbox cuja credencial foi copiada e a suspende.
func (s *Service) reusedCredential(ctx context.Context, sandboxID, detail string) {
	s.log.WarnContext(ctx, "credencial de sandbox reutilizada; acesso revogado", "sandbox", sandboxID)
	s.Audit(ctx, platformUser, "sandbox.access_reused", sandboxID, detail)
	s.cutOff(ctx, sandboxID)
	s.suspendRevoked(ctx, sandboxID)
}

// suspendRevoked suspende a sandbox ligada cujo acesso foi cortado. A que está no
// meio de uma operação é conferida quando a operação termina.
func (s *Service) suspendRevoked(ctx context.Context, sandboxID string) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err == nil && sb.State != StateRunning {
		return
	}
	if err == nil {
		_, err = s.suspend(ctx, platformUser, sandboxID, "sandbox.suspend_access", reusedNote, nil)
	}
	if err != nil && !errors.Is(err, ErrConflict) { // no conflito, outra operação começou antes
		s.log.WarnContext(ctx, "a sandbox sem acesso não foi suspensa", "sandbox", sandboxID, "erro", err)
	}
}

// revoked diz se o acesso da sandbox foi cortado.
func (s *Service) revoked(ctx context.Context, sandboxID string) bool {
	c, err := s.store.AgentCredential(ctx, sandboxID)
	if err != nil {
		s.log.WarnContext(ctx, "não deu para conferir o acesso da sandbox", "sandbox", sandboxID, "erro", err)
	}
	return err == nil && c.Revoked
}

// resumeCut termina o corte que a plataforma, ao parar, deixou pela metade.
func (s *Service) resumeCut(ctx context.Context, sandboxID string, state SandboxState) {
	if state == StateRunning && s.revoked(ctx, sandboxID) {
		s.async(ctx, func(ctx context.Context) {
			s.reusedCredential(ctx, sandboxID, "acesso revogado antes de a plataforma reiniciar")
		})
	}
}

// staleEvery é de quanto em quanto tempo o uso de uma credencial velha volta à
// auditoria, por sandbox: quem a tem não enche o registro.
const staleEvery = time.Hour

// staleCredential registra o uso de uma credencial de um container que já saiu.
// Ela não serve para nada, e a sandbox de agora segue como está.
func (s *Service) staleCredential(ctx context.Context, sandboxID string, now time.Time) {
	s.staleMu.Lock()
	for id, at := range s.staleAt {
		if now.Sub(at) >= staleEvery {
			delete(s.staleAt, id)
		}
	}
	_, noted := s.staleAt[sandboxID]
	if !noted {
		s.staleAt[sandboxID] = now
	}
	s.staleMu.Unlock()
	if !noted {
		s.Audit(ctx, platformUser, "sandbox.access_stale", sandboxID, "recusada")
	}
}

// CheckBootToken diz se o token do ambiente, já conferido pelo Relay, ainda
// serve à sandbox. Deixa de servir quando ela renova: dali em diante ele só
// estaria na mão de outro. Vale enquanto a sandbox para, para o WIP sair.
//
// issued é quando ele foi emitido; zero se ele não o diz.
func (s *Service) CheckBootToken(ctx context.Context, sandboxID string, issued time.Time) error {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return err
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	if err != nil {
		return err
	}
	c, err := s.store.AgentCredential(ctx, sandboxID)
	if err == nil && (sb.State == StateSuspended || c.Revoked || c.RenewedAt != nil || c.BootSince != nil && issued.Before(*c.BootSince)) {
		err = ErrAccessRefused
	}
	return err
}

// lostAccess diz se o container da sandbox não consegue mais entrar na
// plataforma, mesmo ligado: só outro, com credencial nova, resolve.
func (s *Service) lostAccess(ctx context.Context, sb Sandbox) (bool, error) {
	c, err := s.store.AgentCredential(ctx, sb.ID)
	if err != nil {
		return false, fmt.Errorf("conferindo a credencial da sandbox: %w", err)
	}
	if c.Revoked {
		return true, nil
	}
	if c.RenewedAt != nil || c.BootExpires.IsZero() {
		return false, nil
	}
	// Nunca renovou: o agentd é antigo e depende do token do ambiente.
	return !s.now().Before(c.BootExpires) || c.BootKey != "" && !s.cfg.AgentKeys.Knows(c.BootKey), nil
}

const replacedNote = "O acesso desta sandbox à plataforma tinha vencido ou sido cortado."

// discard retira o container que não serve mais. Os volumes ficam.
func (s *Service) discard(ctx context.Context, sb Sandbox) error {
	_ = s.closeWebEditor(ctx, sb.ID, "o ambiente da sandbox foi refeito")
	for _, op := range []func(context.Context, string) error{s.prov.Stop, s.prov.Delete} {
		if err := op(ctx, sb.ProviderRef); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return fmt.Errorf("retirando o ambiente sem acesso: %w", err)
		}
	}
	return nil
}

// stop para o container e, com ele parado, recusa o que ele usava. Antes disso
// não: ao receber o sinal, o agentd ainda envia o WIP.
func (s *Service) stop(ctx context.Context, sb Sandbox) error {
	_ = s.closeWebEditor(ctx, sb.ID, "a sandbox foi suspensa")
	err := s.explainStop(ctx, sb, s.prov.Stop(ctx, sb.ProviderRef))
	s.cutOff(ctx, sb.ID)
	return err
}

// Tentativas de avisar o Relay de uma revogação.
const (
	cutOffAttempts = 3
	cutOffTimeout  = 5 * time.Second
)

// cutOff recusa no Relay os tokens que a sandbox já tem e fecha as conexões
// dela. Se ele não responder, os tokens ainda vencem no prazo deles, e os
// serviços continuam conferindo o estado da sandbox.
func (s *Service) cutOff(ctx context.Context, sandboxID string) {
	s.endSessions(ctx, sandboxID, "")
	if s.access == nil {
		return
	}
	before := s.now()
	var err error
	for i := range cutOffAttempts {
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.cfg.LivePoll):
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, cutOffTimeout)
		err = s.access.Revoke(callCtx, sandboxID, before)
		cancel()
		if err == nil {
			return
		}
	}
	s.log.WarnContext(ctx, "o Relay não registrou a revogação; o token da sandbox vale até vencer", "sandbox", sandboxID, "erro", err)
}

// CutOffPerson corta o acesso das sandboxes de quem foi bloqueado. Elas continuam
// ligadas e voltam sozinhas se a pessoa for desbloqueada.
func (s *Service) CutOffPerson(ctx context.Context, userID string) {
	s.async(ctx, func(ctx context.Context) {
		sbs, err := s.store.ListSandboxes(ctx, Reach{OwnerID: userID})
		if err != nil {
			s.log.ErrorContext(ctx, "o acesso das sandboxes da pessoa bloqueada não foi cortado", "pessoa", userID, "erro", err)
			return
		}
		for _, sb := range sbs {
			if sb.OwnerID == userID && sb.State != StateSuspended {
				s.cutOff(ctx, sb.ID)
			}
		}
	})
}

// adoptBootTokens registra a chave dos tokens emitidos antes da renovação. Se
// há uma troca em andamento, foi a anterior.
func (s *Service) adoptBootTokens(ctx context.Context) error {
	keys := s.cfg.AgentKeys
	if len(keys.Previous) > 0 {
		keys = agenttoken.Keys{Current: keys.Previous}
	}
	return s.store.AdoptBootTokens(ctx, keys.CurrentID())
}
