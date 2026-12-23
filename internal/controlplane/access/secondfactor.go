package access

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// Este arquivo cuida do segundo fator das contas próprias (ADR 0057).

const (
	// stepTTL é por quanto tempo um login espera o código, e setupTTL, que a pessoa ligue o
	// segundo fator: ela pode ter de instalar o aplicativo.
	stepTTL  = 5 * time.Minute
	setupTTL = 15 * time.Minute
	// stepAttempts é quantos códigos um login à espera aceita conferir.
	stepAttempts = 5
	// factorWarning é o erro que avisa a pessoa, uma vez por hora: quem errou já tinha
	// acertado a senha.
	factorWarning = 5
	recoveryCodes = 10
	recoverySize  = 10 // bytes: 80 bits não se adivinham, nem com o hash na mão
)

// Erros do segundo fator.
var (
	ErrWrongCode = errors.New("código incorreto ou já usado; espere o próximo e tente de novo")
	// ErrLoginStep é o login que não espera mais o segundo fator.
	ErrLoginStep = errors.New("o login demorou demais ou teve tentativas demais; comece de novo")
)

// factorAttemptsError é o ErrTooManyAttempts de quem errou códigos demais: aqui a espera é
// maior que a da senha, e há outra saída.
type factorAttemptsError string

func (e factorAttemptsError) Error() string { return string(e) }

func (factorAttemptsError) Unwrap() error { return ErrTooManyAttempts }

const (
	errHourAttempts factorAttemptsError = "muitos códigos errados; espere até uma hora ou use um código de recuperação"
	errDayAttempts  factorAttemptsError = "muitos códigos errados; espere até um dia ou use um código de recuperação"
	// A chave por confirmar vence antes disso: esperar não adiantaria.
	errSetupAttempts factorAttemptsError = "muitos códigos errados; cancele e comece de novo, com outra chave"
)

func (l *Service) policy(ctx context.Context) (cp.LoginPolicy, error) {
	o, err := l.store.Organization(ctx)
	return cp.EffectiveLogin(o.Policy.Login), err
}

// notify avisa a pessoa do que aconteceu com a conta dela. byAdmin diz que foi quem
// administra: aí é a outra pessoa que ela precisa perguntar.
func (l *Service) notify(user cp.User, text string, byAdmin bool) {
	if l.Notify == nil {
		return
	}
	advice := " Se não foi você, troque a senha e avise quem administra a plataforma."
	if byAdmin {
		advice = " Se você não pediu, avise outra pessoa que administra a plataforma."
	}
	l.Notify(user.ID, text+advice)
}

// wait deixa o login à espera do segundo fator.
func (l *Service) wait(ctx context.Context, user cp.User, passwordHash string) (Entered, error) {
	out := Entered{User: user, Step: ids.Hex(32), Setup: !user.SecondFactor, TTL: stepTTL}
	if out.Setup {
		out.TTL = setupTTL
	}
	err := l.store.CreateLoginStep(ctx, out.Step, cp.LoginStep{UserID: user.ID, Setup: out.Setup, PasswordHash: passwordHash, ExpiresAt: l.now().UTC().Add(out.TTL)})
	if err != nil {
		return Entered{}, err
	}
	return out, nil
}

// stepOwner devolve de quem é o login à espera, se ele ainda serve para o que nasceu.
func (l *Service) stepOwner(ctx context.Context, step cp.LoginStep, err error) (cp.User, error) {
	if errors.Is(err, cp.ErrNotFound) {
		return cp.User{}, ErrLoginStep
	}
	if err != nil {
		return cp.User{}, err
	}
	// Desligar o login com senha vale também para quem está no meio dele.
	on, err := l.LocalEnabled(ctx)
	if err != nil {
		return cp.User{}, err
	}
	user, err := l.store.GetUser(ctx, step.UserID)
	// Quem ligou o fator em outro lugar não o troca por aqui, em que só provou a senha.
	if err == nil && (!on || user.Disabled || step.Setup == user.SecondFactor) {
		err = ErrLoginStep
	}
	return user, err
}

// NewFactor é a chave de um segundo fator que ainda falta confirmar. Só aparece aqui.
type NewFactor struct {
	Secret string `json:"secret"`
	// URI é o conteúdo do QR code.
	URI string `json:"uri"`
}

