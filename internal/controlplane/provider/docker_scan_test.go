package provider

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const scannerImage = "registry.example.com/trivy@sha256:c"

// scanDocker imita o Docker com um verificador que responde out e termina com code.
type scanDocker struct {
	api      string
	out      string
	code     int
	pulled   bool
	refuse   string // caminho que falha
	created  map[string]any
	requests []string
}

func (f *scanDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if f.refuse != "" && strings.HasPrefix(r.Method+" "+r.URL.Path, f.refuse) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	switch {
	case r.URL.Path == "/version":
		_ = json.NewEncoder(w).Encode(map[string]string{"ApiVersion": f.api})
	case r.URL.Path == "/images/"+scannerImage+"/json":
		if !f.pulled {
			w.WriteHeader(http.StatusNotFound)
		}
	case r.URL.Path == "/images/create":
		f.pulled = r.URL.Query().Get("fromImage") == "registry.example.com/trivy" && r.URL.Query().Get("tag") == "sha256:c"
	case r.URL.Path == "/containers/create":
		f.created = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&f.created)
		f.created["name"] = r.URL.Query().Get("name")
		_, _ = io.WriteString(w, `{"Id":"c1"}`)
	case r.URL.Path == "/containers/c1/wait":
		_ = json.NewEncoder(w).Encode(map[string]int{"StatusCode": f.code})
	case r.URL.Path == "/containers/c1/logs":
		for _, part := range []string{f.out[:len(f.out)/2], f.out[len(f.out)/2:]} { // em dois quadros
			header := []byte{1, 0, 0, 0, 0, 0, 0, 0}
			binary.BigEndian.PutUint32(header[4:], uint32(len(part)))
			_, _ = w.Write(append(header, part...))
		}
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/containers/ra-scan"):
		w.WriteHeader(http.StatusNotFound)
	}
}

func setupScan(t *testing.T) (*Docker, *scanDocker) {
	t.Helper()
	fake := &scanDocker{api: "1.48", out: string(scanLines(scanVersion, scanSystem, scanFinding, scanEnd))}
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	d := NewDockerHTTP(ts.URL, ts.Client())
	d.Instance = "a"
	d.Scan = ScanConfig{Image: scannerImage, Volume: "ra-vulndb-a", DBRepository: "ghcr.io/acme/db:2", JavaDBRepository: "ghcr.io/acme/java:1", Network: "scan", Proxy: "http://egress:3129"}
	return d, fake
}

// O isolamento inteiro: uma opção a mais ou a menos precisa passar por aqui.
func TestDockerVerificaAImagemIsolada(t *testing.T) {
	d, fake := setupScan(t)
	if !d.CanScan() || (&Docker{}).CanScan() {
		t.Fatal("o verificador é opcional")
	}
	report, err := d.ScanImage(t.Context(), digestA)
	if err != nil || len(report.Vulnerabilities) != 1 || !fake.pulled {
		t.Fatalf("%+v %v", report, err)
	}
	host := map[string]any{
		"NetworkMode": "none", "ReadonlyRootfs": true, "IpcMode": "none",
		"CapDrop": []any{"ALL"}, "CapAdd": []any{"DAC_OVERRIDE"}, "SecurityOpt": []any{"no-new-privileges:true"},
		"Tmpfs": map[string]any{"/tmp": "size=512m,mode=1777"}, "Memory": 2147483648.0, "MemorySwap": 2147483648.0,
		"CpuPeriod": 100000.0, "CpuQuota": 100000.0, "PidsLimit": 256.0, "RestartPolicy": map[string]any{"Name": "no"},
		"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]any{"max-size": "30m", "max-file": "1"}},
		"Mounts": []any{
			map[string]any{"Type": "volume", "Source": "ra-vulndb-a", "Target": "/db", "ReadOnly": true},
			map[string]any{"Type": "image", "Source": digestA, "Target": "/target", "ReadOnly": true},
		},
	}
	want := map[string]any{
		"name": "ra-scan.a", "Image": scannerImage, "User": "0:0", "WorkingDir": "/tmp", "Entrypoint": []any{"sh", "-c"},
		"Cmd": []any{trivyScript, "scan", "rootfs", "/target"}, "Env": []any{},
		"Labels": map[string]any{"remote-agents.instance": "a", "remote-agents.scan": "true"}, "HostConfig": host,
	}
	if !reflect.DeepEqual(fake.created, want) {
		t.Fatalf("contêiner:\n%v\nesperado:\n%v", fake.created, want)
	}
	if last := fake.requests[len(fake.requests)-1]; last != "DELETE /containers/c1" {
		t.Fatalf("o contêiner fica: %s", last)
	}
}

