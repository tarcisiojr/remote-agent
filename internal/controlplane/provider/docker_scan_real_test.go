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

// Verifica uma imagem com o Docker e o Trivy de verdade, sem internet, com a base de
// e2e/vulndb. A falha está numa pasta fechada de outro dono, e a imagem traz uma
// configuração do Trivy que a esconderia. Mesmas variáveis de TestDockerReal; a
// imagem do verificador, se não estiver guardada, é baixada.
func TestDockerVerificaDeVerdade(t *testing.T) {
	socket, image := os.Getenv("RA_TEST_DOCKER_SOCKET"), os.Getenv("RA_TEST_DOCKER_IMAGE")
	if socket == "" || image == "" {
		t.Skip("sem RA_TEST_DOCKER_SOCKET e RA_TEST_DOCKER_IMAGE")
	}
	tools, err := os.ReadFile("../../../scripts/release/tools.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	db, err := os.ReadFile("../../../e2e/vulndb/trivy.db.gz")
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
	if _, err := d.ScanImage(ctx, built.Digest); err == nil || err.Error() != ErrNoScanDB.Error() {
		t.Fatalf("sem a base: %v", err)
	}
	seed := func(at time.Time) {
		t.Helper()
		script := fmt.Sprintf(`mkdir -p /to/current/db && echo %s | base64 -d | gunzip > /to/current/db/trivy.db && printf '{"Version":2,"NextUpdate":%q,"UpdatedAt":%q,"DownloadedAt":%q}' > /to/current/db/metadata.json`,
			base64.StdEncoding.EncodeToString(db), at.AddDate(0, 0, 1).Format(time.RFC3339), at.Format(time.RFC3339), at.Format(time.RFC3339))
		cid, err := d.createContainer(ctx, "", map[string]any{"Image": image, "User": "0:0", "Entrypoint": []string{"sh", "-c"}, "Cmd": []string{script},
			"HostConfig": map[string]any{"NetworkMode": "none", "Binds": []string{d.Scan.Volume + ":/to"}}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = d.Delete(ctx, cid) }()
		var wait struct{ StatusCode int }
		if err := d.start(ctx, cid); err != nil {
			t.Fatal(err)
		}
		if err := d.do(ctx, http.MethodPost, "/containers/"+cid+"/wait", nil, &wait); err != nil || wait.StatusCode != 0 {
			t.Fatalf("semeando a base: %d %v", wait.StatusCode, err)
		}
	}
	day := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	seed(day)
	report, err := d.ScanImage(ctx, built.Digest)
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
