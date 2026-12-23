package provider

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	scanVersion = `{"Version":"0.77.0","VulnerabilityDB":{"Version":2,"UpdatedAt":"2026-12-01T10:00:00Z"}}`
	scanSystem  = `{"class":"os-pkgs","type":"debian"}`
	scanFinding = `{"fixed":"1.2","id":"CVE-2099-0001","package":"openssl","severity":"CRITICAL","title":"Falha","url":"https://example.com/1","version":"1.1"}`
	scanEnd     = `{"end":true}`
)

func scanLines(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }

func TestSaidaDoVerificador(t *testing.T) {
	report, err := parseScan(scanLines(scanVersion, scanSystem, scanFinding, "", scanFinding, `{"class":"lang-pkgs","type":"npm"}`, scanEnd))
	want := Vulnerability{ID: "CVE-2099-0001", Package: "openssl", Version: "1.1", Fixed: "1.2", Severity: "CRITICAL", Title: "Falha", URL: "https://example.com/1"}
	if err != nil || len(report.Vulnerabilities) != 1 || report.Vulnerabilities[0] != want || !report.DBAt.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", report, err)
	}
	if report, err := parseScan(scanLines(scanVersion, scanSystem, scanEnd)); err != nil || len(report.Vulnerabilities) != 0 {
		t.Fatalf("sem falhas: %+v %v", report, err)
	}
}

// Qualquer dúvida na saída é erro, e nunca uma imagem sem falhas.
func TestSaidaDoVerificadorForaDoFormato(t *testing.T) {
	finding := func(old, replacement string) string { return strings.Replace(scanFinding, old, replacement, 1) }
	for name, out := range map[string][]byte{
		"vazia":                    nil,
		"sem a data da base":       scanLines(`{"Version":"0.77.0"}`, scanSystem, scanEnd),
		"texto qualquer":           scanLines("ok"),
		"cortada no fim":           scanLines(scanVersion, scanSystem, scanFinding),
		"cortada no meio da linha": []byte(scanVersion + "\n" + scanSystem + "\n" + scanFinding[:40]),
		"texto depois do fim":      scanLines(scanVersion, scanSystem, scanEnd, scanFinding),
		"duas numa linha":          scanLines(scanVersion, scanSystem, scanFinding+scanFinding, scanEnd),
		"campo desconhecido":       scanLines(scanVersion, scanSystem, `{"id":"CVE-1","x":1}`, scanEnd),
		"gravidade inventada":      scanLines(scanVersion, scanSystem, finding("CRITICAL", "NENHUMA"), scanEnd),
		"id com HTML":              scanLines(scanVersion, scanSystem, finding("CVE-2099-0001", "<b>CVE</b>"), scanEnd),
		"sem pacote":               scanLines(scanVersion, scanSystem, finding("openssl", ""), scanEnd),
		"versão enorme":            scanLines(scanVersion, scanSystem, finding(`"version":"1.1"`, `"version":"`+strings.Repeat("1", 400)+`"`), scanEnd),
		"linha enorme":             scanLines(scanVersion, scanSystem, strings.Repeat("x", 2<<20), scanEnd),
	} {
		if report, err := parseScan(out); !errors.Is(err, errScanOutput) || len(report.Vulnerabilities) != 0 || !report.DBAt.IsZero() {
			t.Errorf("%s: %+v %v", name, report, err)
		}
	}
}

// Uma imagem que é só um executável não tem o que comparar: não é erro de formato, nem
// imagem sem falhas.
func TestImagemSemPacotes(t *testing.T) {
	if report, err := parseScan(scanLines(scanVersion, scanEnd)); !errors.Is(err, ErrScanNothing) || errors.Is(err, errScanOutput) || !report.DBAt.IsZero() {
		t.Fatalf("%+v %v", report, err)
	}
}

func TestTextoDoVerificadorEhLimpo(t *testing.T) {
	line := `{"fixed":"","id":"GHSA-aaaa-bbbb-cccc","package":"p","severity":"LOW","title":"a\u001b[31m\nb` + strings.Repeat("é", 300) + `","url":"javascript:alert(1)","version":"1"}`
	report, err := parseScan(scanLines(scanVersion, scanSystem, line, scanEnd))
	if err != nil {
		t.Fatal(err)
	}
	v := report.Vulnerabilities[0]
	if v.URL != "" || !strings.HasPrefix(v.Title, "a[31m bé") || len(v.Title) > scanFieldLimit {
		t.Fatalf("%+v", v)
	}
	if _, err := (&limitedBuffer{max: 3}).Write([]byte("abcd")); !errors.Is(err, errTooLong) {
		t.Fatalf("limite: %v", err)
	}
	if err := scanError(1, []byte(strings.Repeat("x", 5000)+"\x1b fim")); len(err.Error()) > 1100 || !strings.HasSuffix(err.Error(), "x fim") {
		t.Fatalf("erro: %v", err)
	}
	if err := scanError(scanExitNoDB, nil); !errors.Is(err, ErrNoScanDB) {
		t.Fatalf("sem base: %v", err)
	}
}
