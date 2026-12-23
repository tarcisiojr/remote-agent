package provider

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// Verifica uma imagem num cluster de verdade, com o token do control plane, o registry,
// a rede e o volume do chart. RA_TEST_SCAN_REF é uma imagem do registry, por digest, com
// o lodash 4.17.4. O volume começa vazio, e RA_TEST_SCAN_DB é o começo do nome da base de
// e2e/vulndb no mesmo registry: "<ele>-db:2" e "<ele>-java-db:1".
func TestKubernetesVerificaDeVerdade(t *testing.T) {
	apiURL, ref, db := os.Getenv("RA_TEST_KUBE_URL"), os.Getenv("RA_TEST_SCAN_REF"), os.Getenv("RA_TEST_SCAN_DB")
	if apiURL == "" || ref == "" || db == "" {
		t.Skip("defina RA_TEST_KUBE_URL, RA_TEST_SCAN_REF e RA_TEST_SCAN_DB")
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
		Scan: ScanConfig{Image: string(regexp.MustCompile(`(?m)^FROM (\S+trivy\S+)`).FindSubmatch(tools)[1]), Volume: "ra-vulndb", DBRepository: db + "-db:2", JavaDBRepository: db + "-java-db:1"},
	}, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}})
	ctx := t.Context()
	if _, err := k.ScanImage(ctx, ref); !errors.Is(err, ErrNoScanDB) {
		t.Fatalf("com o volume vazio: %v", err)
	}
	day, err := k.UpdateScanDB(ctx)
	if err != nil {
		t.Fatalf("baixando a base: %v", err)
	}
	report, err := k.ScanImage(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(report.Vulnerabilities, func(v Vulnerability) bool { return v.ID == "CVE-2099-0002" })
	if i < 0 || report.Vulnerabilities[i].Package != "lodash" || !report.DBAt.Equal(day) {
		t.Fatalf("a falha não apareceu: %+v", report)
	}

	// run roda um script com a base montada para escrita e diz quando terminou.
	run := func(script string) time.Time {
		if _, err := k.runScanner(ctx, "scan-db", false, []string{"set -eu; " + script}, nil, nil, scanTimeout); err != nil {
			t.Errorf("%s: %v", script, err)
		}
		return time.Now()
	}
	// hold segura a trava do modo mode, volta quando ela foi pega, e diz quando saiu.
	hold := func(mode string, seconds int) <-chan time.Time {
		run("rm -f /db/held")
		freed := make(chan time.Time, 1)
		go func() {
			freed <- run(fmt.Sprintf("exec 9<>/db/lock; flock %s 9; : > /db/held; sleep %d", mode, seconds))
		}()
		run("until [ -e /db/held ]; do sleep 0.2; done")
		return freed
	}
	// Quem lê segura a troca, mas não o download nem outra leitura.
	run("touch -t 202001010000 /db/current/db/metadata.json; : > /db/current/velha")
	reading := hold("-s", 25)
	updated := make(chan error, 1)
	var swapped time.Time
	go func() {
		_, err := k.UpdateScanDB(ctx)
		swapped = time.Now()
		updated <- err
	}()
	run("until [ -e /db/next/java-db/metadata.json ]; do sleep 0.2; done; [ -e /db/current/velha ]")
	if _, err := k.ScanImage(ctx, ref); err != nil {
		t.Errorf("lendo enquanto a troca espera: %v", err)
	}
	if len(reading) > 0 {
		t.Fatal("a leitura acabou antes de a troca esperar: aumente o tempo dela")
	}
	if err := <-updated; err != nil || swapped.Before((<-reading).Add(-3*time.Second)) {
		t.Errorf("a troca não esperou quem lia: %v", err)
	}
	run("[ ! -e /db/current/velha ]; [ ! -e /db/next ]; [ ! -e /db/old ]")

	// Quem troca segura a leitura.
	started := time.Now()
	swapping := hold("-x", 20)
	if _, err := k.ScanImage(ctx, ref); err != nil || time.Since(started) < 20*time.Second || len(swapping) == 0 {
		t.Errorf("a leitura não esperou a troca: %v %v", time.Since(started), err)
	}
}