// SetupAtLogin começa a ligar o segundo fator de quem só entra com ele.
func (l *Service) SetupAtLogin(ctx context.Context, token string) (NewFactor, error) {
	step, err := l.store.GetLoginStep(ctx, token, l.now())
	user, err := l.stepOwner(ctx, step, err)
	if err == nil && !step.Setup {
		err = ErrLoginStep
	}
	if err != nil {
		return NewFactor{}, err
	}
	return l.begin(ctx, user, "")
}

// Proven é quem terminou de entrar com o segundo fator.
type Proven struct {
	User cp.User
	// Codes são os códigos de recuperação de quem acabou de ligá-lo, mostrados só agora.
	Codes []string
}

// FinishLogin confere o código e termina o login. Só um pedido o termina.
func (l *Service) FinishLogin(ctx context.Context, token, code string) (Proven, error) {
	step, err := l.store.TryLoginStep(ctx, token, l.now(), stepAttempts)
	user, err := l.stepOwner(ctx, step, err)
	if err != nil {
		return Proven{}, err
	}
	out := Proven{User: user}
	if step.Setup {
		// Ligar encerra os logins à espera, este também: outro pedido com ele não acha nada.
		// A senha nova vai junto: uma falha depois dele perderia os códigos de recuperação.
		out.Codes, err = l.activate(ctx, user, code, step.PasswordHash, false)
		step.PasswordHash = ""
	} else if err = l.checkCode(ctx, user, code); err == nil {
		if err = l.store.EndLoginStep(ctx, token); errors.Is(err, cp.ErrNotFound) {
			err = ErrLoginStep
		}
	}
	if err != nil {
		return Proven{}, err
	}
	out.User.SecondFactor = true
	return out, l.savePassword(ctx, user, step.PasswordHash, false)
}

// begin cria a chave e a deixa por confirmar. replaces é o fator que a pessoa provou ter.
func (l *Service) begin(ctx context.Context, user cp.User, replaces string) (NewFactor, error) {
	org, err := l.store.Organization(ctx)
	if err != nil {
		return NewFactor{}, err
	}
	secret := totpEncoding.EncodeToString(ids.Bytes(totpKey))
	f := cp.SecondFactor{ID: ids.New("fac-"), UserID: user.ID, Kind: cp.FactorTOTP, CreatedAt: l.now().UTC(), Replaces: replaces}
	if err := l.secrets.SetFactorSecret(ctx, f, secret); err != nil {
		return NewFactor{}, err
	}
	old, err := l.store.PutPendingFactor(ctx, f)
	if err != nil {
		l.dropSecrets(ctx, f.ID)
		return NewFactor{}, err
	}
	l.dropSecrets(ctx, old)
	issuer := "Remote Agents"
	if org.Name != cp.DefaultOrganization.Name {
		issuer += " (" + org.Name + ")"
	}
	return NewFactor{Secret: secret, URI: totpURI(issuer, user.Email, secret)}, nil
}

// dropSecrets apaga do cofre as chaves que não valem mais. Se falhar, sobra uma chave que
// nenhum fator usa.
func (l *Service) dropSecrets(ctx context.Context, factors ...string) {
	for _, id := range factors {
		if id == "" {
			continue
		}
		if err := l.secrets.DeleteFactorSecret(context.WithoutCancel(ctx), id); err != nil {
			slog.WarnContext(ctx, "a chave de um segundo fator que não vale mais ficou no cofre", "fator", id, "erro", err)
		}
	}
}