func TestDockerBaixaABaseSemVerImagens(t *testing.T) {
	d, fake := setupScan(t)
	fake.out = "Baixando\n" + scanVersion
	at, err := d.UpdateScanDB(t.Context())
	if err != nil || at.Day() != 1 {
		t.Fatalf("%v %v", at, err)
	}
	if fake.created["name"] != "ra-scan-db.a" {
		t.Fatalf("o download não pode ter o nome da verificação: %v", fake.created["name"])
	}
	host := fake.created["HostConfig"].(map[string]any)
	mounts := host["Mounts"].([]any)
	if host["NetworkMode"] != "scan" || host["CapAdd"] != nil || len(mounts) != 1 || mounts[0].(map[string]any)["ReadOnly"] != false {
		t.Fatalf("quem baixa: %v", host)
	}
	env := []any{"CA=", "DB_REPOSITORY=ghcr.io/acme/db:2", "HTTPS_PROXY=http://egress:3129", "INSECURE=", "JAVA_DB_REPOSITORY=ghcr.io/acme/java:1"}
	if !reflect.DeepEqual(fake.created["Env"], env) {
		t.Fatalf("ambiente: %v", fake.created["Env"])
	}
	d.Scan.DBRepository = "" // entregue pela instalação: só diz a data
	if _, err := d.UpdateScanDB(t.Context()); err != nil {
		t.Fatal(err)
	}
	if host := fake.created["HostConfig"].(map[string]any); host["NetworkMode"] != "none" {
		t.Fatalf("sem baixar, não tem rede: %v", host)
	}
	fake.code = scanExitNoDB
	if _, err := d.UpdateScanDB(t.Context()); !errors.Is(err, ErrNoScanDB) {
		t.Fatalf("sem base: %v", err)
	}
}

func TestVerificacaoQueFalhaNaoViraResultado(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*scanDocker)
		want   error
	}{
		"Docker antigo":    {func(f *scanDocker) { f.api = "1.47" }, ErrScanUnsupported},
		"versão ilegível":  {func(f *scanDocker) { f.api = "x" }, ErrScanUnsupported},
		"sem versão":       {func(f *scanDocker) { f.refuse = "GET /version" }, nil},
		"sem a base":       {func(f *scanDocker) { f.code = scanExitNoDB }, ErrNoScanDB},
		"erro do Trivy":    {func(f *scanDocker) { f.code = 1 }, nil},
		"saída cortada":    {func(f *scanDocker) { f.out = f.out[:len(f.out)-8] }, errScanOutput},
		"saída sem fim":    {func(f *scanDocker) { f.out = strings.Repeat("x", scanOutputLimit+2) }, errTooLong},
		"não baixou":       {func(f *scanDocker) { f.refuse = "POST /images/create" }, ErrNotFound},
		"Docker sem disco": {func(f *scanDocker) { f.refuse = "POST /volumes/create" }, nil},
		"não apagou":       {func(f *scanDocker) { f.refuse = "DELETE /containers/ra-scan.a" }, nil},
		"não criou":        {func(f *scanDocker) { f.refuse = "POST /containers/create" }, nil},
		"não ligou":        {func(f *scanDocker) { f.refuse = "POST /containers/c1/start" }, nil},
		"não esperou":      {func(f *scanDocker) { f.refuse = "POST /containers/c1/wait" }, nil},
		"não leu":          {func(f *scanDocker) { f.refuse = "GET /containers/c1/logs" }, nil},
	} {
		d, fake := setupScan(t)
		c.change(fake)
		if report, err := d.ScanImage(t.Context(), digestA); err == nil || c.want != nil && !errors.Is(err, c.want) || !report.DBAt.IsZero() {
			t.Errorf("%s: %+v %v", name, report, err)
		}
	}
}
