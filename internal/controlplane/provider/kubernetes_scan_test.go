package provider

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func setupKubeScan(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupBuilder(t)
	k.cfg.RuntimeClass = "kata"
	k.cfg.Scan = ScanConfig{Image: scannerImage, Volume: "ra-vulndb", DBRepository: "ghcr.io/acme/db:2", JavaDBRepository: "ghcr.io/acme/java:1", Proxy: "http://egress:3129"}
	fake.log = string(scanLines(scanVersion, scanSystem, scanFinding, scanEnd))
	return k, fake
}

func TestKubernetesVerificaPeloRegistry(t *testing.T) {
	k, fake := setupKubeScan(t)
	if !k.CanScan() || (&Kubernetes{}).CanScan() {
		t.Fatal("o verificador é opcional")
	}
	ref := k.ImageRef(buildReq.Tag, digestA)
	var pod map[string]any
	fake.created = func(o map[string]any) { pod = o }
	report, err := k.ScanImage(t.Context(), ref)
	if err != nil || len(report.Vulnerabilities) != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	spec := pod["spec"].(map[string]any)
	container := spec["containers"].([]any)[0].(map[string]any)
	cmd := container["command"].([]any)
	if got := cmd[len(cmd)-5:]; !reflect.DeepEqual(got, []any{"image", "--image-src", "remote", "--insecure", ref}) {
		t.Errorf("comando: %v", got)
	}
	if got := container["securityContext"]; !reflect.DeepEqual(got, map[string]any{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]any{"drop": []any{"ALL"}}}) {
		t.Errorf("isolamento: %v", got)
	}
	if got := container["volumeMounts"].([]any)[0]; !reflect.DeepEqual(got, map[string]any{"name": "db", "mountPath": "/db", "readOnly": true}) {
		t.Errorf("a base: %v", got)
	}
	aliases, _ := json.Marshal(spec["hostAliases"])
	if labels := pod["metadata"].(map[string]any)["labels"]; !reflect.DeepEqual(labels, map[string]any{"remote-agents.scan": "true"}) || strings.Contains(string(aliases), "egress") ||
		spec["runtimeClassName"] != "kata" || spec["dnsPolicy"] != "None" || spec["automountServiceAccountToken"] != false || spec["activeDeadlineSeconds"] != 600.0 ||
		spec["securityContext"].(map[string]any)["runAsNonRoot"] != true {
		t.Errorf("pod: %v", pod)
	}
	for path := range fake.objects {
		if strings.HasPrefix(path, "pods/ra-scan") {
			t.Errorf("o pod fica: %s", path)
		}
	}
	if _, err := k.ScanImage(t.Context(), "ghcr.io/acme/sandbox:1"); err == nil {
		t.Error("imagem de outro registry")
	}
}

func TestKubernetesBaixaABase(t *testing.T) {
	for repo, insecure := range map[string]bool{"ghcr.io/acme/db:2": false, "10.43.250.250:5000/db:2": true} {
		k, fake := setupKubeScan(t)
		k.cfg.Scan.DBRepository = repo
		fake.log = "aviso\n" + scanVersion
		var pod map[string]any
		fake.created = func(o map[string]any) { pod = o }
		if at, err := k.UpdateScanDB(t.Context()); err != nil || at.Day() != 1 {
			t.Fatalf("%v %v", at, err)
		}
		text, _ := json.Marshal(pod)
		for part, want := range map[string]bool{`"remote-agents.scan-db":"true"`: true, `"readOnly":false`: true, `"value":"--insecure"`: insecure, `"name":"NO_PROXY"`: insecure, `"value":"http://egress:3129"`: true} {
			if strings.Contains(string(text), part) != want {
				t.Errorf("%s: %s = %v em %s", repo, part, !want, text)
			}
		}
	}
}

func TestVerificacaoQueFalhaNoKubernetes(t *testing.T) {
	for name, change := range map[string]func(*Kubernetes, *fakeKube){
		"não criou":     func(_ *Kubernetes, f *fakeKube) { f.failCall = "POST pods" },
		"não baixou":    func(_ *Kubernetes, f *fakeKube) { f.waiting = "ImagePullBackOff" },
		"não leu":       func(_ *Kubernetes, f *fakeKube) { f.failCall = "GET pods/ra-scan" },
		"sem a base":    func(_ *Kubernetes, f *fakeKube) { f.exitCode = scanExitNoDB },
		"saída cortada": func(_ *Kubernetes, f *fakeKube) { f.log = scanVersion },
		"enorme":        func(_ *Kubernetes, f *fakeKube) { f.log = strings.Repeat(strings.Repeat("x", 1000)+"\n", 11000) },
	} {
		k, fake := setupKubeScan(t)
		change(k, fake)
		report, err := k.ScanImage(t.Context(), k.ImageRef(buildReq.Tag, digestA))
		if err == nil || !report.DBAt.IsZero() || (name == "sem a base") != errors.Is(err, ErrNoScanDB) {
			t.Errorf("%s: %+v %v", name, report, err)
		}
		if name == "sem a base" || name == "não criou" {
			if _, err := k.UpdateScanDB(t.Context()); err == nil {
				t.Errorf("%s: base sem data", name)
			}
		}
	}
	k, _ := setupKubeScan(t)
	k.cfg.Hosts = []string{"nao-existe.invalid"}
	if _, err := k.UpdateScanDB(t.Context()); err == nil {
		t.Error("sem o endereço do proxy")
	}
}
