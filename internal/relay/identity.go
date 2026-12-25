package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
)

const bootTimeout = 5 * time.Second

var errDenied = errors.New("não autorizado")

// refuse responde a quem não passou. Só errDenied diz que o token não vale: com outro motivo,
// o agentd tenta de novo com o mesmo.
func refuse(w http.ResponseWriter, err error) {
	if errors.Is(err, errDenied) {
		writeError(w, http.StatusUnauthorized, "unauthorized", errDenied.Error())
		return
	}
	w.Header().Set("Retry-After", "5")
	writeError(w, http.StatusServiceUnavailable, "busy", errCrowded.Error())
}

// identify confere o token do agentd. O de acesso é conferido aqui mesmo; o do
// ambiente do container dura mais, e o control plane diz se ainda vale. Sem lugar para
// perguntar, o erro é outro que não errDenied.
func (s *Server) identify(r *http.Request) (agenttoken.Claims, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		// O git só sabe enviar usuário e senha.
		if _, token, ok = r.BasicAuth(); !ok {
			return agenttoken.Claims{}, errDenied
		}
	}
	claims, err := s.cfg.AgentKeys.Verify(token, s.cfg.Now())
	if err != nil || s.revoked.covers(claims) {
		return agenttoken.Claims{}, errDenied
	}
	if claims.Kind == agenttoken.Boot && s.boot != nil {
		if err := s.boot(r.Context(), claims); err != nil {
			return agenttoken.Claims{}, err
		}
	}
	return claims, nil
}

// bootChecker pergunta ao control plane se a sandbox ainda usa o token do
// ambiente. Sem resposta, ele não vale: o agentd tenta de novo.
func (s *Server) bootChecker(platform string) func(context.Context, agenttoken.Claims) error {
	return func(ctx context.Context, claims agenttoken.Claims) error {
		leave, err := s.asking.enter(ctx, claims.SandboxID)
		if err != nil {
			return err
		}
		defer leave()
		ctx, cancel := context.WithTimeout(ctx, bootTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(platform, "/")+protocol.PlatformBootPath, nil)
		if err != nil {
			return errDenied
		}
		if !claims.IssuedAt.IsZero() {
			req.URL.RawQuery = protocol.BootIssuedParam + "=" + strconv.FormatInt(claims.IssuedAt.UnixMilli(), 10)
		}
		req.Header.Set("Authorization", "Bearer "+s.cfg.APIToken)
		req.Header.Set(protocol.SandboxHeader, claims.SandboxID)
		logging.Propagate(ctx, req.Header)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			s.log.WarnContext(ctx, "control plane indisponível para conferir o agentd", "sandbox", claims.SandboxID, "erro", err)
			return errDenied
		}
		defer resp.Body.Close()
		// Um control plane anterior à renovação não tem a rota: vale a assinatura.
		if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
			return errDenied
		}
		return nil
	}
}

// handleRenew leva ao control plane a troca da credencial. Aqui não há token: o
// que identifica a sandbox é a própria credencial, e quem sabe se ela ainda vale é
// o control plane. A que não foi assinada com uma chave de agora também passa,
// porque a sandbox pode ter ficado suspensa durante a troca.
//
// O limite é de quem pede, pelo endereço dele, e não da sandbox que ele diz ser:
// senão, uma credencial inventada ou velha gastaria as tentativas da verdadeira.
func (s *Server) handleRenew(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxRenewBody))
	var req protocol.RenewRequest
	if err != nil || json.Unmarshal(body, &req) != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "pedido de renovação inválido")
		return
	}
	id, _, ok := agenttoken.ParseCredential(req.Credential)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	if s.platform == nil {
		writeError(w, http.StatusNotFound, "not_found", "o control plane não está configurado")
		return
	}
	limiter, caller := &s.strangers, callerIP(r)
	if s.cfg.AgentKeys.Genuine(req.Credential) {
		limiter, caller = &s.renewals, caller+" "+id // várias sandboxes atrás de um endereço só
	}
	if !limiter.allow(caller, s.cfg.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "too_many_requests", "renovações demais; tente de novo daqui a pouco")
		return
	}
	r.Header.Set(protocol.SandboxHeader, id)
	r.Header.Del(protocol.EditorHeader)
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	s.platform.ServeHTTP(w, r)
}

// handleRevoke recusa os tokens da sandbox emitidos até before e derruba o que
// ela tem aberto. O instante vem de quem emite os tokens: os dois se comparam no
// mesmo relógio.
func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Before int64 `json:"before"` // em milissegundos
	}
	id := r.PathValue("id")
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSessionBody)).Decode(&req); err != nil || req.Before <= 0 || !protocol.ValidID(id) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "revogação inválida")
		return
	}
	s.Revoke(id, time.UnixMilli(req.Before))
	w.WriteHeader(http.StatusNoContent)
}

