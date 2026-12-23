package provider

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"remote-agents/internal/ids"
)

// realScan é um verificador de verdade, com um volume só do teste e uma imagem com uma
// falha. Mesmas variáveis de TestDockerReal; a imagem do verificador, se não estiver
// guardada, é baixada.
type realScan struct {
	*Docker
	image string // a de teste, com um shell
	ref   string // a imagem a verificar
}

func setupRealScan(t *testing.T) *realScan {
	t.Helper()
	socket, image := os.Getenv("RA_TEST_DOCKER_SOCKET"), os.Getenv("RA_TEST_DOCKER_IMAGE")
	if socket == "" || image == "" {
		t.Skip("sem RA_TEST_DOCKER_SOCKET e RA_TEST_DOCKER_IMAGE")
	}
	tools, err := os.ReadFile("../../../scripts/release/tools.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	ctx, id := t.Context(), ids.Hex(4)
	d := NewDockerSocket(socket)
	d.Instance = "teste-" + id
	d.Scan = ScanConfig{Image: string(regexp.MustCompile(`(?m)^FROM (\S+trivy\S+)`).FindSubmatch(tools)[1]), Volume: "ra-vulndb-" + d.Instance}
	tag := "ra-teste-verificador:" + id
	t.Cleanup(func() {
		if err := errors.Join(d.DeleteVolume(context.Background(), d.Scan.Volume), d.RemoveImage(context.Background(), tag)); err != nil {
			t.Errorf("sobrou: %v", err)
		}
	})
	built, err := d.BuildImage(ctx, BuildRequest{Tag: tag, Volume: true, Network: "none", MemoryMB: 512, Dockerfile: "FROM " + image + `
USER 0:0
RUN mkdir -p /fechada/node_modules/lodash /tmp && printf '{"name":"lodash","version":"4.17.4"}' > /fechada/node_modules/lodash/package.json \
 && chown -R 4321:4321 /fechada && chmod 0000 /fechada/node_modules/lodash/package.json && chmod 0700 /fechada \
 && printf 'CVE-2099-0002\n' > /.trivyignore && printf 'scan:\n  scanners: []\n' > /trivy.yaml`}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return &realScan{d, image, built.Digest}
}

// run roda um script com a base montada, sem rede, e diz como ele terminou.
func (d *realScan) run(t *testing.T, name, script string) int {
	t.Helper()
	ctx := t.Context()
	query := ""
	if name != "" {
		query = "?name=" + name
	}
	cid, err := d.createContainer(ctx, query, map[string]any{"Image": d.image, "User": "0:0", "Entrypoint": []string{"sh", "-c"}, "Cmd": []string{script},
		"HostConfig": map[string]any{"NetworkMode": "none", "Binds": []string{d.Scan.Volume + ":/db"}}})
	if err != nil {
		t.Error(err)
		return -1
	}
	defer func() { _ = d.Delete(context.WithoutCancel(ctx), cid) }()
	var wait struct{ StatusCode int }
	if err := errors.Join(d.start(ctx, cid), d.do(ctx, http.MethodPost, "/containers/"+cid+"/wait", nil, &wait)); err != nil {
		t.Error(err)
	}
	return wait.StatusCode
}

// seed põe no volume a base de e2e/vulndb, com esta data.
func (d *realScan) seed(t *testing.T, at time.Time) {
	t.Helper()
	db, err := os.ReadFile("../../../e2e/vulndb/trivy.db.gz")
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`mkdir -p /db/current/db && echo %s | base64 -d | gunzip > /db/current/db/trivy.db && printf '{"Version":2,"NextUpdate":%q,"UpdatedAt":%q,"DownloadedAt":%q}' > /db/current/db/metadata.json`,
		base64.StdEncoding.EncodeToString(db), at.AddDate(0, 0, 1).Format(time.RFC3339), at.Format(time.RFC3339), at.Format(time.RFC3339))
	if code := d.run(t, "", script); code != 0 {
		t.Fatalf("semeando a base: %d", code)
	}
}

// Verifica uma imagem com o Docker e o Trivy de verdade, sem internet, com a base de
// e2e/vulndb. A falha está numa pasta fechada de outro dono, e a imagem traz uma
// configuração do Trivy que a esconderia.
func TestDockerVerificaDeVerdade(t *testing.T) {
	d := setupRealScan(t)
	ctx := t.Context()
	if _, err := d.ScanImage(ctx, d.ref); err == nil || err.Error() != ErrNoScanDB.Error() {
		t.Fatalf("sem a base: %v", err)
	}
	day := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	d.seed(t, day)
	report, err := d.ScanImage(ctx, d.ref)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(report.Vulnerabilities, func(v Vulnerability) bool { return v.ID == "CVE-2099-0002" })
	if i < 0 || !report.DBAt.Equal(day) {
		t.Fatalf("a falha escondida não apareceu: %+v", report)
	}
	if v := report.Vulnerabilities[i]; v.Package != "lodash" || v.Version != "4.17.4" || v.Fixed != "4.17.12" || v.Severity != "CRITICAL" {
		t.Fatalf("falha: %+v", v)
	}
	if at, err := d.UpdateScanDB(ctx); err != nil || !at.Equal(day) {
		t.Fatalf("data da base entregue: %v %v", at, err)
	}
}

// Baixar a base leva minutos: a verificação não espera nem a interrompe, e só a troca
// espera quem está lendo.
func TestDockerVerificaDuranteODownload(t *testing.T) {
	d := setupRealScan(t)
	d.seed(t, time.Now().UTC().Add(-48*time.Hour))
	if code := d.run(t, "", "touch -t 202001010000 /db/current/db/metadata.json"); code != 0 {
		t.Fatal("a base precisa parecer velha")
	}
	// Um registry que aceita a conexão e não responde: o download não acaba sozinho.
	mute, err := d.createContainer(t.Context(), "", map[string]any{"Image": d.image, "Entrypoint": []string{"nc", "-lk", "-p", "5000", "-e", "sleep", "300"},
		"HostConfig": map[string]any{"NetworkMode": "none"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Delete(context.Background(), mute) })
	if err := d.start(t.Context(), mute); err != nil {
		t.Fatal(err)
	}
	d.Scan.Network, d.Scan.DBRepository, d.Scan.JavaDBRepository = "container:"+mute, "localhost:5000/acme/db:2", "localhost:5000/acme/java:1"
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := d.UpdateScanDB(ctx); done <- err }()
	downloading := func() bool {
		up, err := d.Running(t.Context(), d.scanName(scanDBContainer))
		return err == nil && up
	}
	for i := 0; !downloading(); i++ {
		if i > 100 {
			t.Fatal("o download não começou")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := d.ScanImage(t.Context(), d.ref); err != nil {
		t.Errorf("verificando durante o download: %v", err)
	}
	if !downloading() {
		t.Error("a verificação interrompeu o download")
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("download: %v", err)
	}

	// Com a base sendo trocada sem parar, nenhuma verificação lê uma pela metade.
	swapping := make(chan int, 1)
	go func() {
		swapping <- d.run(t, "", "set -e; : > /db/lock; until [ -e /db/stop ]; do rm -rf /db/next; cp -r /db/current /db/next\n"+swapScript+"done")
	}()
	for range 6 {
		if report, err := d.ScanImage(t.Context(), d.ref); err != nil || len(report.Vulnerabilities) == 0 {
			t.Errorf("verificando durante a troca: %+v %v", report, err)
		}
	}
	// Quem lê segura a troca, e quem troca segura a leitura.
	if code := d.run(t, "", ": > /db/stop"); code != 0 || <-swapping != 0 {
		t.Error("a troca falhou")
	}
	go d.run(t, "", "exec 9<>/db/lock; flock -x 9; : > /db/held; sleep 4")
	if code := d.run(t, "", "until [ -e /db/held ]; do sleep 0.1; done"); code != 0 {
		t.Fatal("a trava não foi pega")
	}
	started := time.Now()
	if _, err := d.ScanImage(t.Context(), d.ref); err != nil || time.Since(started) < 3*time.Second {
		t.Errorf("a leitura não esperou a troca: %v %v", time.Since(started), err)
	}
}
