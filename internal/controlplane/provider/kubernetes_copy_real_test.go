package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestCopiaInstantaneaReal roda num cluster cujo disco restaura snapshots (a VM
// de teste): o kind não tem um.
func TestCopiaInstantaneaReal(t *testing.T) {
	class := os.Getenv("RA_TEST_KUBE_SNAPSHOT_CLASS")
	if class == "" {
		t.Skip("defina RA_TEST_KUBE_SNAPSHOT_CLASS")
	}
	ca, err := os.ReadFile(os.Getenv("RA_TEST_KUBE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	k := NewKubernetes(KubernetesConfig{
		URL: os.Getenv("RA_TEST_KUBE_URL"), Namespace: os.Getenv("RA_TEST_KUBE_NAMESPACE"), TokenFile: os.Getenv("RA_TEST_KUBE_TOKEN"),
		StorageClass: class, SnapshotClass: class,
	}, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	image := os.Getenv("RA_TEST_SANDBOX_IMAGE")
	run := func(script, from, to string) {
		t.Helper()
		if code, err := k.runHelper(ctx, image, script, from, to); err != nil || code != 0 {
			t.Fatalf("%s: código %d, %v", script, code, err)
		}
	}
	volumes := []string{"vazio", "ws", "tpl", "ws-2"}
	t.Cleanup(func() {
		for _, v := range volumes {
			_ = k.dropClaim(context.Background(), v)
		}
	})
	for _, v := range volumes[:2] {
		if err := k.ensureClaim(ctx, v, "5Gi", "ReadWriteOnce", nil); err != nil {
			t.Fatal(err)
		}
	}
	run("head -c 500000000 /dev/urandom > /to/dados; (cd /to && sha256sum dados > soma; echo API_TOKEN=falso > .env)", "vazio", "ws")

	if err := k.SnapshotVolume(ctx, image, "ws", "tpl"); !errors.Is(err, ErrCredentialsFound) {
		t.Fatalf("a credencial deveria barrar a cópia: %v", err)
	}
	run("rm /to/.env", "vazio", "ws")
	if err := k.dropClaim(ctx, "tpl"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"ws", "tpl"}, {"tpl", "ws-2"}} {
		start := time.Now()
		if _, err := k.cloneVolume(ctx, image, c[0], c[1], "5Gi", nil, scanScript); err != nil {
			t.Fatalf("%v: %v", c, err)
		}
		t.Logf("%v copiado em %s", c, time.Since(start).Round(time.Millisecond))
	}
	// A cópia continua inteira sem a origem, e o que muda nela é só dela.
	if err := k.dropClaim(ctx, "ws"); err != nil {
		t.Fatal(err)
	}
	run("cd /to && sha256sum -c soma && echo novo > so-aqui", "vazio", "ws-2")
	run("cd /from && sha256sum -c soma && ! test -e so-aqui", "tpl", "")
}