// activate confirma a chave com um código e a põe para valer. Encerra os logins da pessoa.
// passwordHash é a senha nova de quem entrou com a provisória.
func (l *Service) activate(ctx context.Context, user cp.User, code, passwordHash string, dropTokens bool) (codes []string, err error) {
	f, err := l.store.PendingFactor(ctx, user.ID)
	if errors.Is(err, cp.ErrNotFound) || err == nil && l.now().Sub(f.CreatedAt) > setupTTL {
		return nil, fmt.Errorf("%w: a chave venceu; comece de novo", cp.ErrConflict)
	}
	if err != nil {
		return nil, err
	}
	step, err := l.match(ctx, user, f, normalizeCode(code))
	if err != nil {
		return nil, err
	}
	codes, hashes := newRecoveryCodes(user.ID)
	dropped, err := l.store.ActivateFactor(ctx, cp.FactorActivation{
		UserID: user.ID, ID: f.ID, Step: step, RecoveryHashes: hashes, At: l.now().UTC(), PasswordHash: passwordHash, DropTokens: dropTokens,
	})
	if errors.Is(err, cp.ErrConflict) {
		err = fmt.Errorf("%w: o segundo fator mudou em outro lugar; comece de novo", cp.ErrConflict)
	}
	if err != nil {
		return nil, err
	}
	l.dropSecrets(ctx, f.Replaces)
	action, text := "login.second_factor_on", "O segundo fator da sua conta foi ligado."
	if f.Replaces != "" {
		action, text = "login.second_factor_change", "O segundo fator da sua conta foi trocado por outro."
	}
	l.audit.Audit(ctx, user, action, user.Email, droppedTokens(dropped))
	if passwordHash != "" {
		l.audit.Audit(ctx, user, "login.password_change", user.Email, "")
	}
	l.notify(user, text, false)
	l.loginsEnded(ctx)
	return codes, nil
}

var totpPattern = regexp.MustCompile(`^[0-9]{6}$`)

// normalizeCode tira o que a pessoa ou o aplicativo põe para facilitar a leitura.
func normalizeCode(code string) string {
	if len(code) > 100 {
		return ""
	}
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "", "\u00a0", "", "\t", "", "\n", "", "\r", "").Replace(code))
}

// match confere um código do aplicativo contra a chave do fator, contando a tentativa.
func (l *Service) match(ctx context.Context, user cp.User, f cp.SecondFactor, code string) (int64, error) {
	if !totpPattern.MatchString(code) {
		return 0, ErrWrongCode
	}
	// Antes de contar: um cofre fora do ar não gasta as tentativas da pessoa nem a acusa.
	secret, err := l.secrets.FactorSecret(ctx, f)
	if err != nil {
		return 0, err
	}
	if secret == "" {
		slog.ErrorContext(ctx, "a chave do segundo fator não está no cofre; a pessoa precisa de um código de recuperação", "fator", f.ID)
		return 0, ErrWrongCode
	}
	tries, err := l.store.TryFactor(ctx, f.ID, l.now())
	switch {
	case errors.Is(err, cp.ErrNotFound):
		return 0, ErrWrongCode // desligado enquanto isso
	case err != nil:
		return 0, err
	case tries.Refused && f.ConfirmedAt == nil:
		return 0, errSetupAttempts
	case tries.Refused && tries.Day.Count >= cp.FactorErrorsPerDay:
		return 0, errDayAttempts
	case tries.Refused:
		return 0, errHourAttempts
	}
	step, ok := matchTOTP(secret, code, l.now())
	if !ok {
		if f.ConfirmedAt != nil {
			l.warnWrongCodes(ctx, user, tries)
		}
		return 0, ErrWrongCode
	}
	return step, nil
}

// warnWrongCodes avisa a pessoa e a auditoria de que alguém sabe a senha dela e tenta o
// código: uma vez por hora, e quando o limite do dia se esgota, para quem vai devagar.
func (l *Service) warnWrongCodes(ctx context.Context, user cp.User, tries cp.FactorTries) {
	detail := fmt.Sprintf("%d códigos errados na última hora", tries.Hour.Count)
	text := fmt.Sprintf("Alguém que sabe a sua senha errou o código do segundo fator %d vezes na última hora.", tries.Hour.Count)
	switch {
	case tries.Day.Count == cp.FactorErrorsPerDay:
		detail = fmt.Sprintf("%d códigos errados em um dia; o aplicativo espera", tries.Day.Count)
		text = fmt.Sprintf("Alguém que sabe a sua senha errou o código do segundo fator %d vezes em um dia. Por até um dia, só um código de recuperação entra.", tries.Day.Count)
	case tries.Hour.Count != factorWarning:
		return
	}
	l.audit.Audit(ctx, user, "login.second_factor_errors", user.Email, detail)
	l.notify(user, text, false)
}

