package storetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

func testVersionStatus(t *testing.T, s cp.Store) {
	if err := s.CreateBlueprintVersion(ctx, cp.BlueprintVersion{BlueprintID: "a", Version: 1, Status: cp.VersionScanning}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		version  int
		from, to string
		moved    bool
	}{
		{1, cp.VersionScanning, cp.VersionBlocked, true},
		{1, cp.VersionScanning, cp.VersionReady, false}, // já não era mais
		{1, cp.VersionBlocked, cp.VersionReady, true},
		{9, cp.VersionBlocked, cp.VersionReady, false},
	} {
		if moved, err := s.SetVersionStatus(ctx, "a", c.version, c.from, c.to); err != nil || moved != c.moved {
			t.Fatalf("%+v: %v %v", c, moved, err)
		}
	}
	if ready, _ := s.ReadyBlueprintVersions(ctx); len(ready) != 1 {
		t.Fatalf("liberada, a versão passa a valer: %+v", ready)
	}
}

func testImageScans(t *testing.T, s cp.Store) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	scan := cp.ImageScan{
		Digest: "sha256:a", Image: "img:1", Base: cp.SandboxBase, Status: cp.ScanDone, Reason: cp.ScanTimeout, DBAt: at, ScannedAt: at, AttemptedAt: at,
		Findings: []cp.ImageFinding{{Vulnerability: provider.Vulnerability{ID: "CVE-1", Package: "p", Version: "1", Fixed: "2", Severity: "HIGH"}, Since: &at}},
	}
	for _, v := range []cp.ImageScan{{Digest: scan.Digest, Status: cp.ScanPending}, scan, {Digest: "sha256:b", Status: cp.ScanUnverified, Reason: cp.ScanNoDB}} {
		if err := s.SaveImageScan(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(s.RequestImageScan(ctx, "sha256:b", at), s.RequestImageScan(ctx, "sha256:a", at)); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestImageScan(ctx, "sha256:c", at); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("pedido de uma que não existe: %v", err)
	}
	if err := s.SaveImageScan(ctx, scan); err != nil { // atende o pedido
		t.Fatal(err)
	}
	list, err := s.ImageScans(ctx)
	want := scan
	want.Findings = nil
	if err != nil || len(list) != 2 || !reflect.DeepEqual(list[0], want) || list[1].RequestedAt == nil || !list[1].RequestedAt.Equal(at) {
		t.Fatalf("verificações: %+v %v", list, err)
	}
	if got, err := s.ImageFindings(ctx, "sha256:a"); err != nil || !reflect.DeepEqual(got, scan.Findings) {
		t.Fatalf("falhas: %+v %v", got, err)
	}
	for _, digest := range []string{"sha256:b", "sha256:c"} {
		if got, err := s.ImageFindings(ctx, digest); err != nil || len(got) != 0 {
			t.Fatalf("falhas de %s: %+v %v", digest, got, err)
		}
	}
	if err := s.DeleteImageScan(ctx, "sha256:a"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ImageScans(ctx); len(list) != 1 {
		t.Fatalf("depois de apagar: %+v", list)
	}
}

func testImageExceptions(t *testing.T, s cp.Store) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	first := cp.ImageException{
		ID: "exc-1", Scope: cp.ExceptionBlueprint, TargetID: "a", Kind: cp.ExceptionVulnerability, VulnID: "CVE-1", Package: "p",
		Reason: "não usamos esse caminho", Author: "Ana", AuthorID: "u1", CreatedAt: at, ExpiresAt: at.AddDate(0, 0, 30),
	}
	second := first
	second.ID, second.CreatedAt, second.ExpiresAt = "exc-2", at.Add(time.Hour), at.Add(2*time.Hour)
	if err := errors.Join(s.CreateImageException(ctx, first), s.CreateImageException(ctx, second)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateImageException(ctx, first); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("repetida: %v", err)
	}
	list, err := s.ImageExceptions(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "exc-2" || !reflect.DeepEqual(utcException(list[1]), first) {
		t.Fatalf("exceções: %+v %v", list, err)
	}
	later := at.Add(3 * time.Hour)
	if err := s.RevokeImageException(ctx, "exc-1", "Bia", later); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"já revogada": "exc-1", "vencida": "exc-2", "inexistente": "exc-3"} {
		if err := s.RevokeImageException(ctx, id, "Bia", later); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, closed := range []bool{false, true} {
		for _, first := range []bool{true, false} {
			if got, err := s.MarkImageException(ctx, "exc-2", closed); err != nil || got != first {
				t.Fatalf("marca (vencida %v): %v %v", closed, got, err)
			}
		}
	}
	if got, err := s.MarkImageException(ctx, "exc-3", true); err != nil || got {
		t.Fatalf("marca de uma que não existe: %v %v", got, err)
	}
	list, _ = s.ImageExceptions(ctx)
	if !list[0].Noticed || !list[0].Closed || list[1].Noticed || list[1].RevokedBy != "Bia" || !list[1].RevokedAt.Equal(later) {
		t.Fatalf("depois: %+v", list)
	}
}

func utcException(e cp.ImageException) cp.ImageException {
	e.CreatedAt, e.ExpiresAt = e.CreatedAt.UTC(), e.ExpiresAt.UTC()
	return e
}
