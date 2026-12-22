package pgstore

import (
	"context"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// Quem já convidou alguém só para ver não passa a receber sugestões.
func TestMigracaoDasSugestoesComConvites(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0047_politicas_de_seguranca.sql")
	conn := connect(t, url)
	const ana, bia = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	execSQL(t, conn, `INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'a', 'ana@example.com', 'Ana', 'dev'), ('`+bia+`', 'b', 'bia@example.com', 'Bia', 'dev')`)
	execSQL(t, conn, `INSERT INTO sandboxes (id, owner_id, blueprint, repo_url, branch, save_wip, state) VALUES ('sbx-1', '`+ana+`', 'linux', '', '', false, 'running')`)
	execSQL(t, conn, `INSERT INTO session_shares (id, sandbox_id, session, owner_id, user_id, level, created_at, expires_at, session_created_at, by_name)
		VALUES ('shr-1', 'sbx-1', 's1', '`+ana+`', '`+bia+`', 'watch', now(), now() + interval '1 hour', now(), true)`)
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	shares, err := s.SessionShares(ctx, cp.ShareFilter{})
	if err != nil || len(shares) != 1 || shares[0].Level != cp.ShareWatch {
		t.Fatalf("convite: %+v %v", shares, err)
	}
	shares[0].Level = cp.ShareSuggest
	if again, err := s.PutSessionShares(ctx, shares, 10); err != nil || again[0].ID != "shr-1" || again[0].Level != cp.ShareSuggest {
		t.Errorf("subir o nível: %+v %v", again, err)
	}
	shares[0].Level = "conduct"
	if _, err := s.PutSessionShares(ctx, shares, 10); err == nil {
		t.Error("o banco aceitou um nível que não existe")
	}
}
