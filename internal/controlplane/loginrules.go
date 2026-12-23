package controlplane

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// Este arquivo tem as regras do login no navegador e o que se guarda de cada um (ADR 0045).
// O pacote access as impõe.

// Limites, em segundos, do que a organização escolhe.
const (
	MinLoginSeconds     = 60 * 60
	MaxLoginSeconds     = 30 * 24 * 60 * 60
	defaultLoginSeconds = 12 * 60 * 60
	MinIdleSeconds      = 5 * 60
	MaxIdleSeconds      = MaxLoginSeconds
)

// LoginRules é o que a organização escolhe sobre o login no navegador. Um login não é de
// um time: na política de um, não há o que escolher. Campo ausente é o padrão.
type LoginRules struct {
	// MaxSeconds é por quanto tempo um login vale, use a pessoa ou não.
	MaxSeconds *int64 `json:"maxSeconds,omitempty"`
	// IdleSeconds é por quanto tempo ele vale sem ninguém usar; zero não limita.
	IdleSeconds *int64 `json:"idleSeconds,omitempty"`
	// SecondFactor diz de quem o segundo fator é exigido, entre as contas próprias.
	SecondFactor SecondFactorRule `json:"secondFactor,omitempty"`
}

// Check confere os valores.
func (r LoginRules) Check() error {
	if r.MaxSeconds != nil && (*r.MaxSeconds < MinLoginSeconds || *r.MaxSeconds > MaxLoginSeconds) {
		return fmt.Errorf("%w: a validade do login vai de 1 hora a 30 dias", ErrInvalidInput)
	}
	if v := r.IdleSeconds; v != nil && *v != 0 && (*v < MinIdleSeconds || *v > MaxIdleSeconds) {
		return fmt.Errorf("%w: o tempo sem uso do login vai de 5 minutos a 30 dias; 0 não limita", ErrInvalidInput)
	}
	if r.SecondFactor != "" && r.SecondFactor.rank() == 0 {
		return fmt.Errorf("%w: a exigência do segundo fator é optional, admins ou everyone", ErrInvalidInput)
	}
	return nil
}

// LoginPolicy é o que vale para os logins, com a origem de cada valor.
type LoginPolicy struct {
	MaxSeconds  Setting `json:"maxSeconds"`
	IdleSeconds Setting `json:"idleSeconds"`
	// SecondFactor diz de quem o segundo fator é exigido.
	SecondFactor SecondFactorSetting `json:"secondFactor"`
}

// EffectiveLogin é a escolha da organização, com os padrões no que ela não escolheu.
func EffectiveLogin(org LoginRules) LoginPolicy {
	limit := func(standard int64, org *int64) Setting {
		value, origin := effective(standard, org, nil)
		return Setting{value, origin}
	}
	return LoginPolicy{MaxSeconds: limit(defaultLoginSeconds, org.MaxSeconds), IdleSeconds: limit(0, org.IdleSeconds), SecondFactor: secondFactorRule(org.SecondFactor)}
}

// WebLogin é um login em andamento no navegador. É tudo o que se guarda do dispositivo.
type WebLogin struct {
	ID     string `json:"id"`
	UserID string `json:"-"`
	// Device é o navegador e o sistema, como "Chrome no macOS"; vazio, não se sabe.
	Device    string    `json:"device"`
	CreatedAt time.Time `json:"createdAt"`
	// LastSeenAt é quando a pessoa usou a plataforma pela última vez nele.
	LastSeenAt time.Time `json:"lastSeenAt"`
	// ExpiresAt é o prazo de quando ela entrou: aumentar a regra depois não o estica.
	ExpiresAt time.Time `json:"-"`
	// SecondFactor diz que a pessoa provou o segundo fator ao entrar.
	SecondFactor bool `json:"-"`
}

// SignedIn é um login com o que decide se ele vale: de quem é, e as regras de agora.
type SignedIn struct {
	WebLogin
	User  User
	Rules LoginRules
}

// Until é até quando o login vale com as regras de agora. idle é até quando vale sem
// uso; zero, se isso não o limita.
func (l WebLogin) Until(p LoginPolicy) (end, idle time.Time) {
	end = l.CreatedAt.Add(time.Duration(p.MaxSeconds.Value) * time.Second)
	if l.ExpiresAt.Before(end) {
		end = l.ExpiresAt
	}
	if p.IdleSeconds.Value > 0 {
		idle = l.LastSeenAt.Add(time.Duration(p.IdleSeconds.Value) * time.Second)
	}
	return end, idle
}

// Valid diz se o login ainda vale.
func (l WebLogin) Valid(p LoginPolicy, now time.Time) bool {
	end, idle := l.Until(p)
	return now.Before(end) && (idle.IsZero() || now.Before(idle))
}

// DeviceName resume o User-Agent no navegador e no sistema. O resto dele identificaria a
// máquina e não é guardado. O que não se reconhece fica de fora.
func DeviceName(userAgent string) string {
	find := func(names [][2]string) string {
		for _, n := range names {
			if strings.Contains(userAgent, n[0]) {
				return n[1]
			}
		}
		return ""
	}
	// Na ordem: quase todos se dizem Safari, e muitos, Chrome.
	browser := find([][2]string{
		{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"}, {"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"},
		{"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	})
	system := find([][2]string{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"CrOS", "ChromeOS"}, {"Windows", "Windows"},
		{"Mac OS X", "macOS"}, {"Linux", "Linux"},
	})
	if browser == "" || system == "" {
		return cmp.Or(browser, system)
	}
	return browser + " no " + system
}
