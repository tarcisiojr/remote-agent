package cilog

import (
	"strings"
	"testing"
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
