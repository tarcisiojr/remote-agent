package pgstore

import (
	"context"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// A 0055 chega a um banco em uso, sem a 0054: as versões continuam valendo sem teste, e
// nenhum blueprint passa a ter manutenção.
func TestManutencaoNumBancoEmUso(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0053_preco_e_orcamento.sql")
	conn := connect(t, url)
	execSQL(t, conn, `
		INSERT INTO users (subject, email, name, role) VALUES ('a', 'ana@example.com', 'Ana', 'admin');
		INSERT INTO blueprints (id, name, image, source) VALUES ('snap', 's', '', 'snapshot');
		INSERT INTO blueprint_versions (blueprint_id, version, devcontainer, status) VALUES ('snap', 1, '{}', 'ready')`)
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkMigrated(t, conn)
	list, err := s.ReadyBlueprintVersions(ctx)
	if err != nil || len(list) != 1 || list[0].NeedsTest || list[0].Automatic {
		t.Fatalf("a versão de antes: %+v %v", list, err)
	}
	if all, err := s.ListUpkeep(ctx); err != nil || len(all) != 0 {
		t.Fatalf("ninguém ligou a manutenção: %+v %v", all, err)
	}

	// Apagar a pessoa responsável não apaga a manutenção, que fica sem ninguém.
	var ana string
	if err := conn.QueryRow(ctx, "SELECT id FROM users").Scan(&ana); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUpkeep(ctx, cp.Upkeep{BlueprintID: "snap", Test: true, ResponsibleID: ana}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, conn, "DELETE FROM users")
	if u, err := s.Upkeep(ctx, "snap"); err != nil || !u.Test || u.ResponsibleID != "" {
		t.Fatalf("sem a responsável: %+v %v", u, err)
	}
	if err := s.SaveUpkeep(ctx, cp.Upkeep{BlueprintID: "snap", Refresh: true}); err == nil {
		t.Fatal("o banco não aceita atualizar sem testar")
	}
}
