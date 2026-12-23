package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/controlplane/teams"
)

func TestRelaySemTLSSoNoAmbienteLocal(t *testing.T) {
	for _, c := range []struct {
		agent, api string
		ok         bool
	}{
		{"wss://relay:8080", "https://relay:8080", true},
		{"ws://relay:8080", "https://relay:8080", false},
		{"wss://relay:8080", "http://relay:8080", false},
	} {
		if err := requireRelayTLS(c.agent, c.api); (err == nil) != c.ok {
			t.Errorf("%s %s: %v", c.agent, c.api, err)
		}
	}
}

func TestProviderDesconhecido(t *testing.T) {
	t.Setenv("CP_PROVIDER", "vmware")
	if _, err := computeProvider(); err == nil {
		t.Fatal("um provider desconhecido não pode cair no padrão")
	}
}

func TestInstanciaDoDocker(t *testing.T) {
	t.Setenv("CP_PROVIDER", "docker")
	for _, id := range []string{"", "a", "ra-e2e-79d871-1-abc", strings.Repeat("x", 63)} {
		t.Setenv("CP_INSTANCE_ID", id)
		p, err := computeProvider()
		if err != nil {
			t.Errorf("%q: %v", id, err)
			continue
		}
		if docker, ok := p.(*provider.Docker); !ok || docker.Instance != id {
			t.Errorf("%q não chegou ao provider: %+v", id, p)
		}
	}
	// O valor vira rótulo e filtro do Docker: nada que mude o sentido deles.
	for _, id := range []string{"-a", "Maiuscula", "a b", "a=b", `a"]`, "a\n", "ação", strings.Repeat("x", 64)} {
		t.Setenv("CP_INSTANCE_ID", id)
		if _, err := computeProvider(); err == nil || !strings.Contains(err.Error(), "CP_INSTANCE_ID") {
			t.Errorf("%q deveria ser recusado: %v", id, err)
		}
	}
}

func TestVerificador(t *testing.T) {
	const image = "registry.example.com/trivy:1@sha256:"
	digest := strings.Repeat("a", 64)
	scan, err := scanConfig("")
	if err != nil || scan.Image != "" || scan.Volume != "ra-vulndb" {
		t.Fatalf("sem nada configurado, não verifica: %+v %v", scan, err)
	}
	for _, bad := range []string{"trivy", "trivy:latest", image, image + digest[:63], image + digest + "0"} {
		t.Setenv("CP_SCAN_IMAGE", bad)
		if _, err := scanConfig(""); err == nil {
			t.Errorf("%q deveria ser recusada: não fixa o conteúdo", bad)
		}
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"a.crt": "ca-a\n", "b.crt": "ca-b", "README.md": "não é CA"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CP_SCAN_IMAGE", image+digest)
	t.Setenv("CP_SCAN_CA_DIR", dir)
	scan, err = scanConfig("outra")
	if err != nil || scan.Volume != "ra-vulndb-outra" || scan.CA != "ca-a\nca-b\n" || !strings.Contains(scan.DBRepository, "trivy-db") || !strings.Contains(scan.JavaDBRepository, "java") {
		t.Fatalf("%+v %v", scan, err)
	}
	t.Setenv("CP_SCAN_DB_REPOSITORY", "off")
	if scan, _ = scanConfig(""); scan.DBRepository != "" || scan.JavaDBRepository != "" {
		t.Fatalf("desligado, nada é baixado: %+v", scan)
	}
}

// O verificador é o mesmo que confere as versões publicadas, que o Dependabot atualiza.
func TestVerificadorIgualEmTodaParte(t *testing.T) {
	tools, err := os.ReadFile("../../scripts/release/tools.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	image := regexp.MustCompile(`(?m)^FROM (\S+) AS trivy$`).FindSubmatch(tools)
	if image == nil {
		t.Fatal("tools.Dockerfile não tem o trivy")
	}
	for _, file := range []string{"../../deploy/compose/docker-compose.yml", "../../deploy/helm/remote-agents/values.yaml"} {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), string(image[1])) {
			t.Errorf("%s não usa %s", file, image[1])
		}
	}
}

func TestRitmoDasRotinas(t *testing.T) {
	const key = "CP_LOST_AFTER"
	for raw, want := range map[string]time.Duration{"": 2 * time.Minute, "10s": 10 * time.Second, "1s": time.Second} {
		t.Setenv(key, raw)
		if got, err := interval(key, 2*time.Minute); err != nil || got != want {
			t.Errorf("%q: %v %v", raw, got, err)
		}
	}
	// Zero ou negativo derrubaria o processo ao criar a rotina.
	for _, raw := range []string{"0", "-1m", "999ms", "10", "logo"} {
		t.Setenv(key, raw)
		if _, err := interval(key, 2*time.Minute); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%q deveria ser recusado: %v", raw, err)
		}
	}
}

func TestLimiteDeRepeticoes(t *testing.T) {
	for value, want := range map[string]int{"": 3, "1": 1, "100": 100, "0": 0, "101": 0, "-1": 0, "x": 0} {
		t.Setenv("CP_AGENT_REPEAT_LIMIT", value)
		if got, err := repeatLimit(); got != want || (err == nil) != (want > 0) {
			t.Errorf("%q: %d %v", value, got, err)
		}
	}
}

// Sem esta ligação, tirar alguém do time ou mudar uma regra só cortaria o acesso na
// conferência seguinte.
func TestMudancasDeAcessoConferemOsConvites(t *testing.T) {
	people, auto := &teams.Service{}, &automation.Service{}
	recheckShares(&sharing.Service{}, people, auto)
	if people.AccessChanged == nil || people.Leaving == nil || auto.TeamChanged == nil {
		t.Error("alguém muda o acesso sem conferir os convites")
	}
}