// Revoke recusa os tokens da sandbox emitidos até before e derruba o que ela tem aberto. Com
// reserva, o mesmo corte chega também junto da vez, mais de uma vez: repetido, não faz nada.
func (s *Server) Revoke(sandboxID string, before time.Time) {
	if !s.revoked.add(sandboxID, before, s.cfg.Now()) {
		return
	}
	s.hub.disconnect(sandboxID)
	s.log.Info("acesso da sandbox revogado", "sandbox", sandboxID)
}

// extend aceita o token novo da conexão e adia o fim dela.
func (s *Server) extend(ctx context.Context, session *agentSession, token string) {
	claims, err := s.cfg.AgentKeys.Verify(token, s.cfg.Now())
	if err == nil && (claims.SandboxID != session.info.ID || claims.Kind != agenttoken.Access || s.revoked.covers(claims)) {
		err = errors.New("o token não serve a esta conexão")
	}
	if err != nil {
		s.log.WarnContext(ctx, "token novo do agentd recusado", "sandbox", session.info.ID, "erro", err)
		return
	}
	select { // só o último interessa
	case <-session.expires:
	default:
	}
	session.expires <- claims.ExpiresAt
}

// closeWhenExpired fecha a conexão cujo token venceu sem ser renovado: ela não
// pode durar mais do que a permissão com que foi aberta. A do token do ambiente
// só ganha prazo se o agentd mostrar que sabe renovar.
func (s *Server) closeWhenExpired(ctx context.Context, session *agentSession, claims agenttoken.Claims) {
	left := func(expires time.Time) <-chan time.Time {
		return time.After(expires.Add(agenttoken.Leeway).Sub(s.cfg.Now()))
	}
	var expired <-chan time.Time
	if claims.Kind != agenttoken.Boot {
		expired = left(claims.ExpiresAt)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case expires := <-session.expires:
			expired = left(expires)
		case <-expired:
			s.log.WarnContext(ctx, "conexão encerrada: o token venceu sem renovação", "sandbox", session.info.ID)
			s.hub.disconnect(session.info.ID)
			return
		}
	}
}

// revocations guarda até quando os tokens de acesso de cada sandbox foram
// revogados. Fica só na memória: se o Relay reinicia, o que limita um token
// revogado é a validade dele, e, com reserva, quem assume recebe os cortes com a vez. O valor
// zero está pronto para uso.
type revocations struct {
	mu     sync.Mutex
	before map[string]time.Time
}

// add devolve falso se o corte já era conhecido.
func (v *revocations) add(sandboxID string, before, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.before == nil {
		v.before = map[string]time.Time{}
	}
	for id, t := range v.before { // os tokens daquela época já venceram
		if now.Sub(t) > agenttoken.MaxAccessTTL+2*agenttoken.Leeway {
			delete(v.before, id)
		}
	}
	if !before.After(v.before[sandboxID]) {
		return false
	}
	v.before[sandboxID] = before
	return true
}

// last é até quando os tokens da sandbox foram cortados; zero se nunca.
func (v *revocations) last(sandboxID string) time.Time {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.before[sandboxID]
}

// covers diz se o token foi revogado. Os do ambiente do container são do
// control plane, que sabe deles mesmo depois de o Relay reiniciar.
func (v *revocations) covers(c agenttoken.Claims) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	before, ok := v.before[c.SandboxID]
	return ok && c.Kind != agenttoken.Boot && !c.IssuedAt.After(before)
}

// callerIP é de onde veio a conexão. Um cabeçalho não serve: quem pede o escreve.
func callerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Limite de renovações de quem pede: folga para uma rede ruim, não para um laço.
const (
	renewBurst = 10
	renewEvery = 6 * time.Second
	// renewTracked limita a memória: muitos endereços não a enchem.
	renewTracked = 10_000
)

// renewLimiter limita as renovações de cada um que pede. O valor zero está pronto.
type renewLimiter struct {
	mu sync.Mutex
	// full é quando cada um volta a ter todas as tentativas.
	full map[string]time.Time
}

func (l *renewLimiter) allow(caller string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.full == nil {
		l.full = map[string]time.Time{}
	}
	for id, t := range l.full {
		if !t.After(now) {
			delete(l.full, id)
		}
	}
	next := now
	if t, ok := l.full[caller]; ok {
		next = t
	} else if len(l.full) >= renewTracked {
		return false
	}
	next = next.Add(renewEvery)
	if next.Sub(now) > renewBurst*renewEvery {
		return false
	}
	l.full[caller] = next
	return true
}