// checkCode confere e gasta um código do aplicativo ou um de recuperação.
func (l *Service) checkCode(ctx context.Context, user cp.User, raw string) error {
	code := normalizeCode(raw)
	if !totpPattern.MatchString(code) {
		return l.useRecoveryCode(ctx, user, code)
	}
	f, err := l.store.SecondFactor(ctx, user.ID)
	if errors.Is(err, cp.ErrNotFound) {
		return ErrWrongCode
	}
	if err != nil {
		return err
	}
	step, err := l.match(ctx, user, f, code)
	if err != nil {
		return err
	}
	if err := l.store.UseFactorStep(ctx, f.ID, step); errors.Is(err, cp.ErrConflict) {
		return ErrWrongCode
	} else if err != nil {
		return err
	}
	return nil
}

func (l *Service) useRecoveryCode(ctx context.Context, user cp.User, code string) error {
	left, err := l.store.UseRecoveryCode(ctx, user.ID, recoveryHash(user.ID, code))
	if errors.Is(err, cp.ErrNotFound) {
		return ErrWrongCode
	}
	if err != nil {
		return err
	}
	remaining := fmt.Sprintf("restam %d", left)
	l.audit.Audit(ctx, user, "login.recovery_code", user.Email, remaining)
	l.notify(user, "Um código de recuperação da sua conta foi usado; "+remaining+".", false)
	return nil
}

// recoveryHash é o que se guarda de um código de recuperação. Ele tem 80 bits sorteados: um
// hash lento não acrescentaria nada.
func recoveryHash(userID, code string) string {
	sum := sha256.Sum256([]byte(userID + "|" + code))
	return hex.EncodeToString(sum[:])
}

func newRecoveryCodes(userID string) (codes, hashes []string) {
	for range recoveryCodes {
		code := strings.ToLower(totpEncoding.EncodeToString(ids.Bytes(recoverySize)))
		codes = append(codes, code[:4]+"-"+code[4:8]+"-"+code[8:12]+"-"+code[12:])
		hashes = append(hashes, recoveryHash(userID, code))
	}
	return codes, hashes
}

// FactorStatus é o segundo fator como a própria pessoa o vê.
type FactorStatus struct {
	Enabled bool `json:"enabled"`
	// Since é quando ela o ligou.
	Since *time.Time `json:"since,omitempty"`
	// RecoveryLeft é quantos códigos de recuperação restam.
	RecoveryLeft int `json:"recoveryLeft"`
	// Required diz que a organização o exige dela: não dá para desligar.
	Required bool `json:"required"`
}

// Factor mostra o segundo fator da pessoa.
func (l *Service) Factor(ctx context.Context, user cp.User) (FactorStatus, error) {
	policy, err := l.policy(ctx)
	if err != nil {
		return FactorStatus{}, err
	}
	out := FactorStatus{Required: policy.Demands(user)}
	f, err := l.store.SecondFactor(ctx, user.ID)
	if errors.Is(err, cp.ErrNotFound) {
		return out, nil
	}
	out.Enabled, out.Since, out.RecoveryLeft = err == nil, f.ConfirmedAt, f.RecoveryLeft
	return out, err
}

// prove confere de novo a senha e, se a pessoa tem um, o segundo fator, que devolve.
func (l *Service) prove(ctx context.Context, user cp.User, password, code string) (cp.SecondFactor, error) {
	if !user.IsLocal() {
		return cp.SecondFactor{}, fmt.Errorf("%w: você entra por um provedor de login; o segundo fator é o de lá", cp.ErrConflict)
	}
	if err := l.checkCurrent(ctx, user, password); err != nil {
		return cp.SecondFactor{}, err
	}
	f, err := l.store.SecondFactor(ctx, user.ID)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.SecondFactor{}, nil
	}
	if err != nil {
		return cp.SecondFactor{}, err
	}
	return f, l.checkCode(ctx, user, code)
}

// SetupFactor começa a ligar o segundo fator, ou a trocá-lo por outro.
func (l *Service) SetupFactor(ctx context.Context, user cp.User, password, code string) (NewFactor, error) {
	f, err := l.prove(ctx, user, password, code)
	if err != nil {
		return NewFactor{}, err
	}
	return l.begin(ctx, user, f.ID)
}

