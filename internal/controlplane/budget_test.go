package controlplane

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCustoDoTempo(t *testing.T) {
	hour := UsageTime{Seconds: 3600, CPUSeconds: 2 * 3600, MemoryMBSeconds: 4096 * 3600} // 2 vCPU·h e 4 GB·h
	for name, tt := range map[string]struct {
		price Price
		time  UsageTime
		want  int64
	}{
		"vCPU e GB":        {Price{CPUHour: 250_000, GBHour: 30_000}, hour, 620_000},
		"só vCPU":          {Price{CPUHour: 1_000_000}, hour, 2_000_000},
		"só GB":            {Price{GBHour: 1_000_000}, hour, 4_000_000},
		"sem tempo":        {Price{CPUHour: maxMoney, GBHour: maxMoney}, UsageTime{}, 0},
		"arredonda uma só": {Price{CPUHour: 1, GBHour: 1}, UsageTime{CPUSeconds: 1800, MemoryMBSeconds: 1024 * 1080}, 1}, // 0,5 + 0,3
		"meio sobe":        {Price{CPUHour: 1}, UsageTime{CPUSeconds: 1800}, 1},
		"menos que meio":   {Price{CPUHour: 1}, UsageTime{CPUSeconds: 1700}, 0},
		// 1.000 vCPU por 92 dias no preço máximo.
		"satura": {Price{CPUHour: maxMoney}, UsageTime{CPUSeconds: 1000 * 92 * 24 * 3600}, maxCost},
	} {
		if got := tt.price.Cost(tt.time); got != tt.want {
			t.Errorf("%s: %d, esperado %d", name, got, tt.want)
		}
	}
}

func TestMesDoOrcamento(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for name, tt := range map[string]struct{ zone, now, month, from, to string }{
		"UTC":               {"UTC", "2026-12-31T23:59:59Z", "2026-12", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z"},
		"ainda é dezembro":  {"America/Sao_Paulo", "2027-01-01T02:59:59Z", "2026-12", "2026-12-01T03:00:00Z", "2027-01-01T03:00:00Z"},
		"já é janeiro":      {"America/Sao_Paulo", "2027-01-01T03:00:00Z", "2027-01", "2027-01-01T03:00:00Z", "2027-02-01T03:00:00Z"},
		"com troca de hora": {"America/New_York", "2026-03-31T12:00:00Z", "2026-03", "2026-03-01T05:00:00Z", "2026-04-01T04:00:00Z"},
		"mês curto":         {"UTC", "2027-02-28T10:00:00Z", "2027-02", "2027-02-01T00:00:00Z", "2027-03-01T00:00:00Z"},
	} {
		first, from, to, err := Price{TimeZone: tt.zone}.month(at(tt.now))
		if err != nil || first.Format("2006-01") != tt.month || !from.Equal(at(tt.from)) || !to.Equal(at(tt.to)) {
			t.Errorf("%s: %s de %s a %s, %v", name, first, from.UTC(), to.UTC(), err)
		}
	}
}

func TestNivelDoOrcamento(t *testing.T) {
	for spent, want := range map[int64]int{0: 0, 799: 0, 800: 80, 999: 80, 1000: 100, 5000: 100} {
		if got := budgetLevel(spent, 1000); got != want {
			t.Errorf("%d de 1000: %d, esperado %d", spent, got, want)
		}
	}
	if budgetLevel(maxCost, maxMoney) != 100 || budgetLevel(maxMoney/2, maxMoney) != 0 {
		t.Error("nos maiores valores, a conta não pode estourar")
	}
}

func TestValorPorExtenso(t *testing.T) {
	for v, want := range map[int64]string{
		0: "0", 1_000_000: "1", 1_500_000: "1,50", 1_004_370_000: "1.004,37", 250_000: "0,25", 1_234: "0,001234", maxMoney: "1.000.000.000", 999_000_000: "999",
	} {
		if got := money(v); got != want {
			t.Errorf("%d: %q, esperado %q", v, got, want)
		}
	}
	if got := money(cents(1_004_379_999)); got != "1.004,37" {
		t.Errorf("gasto: %q", got)
	}
}

func TestPrecoRecusado(t *testing.T) {
	good := Price{Currency: "BRL", CPUHour: 1, TimeZone: "UTC"}
	if err := good.check(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Price){
		"sem moeda":        func(p *Price) { p.Currency = "" },
		"moeda comprida":   func(p *Price) { p.Currency = strings.Repeat("ç", 13) },
		"moeda com quebra": func(p *Price) { p.Currency = "a\nb" },
		"caractere oculto": func(p *Price) { p.Currency = "BR\u202eL" },
		"negativo":         func(p *Price) { p.GBHour = -1 },
		"acima do teto":    func(p *Price) { p.CPUHour = maxMoney + 1 },
		"tudo zero":        func(p *Price) { p.CPUHour = 0 },
		"sem fuso":         func(p *Price) { p.TimeZone = "" },
		"fuso do servidor": func(p *Price) { p.TimeZone = "Local" },
		"fuso inventado":   func(p *Price) { p.TimeZone = "Marte/Olimpo" },
	} {
		p := good
		edit(&p)
		if err := p.check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestQuemRecebeOAvisoDoOrcamento(t *testing.T) {
	member := func(id string, role Role, team TeamRole, disabled bool) User {
		return User{ID: id, Role: role, Disabled: disabled, Teams: []Membership{{TeamID: "t1", Role: team, Org: Unrestricted, Team: Unrestricted}}}
	}
	leo, both := member("leo", RoleDev, TeamMaintainer, false), member("eva", RoleAdmin, TeamMaintainer, false)
	ops := User{ID: "ops", Role: RoleAdmin}
	noise := []User{
		member("ana", RoleDev, TeamMember, false), member("bloqueado", RoleDev, TeamMaintainer, true), member("auditor", RoleAuditor, TeamMaintainer, false),
		{ID: "exadmin", Role: RoleAdmin, Disabled: true}, {ID: "dev", Role: RoleDev},
		{ID: "outro", Role: RoleDev, Teams: []Membership{{TeamID: "t2", Role: TeamMaintainer}}},
	}
	for name, tt := range map[string]struct {
		people []User
		level  int
		want   string
	}{
		"perto":                       {[]User{leo, both, ops}, 80, "leo eva"},
		"perto, sem maintainer":       {[]User{ops}, 80, "ops"},
		"atingido, uma vez cada":      {[]User{leo, both, ops}, 100, "leo eva ops"},
		"atingido, sem administração": {[]User{leo}, 100, "leo"},
		"sem ninguém para receber":    {nil, 100, ""},
	} {
		var got []string
		for _, u := range budgetReaders(append(noise, tt.people...), "t1", tt.level) {
			got = append(got, u.ID)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%s: %v, esperado %s", name, got, tt.want)
		}
	}
}
