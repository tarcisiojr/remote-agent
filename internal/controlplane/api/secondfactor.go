package api

import (
	"errors"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/webcookie"
)

// Este arquivo tem as rotas do segundo fator das contas próprias: as do login, que só
// conhecem o cookie do login à espera, e as de Configurações.

func (l *LoginRoutes) registerSecondFactor(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("POST /api/auth/second-factor", l.handleFinishLogin)
	mux.HandleFunc("POST /api/auth/second-factor/setup", l.handleSetupAtLogin)
	s.routes(mux,
		route{pattern: "GET /api/v1/me/second-factor", summary: "Mostra o seu segundo fator", handler: l.handleFactor, out: access.FactorStatus{}},
		route{
			pattern: "POST /api/v1/me/second-factor", summary: "Começa a ligar o segundo fator, ou a trocá-lo", handler: l.handleSetupFactor,
			note: "Só para contas com senha. `code` é um código do segundo fator atual, se houver um. A chave só aparece aqui, e só vale depois de confirmada, em até 15 minutos.",
			body: factorProof{}, needs: []string{"password"}, status: http.StatusOK, out: access.NewFactor{},
		},
		route{
			pattern: "POST /api/v1/me/second-factor/confirm", summary: "Confirma o segundo fator com um código", handler: l.handleConfirmFactor,
			note: "Encerra os seus outros logins. Com `revokeTokens`, apaga também os tokens de API e desfaz as contas de chat ligadas. Os códigos de recuperação só aparecem aqui.",
			body: factorConfirmation{}, needs: []string{"code"}, status: http.StatusOK, out: recoveryCodes{},
		},
		route{
			pattern: "POST /api/v1/me/second-factor/recovery-codes", summary: "Troca os códigos de recuperação", handler: l.handleRecoveryCodes,
			note: "Os de antes param de valer.", body: factorProof{}, needs: []string{"password", "code"}, status: http.StatusOK, out: recoveryCodes{},
		},
		route{
			pattern: "POST /api/v1/me/second-factor/disable", summary: "Desliga o segundo fator", handler: l.handleDisableFactor,
			note: "Recusado se a organização o exige de você.", body: factorProof{}, needs: []string{"password", "code"},
		},
		route{
			pattern: "DELETE /api/v1/access/people/{id}/second-factor", summary: "Zera o segundo fator de uma pessoa", handler: l.handleResetFactor, action: cp.ManageAccess,
			note: "Para quem perdeu o celular e os códigos de recuperação. Encerra os logins dela. O próprio não se zera por aqui.",
		},
	)
}

type (
	// factorProof é o que se pede de novo para mexer no segundo fator.
	factorProof struct {
		Password string `json:"password"`
		// Code é um código do aplicativo ou um de recuperação.
		Code string `json:"code"`
	}
	factorConfirmation struct {
		Code string `json:"code"`
		// RevokeTokens apaga também os tokens de API e desfaz as contas de chat da pessoa.
		RevokeTokens bool `json:"revokeTokens"`
	}
	recoveryCodes struct {
		RecoveryCodes []string `json:"recoveryCodes"`
		// LoginAgain diz que o segundo fator foi ligado, mas o login não: falta entrar de novo.
		LoginAgain bool `json:"loginAgain,omitempty"`
	}
)

// waitForFactor entrega o cookie do login à espera. Não é um login: só as rotas daqui o leem.
func (l *LoginRoutes) waitForFactor(w http.ResponseWriter, in access.Entered) {
	l.server.setCookie(w, webcookie.LoginStep, in.Step, in.TTL)
	if in.Setup {
		writeError(w, http.StatusForbidden, "second_factor_setup_required", "a organização exige o segundo fator; ligue o seu para entrar")
		return
	}
	writeError(w, http.StatusForbidden, "second_factor_required", "informe o código do seu segundo fator")
}

// loginStep devolve o cookie do login à espera, já conferido o cabeçalho anti-CSRF.
func (l *LoginRoutes) loginStep(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Header.Get(csrfHeader) == "" {
		writeError(w, http.StatusForbidden, "csrf", "requisição sem o cabeçalho "+csrfHeader)
		return "", false
	}
	token := l.server.cookie(r, webcookie.LoginStep)
	if token == "" {
		writeLoginError(w, access.ErrLoginStep)
	}
	return token, token != ""
}

