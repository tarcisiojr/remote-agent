package provider

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Verifica uma imagem num cluster de verdade, com o token do control plane, o registry
// e o volume do chart. RA_TEST_SCAN_REF é uma imagem do registry, por digest, com o
// lodash 4.17.4, e o volume já tem a base de e2e/vulndb.
func TestKubernetesVerificaDeVerdade(t *testing.T) {
	apiURL, ref := os.Getenv("RA_TEST_KUBE_URL"), os.Getenv("RA_TEST_SCAN_REF")
	if apiURL == "" || ref == "" {
		t.Skip("defina RA_TEST_KUBE_URL e RA_TEST_SCAN_REF")
	}
	ca, err := os.ReadFile(os.Getenv("RA_TEST_KUBE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	tools, err := os.ReadFile("../../../scripts/release/tools.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	registry, _, _ := strings.Cut(ref, "/")
	k := NewKubernetes(KubernetesConfig{
		URL: apiURL, Namespace: "ra-exec", TokenFile: os.Getenv("RA_TEST_KUBE_TOKEN"), RuntimeClass: "kata", Registry: registry, RegistryIP: registryHost(registry),
		Scan: ScanConfig{Image: string(regexp.MustCompile(`(?m)^FROM (\S+trivy\S+)`).FindSubmatch(tools)[1]), Volume: "ra-vulndb"},
	}, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}})
	report, err := k.ScanImage(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(report.Vulnerabilities, func(v Vulnerability) bool { return v.ID == "CVE-2099-0002" })
	if i < 0 || report.Vulnerabilities[i].Package != "lodash" || report.DBAt.IsZero() {
		t.Fatalf("a falha não apareceu: %+v", report)
	}
	// Sem de onde baixar, só confere a base que já está lá.
	if at, err := k.UpdateScanDB(t.Context()); err != nil || !at.Equal(report.DBAt) {
		t.Fatalf("data da base entregue: %v %v", at, err)
	}
}