// ConfirmFactor termina de ligar o segundo fator e devolve os códigos de recuperação. A chave
// só apareceu para quem provou a senha: o código dela basta.
func (l *Service) ConfirmFactor(ctx context.Context, user cp.User, code string, dropTokens bool) ([]string, error) {
	return l.activate(ctx, user, code, "", dropTokens)
}

// errNoFactor é a recusa de quem mexe num segundo fator que não existe.
var errNoFactor = fmt.Errorf("%w: a conta não tem segundo fator", cp.ErrConflict)

// DisableFactor desliga o segundo fator da própria pessoa.
func (l *Service) DisableFactor(ctx context.Context, user cp.User, password, code string) error {
	policy, err := l.policy(ctx)
	if err != nil {
		return err
	}
	if policy.Demands(user) {
		return fmt.Errorf("%w: a organização exige o segundo fator; você pode trocá-lo por outro", cp.ErrConflict)
	}
	f, err := l.prove(ctx, user, password, code)
	if err == nil && f.ID == "" {
		err = errNoFactor
	}
	if err != nil {
		return err
	}
	gone, err := l.store.DeleteFactors(ctx, user.ID, false)
	if err != nil {
		return err
	}
	l.dropSecrets(ctx, gone...)
	l.audit.Audit(ctx, user, "login.second_factor_off", user.Email, "")
	l.notify(user, "O segundo fator da sua conta foi desligado.", false)
	return nil
}

// RenewRecoveryCodes troca os códigos de recuperação; os de antes param de valer.
func (l *Service) RenewRecoveryCodes(ctx context.Context, user cp.User, password, code string) ([]string, error) {
	f, err := l.prove(ctx, user, password, code)
	if err == nil && f.ID == "" {
		err = errNoFactor
	}
	if err != nil {
		return nil, err
	}
	codes, hashes := newRecoveryCodes(user.ID)
	if err := l.store.SetRecoveryCodes(ctx, f.ID, hashes); err != nil {
		return nil, err
	}
	l.audit.Audit(ctx, user, "login.recovery_codes", user.Email, "")
	l.notify(user, "Os códigos de recuperação da sua conta foram trocados.", false)
	return codes, nil
}

// ResetFactor tira o segundo fator de quem perdeu o celular e os códigos, e encerra os logins
// dela. Se a regra o exige, a pessoa liga outro ao entrar.
func (l *Service) ResetFactor(ctx context.Context, actor cp.User, userID string) error {
	if err := cp.Authorize(actor, cp.ManageAccess, cp.OrgWide); err != nil {
		return err
	}
	if userID == actor.ID {
		// Senão bastaria um computador esquecido aberto para desligar o próprio.
		return fmt.Errorf("%w: o seu se troca ou se desliga em Senha e segundo fator, com a senha e um código", cp.ErrConflict)
	}
	user, err := l.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	return l.reset(ctx, actor, user, "")
}

// ResetFactorOnServer faz o mesmo para quem tem acesso ao servidor: é a saída de quem é o
// único a administrar.
func (l *Service) ResetFactorOnServer(ctx context.Context, email string) error {
	user, _, err := l.store.LocalUser(ctx, localSubject(email))
	if errors.Is(err, cp.ErrNotFound) {
		return fmt.Errorf("%w: não há conta com senha para este e-mail", cp.ErrNotFound)
	}
	if err != nil {
		return err
	}
	return l.reset(ctx, cp.Platform, user, ", pelo servidor")
}

func (l *Service) reset(ctx context.Context, actor, user cp.User, how string) error {
	if !user.SecondFactor {
		return errNoFactor
	}
	gone, err := l.store.DeleteFactors(ctx, user.ID, true)
	if err != nil {
		return err
	}
	l.dropSecrets(ctx, gone...)
	l.audit.Audit(ctx, actor, "person.second_factor_reset", user.Email, "segundo fator zerado"+how)
	l.notify(user, "O segundo fator da sua conta foi zerado por quem administra a plataforma.", true)
	l.loginsEnded(ctx)
	return nil
}