func (l *LoginRoutes) handleSetupAtLogin(w http.ResponseWriter, r *http.Request) {
	token, ok := l.loginStep(w, r)
	if !ok {
		return
	}
	f, err := l.Logins.SetupAtLogin(r.Context(), token)
	if err != nil {
		writeLoginError(w, err)
		return
	}
	writeSecret(w, f)
}

func (l *LoginRoutes) handleFinishLogin(w http.ResponseWriter, r *http.Request) {
	token, ok := l.loginStep(w, r)
	if !ok {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	in, err := l.Logins.FinishLogin(r.Context(), token, req.Code)
	again := false
	if err == nil {
		err = l.server.startSession(w, r, in.User, true)
		if err != nil && len(in.Codes) > 0 {
			// O fator já vale: sem mostrar os códigos agora, eles se perderiam.
			l.server.log.WarnContext(r.Context(), "segundo fator ligado, mas o login não terminou", "erro", err)
			again, err = true, nil
		}
	}
	if err == nil || errors.Is(err, access.ErrLoginStep) {
		l.server.setCookie(w, webcookie.LoginStep, "", -1)
	}
	if err != nil {
		writeLoginError(w, err)
		return
	}
	writeSecret(w, recoveryCodes{append([]string{}, in.Codes...), again})
}

// writeSecret responde o que só aparece uma vez: nada no caminho pode guardar.
func writeSecret(w http.ResponseWriter, v any) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v)
}

// writeFactorError é writeLoginError para quem já entrou: um 401 diria que o login acabou.
func writeFactorError(w http.ResponseWriter, err error) {
	if errors.Is(err, access.ErrWrongCode) {
		writeError(w, http.StatusUnprocessableEntity, "wrong_code", err.Error())
		return
	}
	writeLoginError(w, err)
}

func (l *LoginRoutes) handleFactor(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(l.Logins.Factor(r.Context(), UserFrom(r)))
}

func (l *LoginRoutes) handleSetupFactor(w http.ResponseWriter, r *http.Request) {
	var req factorProof
	if !DecodeJSON(w, r, &req) {
		return
	}
	f, err := l.Logins.SetupFactor(r.Context(), UserFrom(r), req.Password, req.Code)
	if err != nil {
		writeFactorError(w, err)
		return
	}
	writeSecret(w, f)
}

func (l *LoginRoutes) handleConfirmFactor(w http.ResponseWriter, r *http.Request) {
	var req factorConfirmation
	if !DecodeJSON(w, r, &req) {
		return
	}
	user := UserFrom(r)
	codes, err := l.Logins.ConfirmFactor(r.Context(), user, req.Code, req.RevokeTokens)
	if err != nil {
		writeFactorError(w, err)
		return
	}
	// Ligar encerra os logins; este, de quem ligou, continua. Se não der, a pessoa entra de
	// novo, mas os códigos não podem se perder: eles não aparecem outra vez.
	if err := l.server.startSession(w, r, user, true); err != nil {
		l.server.log.WarnContext(r.Context(), "segundo fator ligado, mas o login de quem o ligou acabou", "erro", err)
	}
	writeSecret(w, recoveryCodes{RecoveryCodes: codes})
}

func (l *LoginRoutes) handleRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var req factorProof
	if !DecodeJSON(w, r, &req) {
		return
	}
	codes, err := l.Logins.RenewRecoveryCodes(r.Context(), UserFrom(r), req.Password, req.Code)
	if err != nil {
		writeFactorError(w, err)
		return
	}
	writeSecret(w, recoveryCodes{RecoveryCodes: codes})
}

func (l *LoginRoutes) handleDisableFactor(w http.ResponseWriter, r *http.Request) {
	var req factorProof
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := l.Logins.DisableFactor(r.Context(), UserFrom(r), req.Password, req.Code); err != nil {
		writeFactorError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *LoginRoutes) handleResetFactor(w http.ResponseWriter, r *http.Request) {
	if err := l.Logins.ResetFactor(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
