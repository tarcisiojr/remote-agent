package cilog

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestLimpaOLog(t *testing.T) {
	for name, c := range map[string]struct {
		raw, want string
		cut       bool
	}{
		"cores":                  {"\x1b[31;1mFAIL\x1b[0m a_test.go", "FAIL a_test.go", false},
		"título e área":          {"a\x1b]52;c;ZWNobw==\x07b\x1b]0;x\x1b\\c", "abc", false},
		"sequência sem fim":      {"a\x1b]0;sem fim\nb", "a\nb", false},
		"CSI de 8 bits":          {"a\u009b2Jb", "ab", false},
		"sobrescrever a linha":   {"10%\r100%\nfim", "10%\n100%\nfim", false},
		"invisíveis":             {"a\u200bb\u202ec\x00\x08d", "abcd", false},
		"hora do GitHub":         {"2026-01-02T03:04:05.1234567Z erro", "erro", false},
		"seção do GitLab":        {"section_start:1700000000:step_script[collapsed=true]\r\x1b[0Kerro", "erro", false},
		"primeira linha cortada": {"resto-de-um-segredo\nerro", "erro", true},
		"uma linha só cortada":   {"resto", "", true},
		"UTF-8 quebrado":         {"a\xffb", "ab", false},
	} {
		if got := Clean([]byte(c.raw), 1000, c.cut); got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
	}
	if got := Clean([]byte("primeira linha\nsegunda linha\nterceira"), 20, false); got != "terceira" {
		t.Errorf("fica o fim, em linhas inteiras: %q", got)
	}
	if got := Clean([]byte(strings.Repeat("ç", 100)), 11, false); len(got) > 11 || strings.Contains(got, "\ufffd") {
		t.Errorf("corte no meio de uma letra: %q", got)
	}
}

func TestEscondeCredenciais(t *testing.T) {
	const leak = "S3gr3d0Muit0Secret0"
	// Em pedaços, para o verificador de segredos do repositório não os tomar por verdadeiros.
	const begin, aws = "-----BEGIN ", "AKIA"
	for _, line := range []string{
		"DB_PASSWORD=" + leak, `{"api_key": "` + leak + `"}`, "token: " + leak, "export AWS_SECRET_ACCESS_KEY='" + leak + " x'",
		"Authorization: Basic " + leak, "https://ana:" + leak + "@git.example.com/x", "curl https://x.example.com/?sig=" + leak,
		"npm_" + leak, "glrt-" + leak, "xoxb-" + leak, "eyJhbGciOiJI." + leak + "." + leak, "SENHA_DO_BANCO=" + leak,
		begin + "RSA PRIVATE KEY-----\n" + leak + "\n-----END RSA PRIVATE KEY-----", begin + "PRIVATE KEY-----\n" + leak,
		leak + "\n-----END OPENSSH PRIVATE KEY-----", "\x1b[1mTOK\x1b[0mEN=" + leak, "to\u200bken=" + leak,
	} {
		got := Clean([]byte("antes\n"+line+"\n"), 1000, false)
		if strings.Contains(got, leak) {
			t.Errorf("%q deixou passar: %q", line, got)
		}
	}
	if got := Clean([]byte(aws+"ABCDEFGHIJKLMNOP"), 100, false); got != "***" {
		t.Errorf("chave da AWS: %q", got)
	}
	const harmless = "a_test.go:12: esperava 3, veio 4\nFAIL acme/api 0.01s"
	if got := Clean([]byte(harmless), 1000, false); got != harmless {
		t.Errorf("mudou um log comum: %q", got)
	}
}

// Os casos vêm de logs comuns. leak não pode sobrar, nem em parte.
func TestEscondeCredenciaisComuns(t *testing.T) {
	const leak = "S3gr3d0Muit0Secret0"
	b64 := base64.StdEncoding.EncodeToString
	for name, line := range map[string]string{
		"DB_PASS":               "DB_PASS=" + leak,
		"dbPass":                "dbPass: " + leak,
		"pass solto":            "pass=" + leak,
		"passphrase":            "passphrase: " + leak,
		"MYSQL_PWD":             "MYSQL_PWD=" + leak,
		"PWD da conexão":        "Server=db;Uid=ana;Pwd=" + leak + ";",
		"--password x":          "deploy --password " + leak + " --env prod",
		"--db-pass=x":           "deploy --db-pass=" + leak,
		"--token entre aspas":   `deploy --token "` + leak + ` x"`,
		"mysql -p":              "mysql -h db -u root -p" + leak + " app",
		"mysqldump -p aspas":    "mysqldump -uroot -p'" + leak + "' app",
		"docker login -p":       "docker login -u ana -p " + leak + " registry.example.com",
		"sshpass":               "sshpass -p " + leak + " ssh ana@example.com",
		"curl -u":               "curl -" + "u ana:" + leak + " https://example.com",
		"Cookie":                "Cookie: a=1; sessao=" + leak,
		"Set-Cookie":            "< set-cookie: id=" + leak + "; HttpOnly",
		"auth do docker":        `{"auths": {"r.example.com": {"auth":"` + leak + `"}}}`,
		"_auth do npm":          "//r.example.com/:_auth=" + leak,
		"senha com vírgula":     "PASSWORD=abc," + leak,
		"senha com ;":           "senha: abc;" + leak,
		"senha com aspas":       `PASSWORD=ab"` + leak,
		"JSON com aspas dentro": `{"password": "ab\"` + leak + `"}`,
		"aspas sem fim":         `PASSWORD="` + leak,
		"@ na senha da URL":     "postgres://ana:p@ss@" + leak + "@db.example.com/x",
		"token em duas linhas":  "glpat-" + leak[:9] + "\n" + leak + "\nfim",
		"valor em duas linhas":  "API_TOKEN=abcdefghijklmnop\n" + leak + "\nfim",
		"base64":                "config: " + b64([]byte("DB_PASSWORD="+leak)),
		"base64 de um JSON":     b64([]byte(`{"auths":{"r.example.com":{"auth":"` + leak + `"}}}`)),
		"base64 em linhas":      wrap(b64([]byte(strings.Repeat("texto comum ", 7) + "DB_PASSWORD=" + leak + strings.Repeat(" e mais", 9)))),
		"JSON num texto":        `"{\"password\":\"` + leak + `\"}"`,
		"base64 de URL":         base64.RawURLEncoding.EncodeToString([]byte("url: https://ana:" + leak + "@git.example.com ??>>")),
	} {
		got := Clean([]byte("antes\n"+line+"\ndepois\n"), 4000, false)
		if strings.Contains(got, leak) || strings.Contains(got, b64([]byte(leak))[:12]) || strings.Contains(name, "base64") && !strings.Contains(got, "***") {
			t.Errorf("%s: deixou passar %q", name, got)
		}
		if !strings.HasPrefix(got, "antes\n") || !strings.HasSuffix(got, "\ndepois") {
			t.Errorf("%s: levou junto as outras linhas: %q", name, got)
		}
	}
}

