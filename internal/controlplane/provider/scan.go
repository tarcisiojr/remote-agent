package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// ScanConfig diz como as imagens são verificadas.
type ScanConfig struct {
	// Image é o verificador, sempre por digest: a etiqueta de uma versão publicada
	// pode passar a apontar para outra coisa. Vazia desliga a verificação.
	Image string
	// Volume guarda a base de falhas.
	Volume string
	// DBRepository e JavaDBRepository são de onde a base é baixada. Vazios, a
	// instalação a entrega por conta própria no volume.
	DBRepository, JavaDBRepository string
	// Network e Proxy são a saída de quem baixa a base, separada da das sandboxes.
	// Quem verifica não tem rede. No Kubernetes, vale só o proxy.
	Network, Proxy string
	// CA são certificados a mais, em PEM, para redes que inspecionam o TLS.
	CA string
}

// ImageScanner é implementado pelos providers que sabem verificar imagens. A
// verificação nunca roda onde a imagem foi construída: um Dockerfile poderia forjar
// o resultado.
type ImageScanner interface {
	// CanScan diz se a instalação tem um verificador.
	CanScan() bool
	// ScanImage procura falhas conhecidas na imagem, dada por ImageRef.
	ScanImage(ctx context.Context, ref string) (ScanReport, error)
	// UpdateScanDB baixa a base de falhas, se a guardada já tem quase um dia, e diz de
	// quando ela é. A que não abre não toma o lugar da anterior.
	UpdateScanDB(ctx context.Context) (time.Time, error)
}

var (
	// ErrNoScanDB: a base de falhas ainda não está no volume.
	ErrNoScanDB = errors.New("a base de falhas ainda não está nesta instalação")
	// ErrScanNothing: a imagem não tem sistema nem pacotes, como a de um agente que é só
	// um executável. Não é uma falha, mas também não diz que ela não tem problemas.
	ErrScanNothing = errors.New("nenhum sistema nem pacote reconhecido na imagem")
	// ErrScanUnsupported: o Docker é antigo demais para montar uma imagem.
	ErrScanUnsupported = errors.New("verificar imagens exige o Docker 28 ou mais novo")
)

const (
	scanMemoryMB  = 2048
	scanPidsLimit = 256
	scanTimeout   = 10 * time.Minute
	updateTimeout = 30 * time.Minute
	scanExitNoDB  = 44
)

// trivyScript recebe o comando do Trivy e o alvo. Uma linha por falha, no lugar do
// JSON dele: com as descrições, o de uma imagem comum passa de 10 MB, mais do que o
// registro de um pod guarda. A última linha prova que nada foi cortado. Nenhuma
// configuração da imagem é lida: o comando roda em /tmp. A trava é da leitura inteira: o
// Trivy abre a base Java só quando precisa, e não pode achar outra no lugar.
const trivyScript = `set -eu
kind="$1"
shift
if [ -e /db/lock ]; then exec 9</db/lock; flock -s 9; fi
[ -f /db/current/db/metadata.json ] || exit ` + "44" + `
mkdir -p /tmp/c
ln -s /db/current/db /tmp/c/db
if [ -d /db/current/java-db ]; then ln -s /db/current/java-db /tmp/c/java-db; fi
cat > /tmp/lines.tpl <<'END'
{{ range . }}{{ dict "class" (toString .Class) "type" (toString .Type) | toJson }}
{{ range .Vulnerabilities }}{{ dict "id" .VulnerabilityID "package" .PkgName "version" .InstalledVersion "fixed" .FixedVersion "severity" .Severity "title" (trunc 200 .Title) "url" .PrimaryURL | toJson }}
{{ end }}{{ end }}{"end":true}
END
cd /tmp
{ trivy version --cache-dir /tmp/c --format json | tr -d '\n'; echo; } 2>/tmp/err || { tail -c 1000 /tmp/err; exit 1; }
trivy "$kind" --quiet --cache-dir /tmp/c --cache-backend memory --scanners vuln --timeout 10m \
  --format template --template @/tmp/lines.tpl --skip-db-update --skip-java-db-update --offline-scan "$@" 2>/tmp/err || {
  code=$?
  tail -c 1000 /tmp/err
  exit "$code"
}
`

