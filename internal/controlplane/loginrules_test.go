package controlplane

import (
	"errors"
	"testing"
	"time"
)

func TestRegrasDoLogin(t *testing.T) {
	for name, c := range map[string]struct {
		rules LoginRules
		ok    bool
	}{
		"nada":               {LoginRules{}, true},
		"os menores":         {LoginRules{MaxSeconds: new(int64(MinLoginSeconds)), IdleSeconds: new(int64(MinIdleSeconds))}, true},
		"os maiores":         {LoginRules{MaxSeconds: new(int64(MaxLoginSeconds)), IdleSeconds: new(int64(MaxIdleSeconds))}, true},
		"sem limite de uso":  {LoginRules{IdleSeconds: new(int64(0))}, true},
		"validade curta":     {LoginRules{MaxSeconds: new(int64(MinLoginSeconds - 1))}, false},
		"validade longa":     {LoginRules{MaxSeconds: new(int64(MaxLoginSeconds + 1))}, false},
		"validade zero":      {LoginRules{MaxSeconds: new(int64(0))}, false},
		"pouco tempo de uso": {LoginRules{IdleSeconds: new(int64(MinIdleSeconds - 1))}, false},
		"uso negativo":       {LoginRules{IdleSeconds: new(int64(-1))}, false},
		"uso longo":          {LoginRules{IdleSeconds: new(int64(MaxIdleSeconds + 1))}, false},
		"segundo fator":      {LoginRules{SecondFactor: SecondFactorAdmins}, true},
		"fator desconhecido": {LoginRules{SecondFactor: "sim"}, false},
	} {
		if err := c.rules.Check(); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, want := EffectiveLogin(LoginRules{}), (LoginPolicy{Setting{12 * 3600, FromInstallation}, Setting{0, FromInstallation}, SecondFactorSetting{SecondFactorOptional, FromInstallation}}); got != want {
		t.Errorf("de fábrica: %+v", got)
	}
}

// Zero é o tempo sem uso mais aberto: não limita.
func TestSentidoDasRegrasDoLogin(t *testing.T) {
	rules := func(maximum, idle int64) SecurityRules {
		return SecurityRules{TeamPolicy: TeamPolicy{Login: LoginRules{MaxSeconds: &maximum, IdleSeconds: &idle}}}
	}
	factor := func(r SecondFactorRule) SecurityRules {
		return SecurityRules{TeamPolicy: TeamPolicy{Login: LoginRules{SecondFactor: r}}}
	}
	const hour = 3600
	for name, c := range map[string]struct {
		rule     string
		from, to SecurityRules
		want     Direction
	}{
		"mais validade":        {"login.maxSeconds", rules(hour, 0), rules(2*hour, 0), Loosened},
		"menos validade":       {"login.maxSeconds", rules(2*hour, 0), rules(hour, 0), Tightened},
		"passa a limitar":      {"login.idleSeconds", rules(hour, 0), rules(hour, hour), Tightened},
		"deixa de limitar":     {"login.idleSeconds", rules(hour, hour), rules(hour, 0), Loosened},
		"mais tempo parado":    {"login.idleSeconds", rules(hour, hour), rules(hour, 2*hour), Loosened},
		"exige de mais gente":  {"login.secondFactor", factor(""), factor(SecondFactorAdmins), Tightened},
		"exige de menos gente": {"login.secondFactor", factor(SecondFactorEveryone), factor(SecondFactorAdmins), Loosened},
		"deixa de exigir":      {"login.secondFactor", factor(SecondFactorAdmins), factor(SecondFactorOptional), Loosened},
	} {
		if got := DirectionOf(c.rule, c.from, c.to); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestValidadeDoLogin(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	policy := func(maximum, idle time.Duration) LoginPolicy {
		return LoginPolicy{MaxSeconds: Setting{Value: int64(maximum / time.Second)}, IdleSeconds: Setting{Value: int64(idle / time.Second)}}
	}
	l := WebLogin{CreatedAt: start, LastSeenAt: at(time.Hour), ExpiresAt: at(12 * time.Hour)}
	for name, c := range map[string]struct {
		policy LoginPolicy
		now    time.Duration
		want   bool
	}{
		"dentro do prazo":                      {policy(12*time.Hour, 0), 12*time.Hour - time.Second, true},
		"no fim do prazo":                      {policy(12*time.Hour, 0), 12 * time.Hour, false},
		"diminuir alcança a aberta":            {policy(2*time.Hour, 0), 2 * time.Hour, false},
		"aumentar não a estica":                {policy(24*time.Hour, 0), 12 * time.Hour, false},
		"usada há pouco":                       {policy(12*time.Hour, 30*time.Minute), 89 * time.Minute, true},
		"parada":                               {policy(12*time.Hour, 30*time.Minute), 90 * time.Minute, false},
		"o uso não passa por cima da validade": {policy(time.Hour, 5*time.Hour), time.Hour, false},
	} {
		if got := l.Valid(c.policy, at(c.now)); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestNomeDoDispositivo(t *testing.T) {
	const webkit = "AppleWebKit/537.36 (KHTML, like Gecko)"
	for want, agent := range map[string]string{
		"Chrome no macOS":             "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) " + webkit + " Chrome/140.0.0.0 Safari/537.36",
		"Edge no Windows":             "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " + webkit + " Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0",
		"Firefox no Linux":            "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0",
		"Safari no iPhone":            "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1",
		"Samsung Internet no Android": "Mozilla/5.0 (Linux; Android 14; SM-S901B) " + webkit + " SamsungBrowser/25.0 Chrome/121.0.0.0 Mobile Safari/537.36",
		"Linux":                       "robô/1.0 (Linux)",
		"":                            "curl/8.0",
	} {
		if got := DeviceName(agent); got != want {
			t.Errorf("%q: %q", want, got)
		}
	}
}
