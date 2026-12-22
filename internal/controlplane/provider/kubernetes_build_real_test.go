package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestKubernetesBuildReal constrói uma imagem num cluster de verdade, com o
// token do control plane. RA_TEST_BUILD_BASE é a imagem base já no registry e
// RA_TEST_BUILD_PROXY, o IP do Service do proxy de saída.
func TestKubernetesBuildReal(t *testing.T) {
	apiURL, base := os.Getenv("RA_TEST_KUBE_URL"), os.Getenv("RA_TEST_BUILD_BASE")
	if apiURL == "" || base == "" {
		t.Skip("defina RA_TEST_KUBE_URL e RA_TEST_BUILD_BASE")
	}
	ca, err := os.ReadFile(os.Getenv("RA_TEST_KUBE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	k := NewKubernetes(KubernetesConfig{
		URL: apiURL, Namespace: "ra-exec", TokenFile: os.Getenv("RA_TEST_KUBE_TOKEN"), RuntimeClass: "kata",
		DockerImage: os.Getenv("RA_TEST_BUILD_DOCKERD"), Registry: "10.43.250.250:5000", RegistryIP: "10.43.250.250",
		Hosts: []string{"egress.ra-control.svc"},
	}, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}})
	proxyIP := netip.MustParseAddr(os.Getenv("RA_TEST_BUILD_PROXY"))
	k.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return []netip.Addr{proxyIP}, nil }

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	tag := k.ImageName("remote-agents/blueprint-teste:1")
	dockerfile := "FROM " + base + "\n" +
		"RUN curl -s -m 5 -o /dev/null http://10.43.250.250:5000/v2/ && echo REGISTRY-ALCANCADO || echo registry-bloqueado\n" +
		"RUN curl -s -m 20 -o /dev/null -w 'proxy %{http_code}\\n' https://deb.debian.org/\n"
	var log strings.Builder
	_, err = k.BuildImage(ctx, BuildRequest{
		Tag: tag, Dockerfile: dockerfile, Proxy: "http://egress.ra-control.svc:3128", NoProxy: "egress.ra-control.svc", MemoryMB: 2048,
	}, &log)
	t.Log(log.String())
	if err != nil {
		t.Fatal(err)
	}
	// Linhas inteiras: o log também traz o texto do Dockerfile.
	lines := strings.Split(log.String(), "\n")
	if slices.Contains(lines, "REGISTRY-ALCANCADO") || !slices.Contains(lines, "registry-bloqueado") {
		t.Fatal("os passos RUN não podem alcançar o registry")
	}
	if !slices.Contains(lines, "proxy 200") {
		t.Fatal("os passos RUN precisam sair pelo proxy")
	}
	if keep := os.Getenv("RA_TEST_BUILD_KEEP"); keep == "" {
		if err := k.RemoveImage(ctx, tag); err != nil {
			t.Fatal(err)
		}
	}
}