// wrap quebra o texto como o comando base64.
func wrap(s string) (out string) {
	for ; len(s) > 76; s = s[76:] {
		out += s[:76] + "\n"
	}
	return out + s
}

// O que um agente precisa ler para corrigir continua no log.
func TestNaoEscondeOQueNaoECredencial(t *testing.T) {
	for _, line := range []string{
		"--- PASS: TestTotal (0.00s)", "PASS", "12 passed, 3 failed", "tests passed: 12", "PWD=/builds/acme/api", "bypass: ligado", "compass=norte",
		"see http://localhost:3000/@vite/client", "psql -h db -p 5432 app", "mysql -h db -P 3306 app", "mkdir -p dist/app", "ssh -p 22 example.com",
		"sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", "github.com/acme/api/internal/controlplane/automation/fix_deliver.go:145",
		"go: downloading h1:Ys0dDXEFy8mVYxQ3pZ0cYk1Yx1m9b9s2YxQ3pZ0cYk0=", "author: ana", "internal/token_test.go:145: esperava 3", "secret_test.go:12:5: indefinido", "authentication failed for user ana",
	} {
		if got := Clean([]byte(line), 1000, false); got != line {
			t.Errorf("%q virou %q", line, got)
		}
	}
}

func TestBase64TemLimiteDeCusto(t *testing.T) {
	blob := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("texto comum ", 40)))
	start := time.Now() // folgado: com -race e a máquina ocupada, leva segundos
	Clean([]byte(strings.Repeat(blob+"\n", 128<<10/len(blob))), 32<<10, false)
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("levou %s", d)
	}
}

func TestAImpressaoIgnoraALimpezaDoJob(t *testing.T) {
	after := func(end string) string { return "FAIL api: esperava 3\n" + end }
	github := func(n string) string {
		return after("##[error]Process completed with exit code 1.\n" + strings.Repeat("Post job cleanup "+n+"\n", 50))
	}
	gitlab := func(n string) string {
		return after("Cleaning up project directory and file based variables\n" + strings.Repeat("removendo "+n+"\n", 50))
	}
	for name, log := range map[string]func(string) string{"GitHub": github, "GitLab": gitlab} {
		if Sign("t", log("x")) != Sign("t", log("y")) {
			t.Errorf("%s: a limpeza mudou a impressão", name)
		}
		if Sign("t", log("x")) == Sign("t", strings.Replace(log("x"), "esperava 3", "nulo em total", 1)) {
			t.Errorf("%s: falhas diferentes com a mesma impressão", name)
		}
	}
	if Sign("t", "") != "" || Join([]string{"a", ""}) != "" || Join(nil) != "" {
		t.Error("sem log, não há impressão")
	}
}

func TestImpressaoDaFalha(t *testing.T) {
	a := Sign("test", "a_test.go:12: esperava 3\nFAIL api 0.512s em 9f86d081")
	if a != Sign("test", "a_test.go:15: esperava 3\nFAIL  api 1.2s em 0123abcd") {
		t.Error("a hora e a linha não mudam a falha")
	}
	if a == Sign("lint", "a_test.go:12: esperava 3\nFAIL api 0.512s em 9f86d081") || a == Sign("test", "b_test.go:12: outro erro") {
		t.Error("falhas diferentes com a mesma impressão")
	}
	if Sign("x", strings.Repeat("começo diferente\n", 3)+strings.Repeat("igual\n", 50)) != Sign("x", strings.Repeat("igual\n", 50)) {
		t.Error("só o fim conta")
	}
	b := Sign("lint", "outro erro")
	if Join([]string{a, b}) != Join([]string{b, a}) || Join([]string{a}) == Join([]string{b}) || Join([]string{a}) == Join([]string{a, b}) {
		t.Error("a junção não depende da ordem, e cada job conta")
	}
}