// updateScript baixa a base para o lado, abre-a verificando o próprio contêiner e só
// então a troca. O arquivo temporário do download também vai para o volume: /tmp é
// memória. Só a troca espera quem está lendo: o download, que leva minutos, não para
// ninguém. No fim, diz de quando é a base que ficou.
const updateScript = `set -eu
cd /tmp
export TRIVY_SKIP_VERSION_CHECK=true TRIVY_DISABLE_TELEMETRY=true
if [ -n "$CA" ]; then
  mkdir -p /tmp/ca
  printf '%s\n' "$CA" > /tmp/ca/extra.pem
  export SSL_CERT_DIR=/etc/ssl/certs:/tmp/ca
fi
if [ ! -e /db/current ] && [ -e /db/old ]; then mv /db/old /db/current; fi # parou no meio da troca
if [ -n "$DB_REPOSITORY" ] && [ -z "$(find /db/current/db/metadata.json -mmin -1200 2>/dev/null)" ]; then
  rm -rf /db/next
  trap 'rm -rf /db/next' EXIT
  mkdir -p /db/next/tmp
  [ -e /db/lock ] || : > /db/lock
  fetch() { TMPDIR=/db/next/tmp trivy image --quiet --cache-dir /db/next $INSECURE "$@" >&2; }
  fetch --download-db-only --db-repository "$DB_REPOSITORY"
  fetch --download-java-db-only --java-db-repository "$JAVA_DB_REPOSITORY"
  rm -rf /db/next/tmp
  trivy rootfs --quiet --cache-dir /db/next --cache-backend memory --scanners vuln --skip-db-update --skip-java-db-update --offline-scan /usr/local >/dev/null
` + swapScript + `fi
[ -f /db/current/db/metadata.json ] || exit ` + "44" + `
trivy version --cache-dir /db/current --format json | tr -d '\n'
`

// swapScript põe /db/next no lugar de /db/current, sem ninguém lendo.
const swapScript = `  rm -rf /db/old
  exec 9<>/db/lock
  flock -x 9
  if [ -e /db/current ]; then mv /db/current /db/old; fi
  mv /db/next /db/current
  flock -u 9
  rm -rf /db/old
`

// updateEnv é o ambiente de updateScript. insecure aceita um registry sem TLS.
func (c ScanConfig) updateEnv(insecure bool) map[string]string {
	env := map[string]string{"DB_REPOSITORY": c.DBRepository, "JAVA_DB_REPOSITORY": c.JavaDBRepository, "INSECURE": "", "CA": c.CA}
	if c.Proxy != "" {
		env["HTTPS_PROXY"] = c.Proxy
	}
	if insecure {
		env["INSECURE"] = "--insecure"
	}
	return env
}

// scanError traduz a saída de um verificador que falhou. O texto dele vem de uma
// imagem qualquer: só vai ao registro do servidor, limpo e curto.
func scanError(code int, out []byte) error {
	if code == scanExitNoDB {
		return ErrNoScanDB
	}
	if len(out) > 1000 {
		out = out[len(out)-1000:]
	}
	return fmt.Errorf("o verificador terminou com o código %d: %s", code, strings.TrimSpace(plainText(string(out), 1000)))
}

// scanDBDate lê a data da base no que updateScript imprimiu: a última linha.
func scanDBDate(out []byte) (time.Time, error) {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	return parseDBDate(lines[len(lines)-1])
}

// errTooLong é uma saída maior que a esperada.
var errTooLong = errors.New("a saída do verificador passou do limite")

// limitedBuffer guarda até max bytes e recusa o resto. O buffer não é embutido: com
// o ReadFrom dele, io.Copy passaria por cima do limite.
type limitedBuffer struct {
	data bytes.Buffer
	max  int
}

func (b *limitedBuffer) Bytes() []byte { return b.data.Bytes() }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > b.max {
		return 0, errTooLong
	}
	return b.data.Write(p)
}

var _ io.Writer = (*limitedBuffer)(nil)
