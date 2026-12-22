package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
)

// TestKubernetesReal roda contra um cluster de verdade (make kube-check).
func TestKubernetesReal(t *testing.T) {
	apiURL := os.Getenv("RA_TEST_KUBE_URL")
	if apiURL == "" {
		t.Skip("defina RA_TEST_KUBE_URL ou use make kube-check")
	}
	ca, err := os.ReadFile(os.Getenv("RA_TEST_KUBE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	relayCA, err := os.ReadFile(os.Getenv("RA_TEST_RELAY_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	k := NewKubernetes(KubernetesConfig{
		URL: apiURL, Namespace: "ra-exec", TokenFile: os.Getenv("RA_TEST_KUBE_TOKEN"), WorkspaceSize: "1Gi", HomeSize: "1Gi", Hosts: []string{"relay.ra-control.svc", "egress.ra-control.svc"},
	}, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}})

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	kubectl := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "kubectl", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	// O teste roda fora do cluster, onde os nomes internos não resolvem.
	k.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		name, _, _ := strings.Cut(host, ".")
		out, err := kubectl("-n", "ra-control", "get", "svc", name, "-o", "jsonpath={.spec.clusterIP}")
		if err != nil {
			return nil, err
		}
		addr, err := netip.ParseAddr(out)
		return []netip.Addr{addr}, err
	}
	// sh roda um comando na sandbox, como o agente rodaria.
	sh := func(ref, script string) (string, error) {
		return kubectl("-n", "ra-exec", "exec", ref+"-0", "--", "sh", "-c", script)
	}
	mustSh := func(ref, script string) string {
		t.Helper()
		out, err := sh(ref, script)
		if err != nil {
			t.Fatalf("%s: %v: %s", script, err, out)
		}
		return out
	}
	check := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		t.Log("ok:", what)
	}
	spec := func(id string) Spec {
		token, err := agenttoken.Keys{Current: []byte("chave-de-teste-chave-de-teste-chave-de-teste")}.Issue(agenttoken.Access, id, time.Hour, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return Spec{
			SandboxID: id, OwnerID: "u1", Image: "remote-agents/sandbox:dev", HelperImage: "remote-agents/sandbox:dev", MemoryMB: 512, CPUs: 1,
			Env: map[string]string{
				"AGENTD_RELAY_URL": "wss://relay.ra-control.svc:8080", "AGENTD_RELAY_CA": string(relayCA), "AGENTD_TOKEN": token, "AGENTD_SANDBOX_ID": id,
				"AGENTD_WORKDIR": "/home/dev/workspace", "AGENTD_CONTEXT": "contexto da empresa", "CLAUDE_CONFIG_DIR": "/home/dev/.agent-home/claude",
			},
			WorkspaceVolume: "ra-ws-" + id, WorkspaceMount: "/home/dev/workspace", HomeVolume: "ra-cfg-" + id, HomeMount: "/home/dev/.agent-home", LoginVolume: "ra-home-u1", LoginMount: "/home/dev/.agent-login",
		}
	}
	t.Cleanup(func() {
		bg := context.Background()
		for _, id := range []string{"sbx-k1", "sbx-k2"} {
			_ = k.Delete(bg, "ra-"+id)
			_ = k.DeleteVolume(bg, "ra-ws-"+id)
			_ = k.DeleteVolume(bg, "ra-cfg-"+id)
		}
		_ = k.DeleteVolume(bg, "ra-home-u1")
		_ = k.DeleteVolume(bg, "ra-tpl-k")
	})

	ref, err := k.Create(ctx, spec("sbx-k1"))
	check("criar", err)
	relay := func() string {
		out, _ := kubectl("-n", "ra-control", "logs", "deploy/relay")
		return out
	}
	check("agentd conectado ao Relay", k.waitFor(ctx, "conexão", func() (bool, error) { return strings.Contains(relay(), "sbx-k1"), nil }))
	if out := mustSh(ref, "cat /etc/claude-code/CLAUDE.md; id -u"); !strings.Contains(out, "contexto da empresa") || !strings.HasSuffix(out, "1000") {
		t.Fatalf("ambiente: %s", out)
	}

	// Rede: só o proxy leva para fora, e só aos domínios liberados.
	proxy := "curl -sS -m 10 -o /dev/null -w '%{http_code}' -x http://egress.ra-control.svc:3128 "
	if out := mustSh(ref, proxy+"https://api.anthropic.com/"); out == "000" {
		t.Fatalf("api.anthropic.com pelo proxy: %s", out)
	}
	apiIP, err := kubectl("-n", "default", "get", "svc", "kubernetes", "-o", "jsonpath={.spec.clusterIP}")
	check("endereço da API", err)
	// A rede do kind só aplica a política instantes depois de o pod subir. Com
	// Calico isso não acontece: ver deploy/vm/test-isolation.py.
	check("política de rede aplicada", k.waitFor(ctx, "política de rede", func() (bool, error) {
		_, err := sh(ref, "curl -sSk -m 2 --noproxy '*' https://"+apiIP+"/")
		return err != nil, nil
	}))
	for what, cmd := range map[string]string{
		"domínio fora da allowlist": proxy + "https://example.com/",
		"saída direta":              "curl -sS -m 5 --noproxy '*' https://1.1.1.1/",
		"API do cluster":            "curl -sSk -m 5 --noproxy '*' https://" + apiIP + "/",
		"DNS do cluster":            "getent hosts kubernetes.default.svc.cluster.local",
		"DNS externo":               "getent hosts example.com",
		"token de service account":  "cat " + serviceAccountDir + "/token",
	} {
		if out, err := sh(ref, cmd); err == nil {
			t.Fatalf("%s deveria ser bloqueado: %s", what, out)
		}
		t.Log("ok: bloqueado:", what)
	}

	mustSh(ref, "echo pronto > ~/workspace/marcador; echo login > ~/.agent-login/teste; echo so-da-1 > ~/.agent-home/teste; echo API_TOKEN=falso > ~/workspace/.env")
	if err := k.SnapshotVolume(ctx, "remote-agents/sandbox:dev", "ra-ws-sbx-k1", "ra-tpl-k"); !errors.Is(err, ErrCredentialsFound) {
		t.Fatalf("snapshot com credencial: %v", err)
	}
	check("volume recusado foi removido", k.waitFor(ctx, "remoção", func() (bool, error) {
		out, err := kubectl("-n", "ra-exec", "get", "pvc", "ra-tpl-k")
		return err != nil && strings.Contains(out, "NotFound"), nil
	}))
	mustSh(ref, "rm ~/workspace/.env")
	check("snapshot limpo", k.SnapshotVolume(ctx, "remote-agents/sandbox:dev", "ra-ws-sbx-k1", "ra-tpl-k"))

	check("suspender", k.Stop(ctx, ref))
	if running, err := k.Running(ctx, ref); err != nil || running {
		t.Fatalf("suspensa: %v %v", running, err)
	}
	check("retomar", k.Start(ctx, ref, Size{}))
	if out := mustSh(ref, "cat ~/workspace/marcador"); out != "pronto" {
		t.Fatalf("o workspace não sobreviveu: %s", out)
	}

	if out, err := kubectl("-n", "ra-exec", "delete", "statefulset", ref, "--wait=true"); err != nil {
		t.Fatalf("removendo por fora: %v: %s", err, out)
	}
	if _, err := k.Stopped(ctx, ref); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removida por fora: %v", err)
	}
	check("pod removido", k.waitGone(ctx, ref+"-0"))
	_, err = k.Recreate(ctx, spec("sbx-k1"))
	check("recuperar", err)
	if out := mustSh(ref, "cat ~/workspace/marcador ~/.agent-home/teste"); out != "pronto\nso-da-1" {
		t.Fatalf("o que estava nos volumes: %q", out)
	}

	fromTemplate := spec("sbx-k2")
	fromTemplate.TemplateVolume = "ra-tpl-k"
	ref2, err := k.Create(ctx, fromTemplate)
	check("criar a partir do blueprint", err)
	if out := mustSh(ref2, "cat ~/workspace/marcador ~/.agent-login/teste; ls ~/.agent-home/teste 2>/dev/null || true"); out != "pronto\nlogin" {
		t.Fatalf("workspace do blueprint e home compartilhada: %q", out)
	}
	mustSh(ref2, "echo novo > ~/workspace/outro")
	check("apagar", k.Delete(ctx, ref2))
	if _, err := k.Running(ctx, ref2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("apagada: %v", err)
	}
}
