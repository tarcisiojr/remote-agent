package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Quem já usa continua publicando no branch padrão; a instalação nova nasce com
// ele protegido, mesmo criando o administrador na mesma partida.
func TestMigracaoDasPoliticasDeSeguranca(t *testing.T) {
	ctx := context.Background()
	const person = "INSERT INTO users (subject, email, name, role) VALUES ('a', 'ana@example.com', 'Ana', 'admin')"
	for name, c := range map[string]struct {
		until, before string
		want          cp.LevelSetting
	}{
		"em uso":                        {"migrations/0042_credencial_do_agentd.sql", person + `; UPDATE organization SET name = 'Acme', policy = '{"maintainersEdit": true}'`, cp.LevelSetting{Value: cp.LevelOff, Origin: cp.FromOrganization}},
		"em uso desde antes dos times":  {"migrations/0031_reservas.sql", person, cp.LevelSetting{Value: cp.LevelOff, Origin: cp.FromOrganization}},
		"nova":                          {"", "SELECT 1", cp.LevelSetting{Value: cp.LevelAll, Origin: cp.FromInstallation}},
		"nunca usada, na versão antiga": {"migrations/0042_credencial_do_agentd.sql", "SELECT 1", cp.LevelSetting{Value: cp.LevelAll, Origin: cp.FromInstallation}},
	} {
		t.Run(name, func(t *testing.T) {
			url := databaseUntil(t, c.until)
			conn, err := pgx.Connect(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			_, err = conn.Exec(ctx, c.before)
			conn.Close(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for start := range 2 { // a segunda partida já encontra o administrador
				s, err := Open(ctx, url)
				if err != nil {
					t.Fatal(err)
				}
				org, err := s.Organization(ctx)
				if got := cp.EffectiveGit(org.Policy.Git, nil).ProtectDefault; err != nil || got != c.want {
					t.Errorf("partida %d: %+v %v, esperado %+v", start+1, got, err, c.want)
				}
				if c.want.Value == cp.LevelOff && c.until > "migrations/0032" && (!org.Policy.MaintainersEdit || org.Name != "Acme") {
					t.Errorf("a migração mexeu no resto: %+v", org)
				}
				if _, err := s.UpsertUser(ctx, cp.User{Subject: "local|admin", Email: "admin@example.com", Name: "Admin", Role: cp.RoleAdmin}); err != nil {
					t.Error(err)
				}
				s.Close()
			}
		})
	}
}
