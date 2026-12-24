package policyfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func write(t *testing.T, d Document) string {
	t.Helper()
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func read(t *testing.T, text string) File {
	t.Helper()
	f, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func rules(body string) string {
	return `{"format": "remote-agents/policy", "version": 1, "scope": "organization", "rules": {` + body + `}}`
}

func compare(t *testing.T, now cp.SecurityRules, f File) (cp.SecurityRules, Comparison) {
	t.Helper()
	next, c, err := Compare(now, f)
	if err != nil {
		t.Fatal(err)
	}
	return next, c
}

// keptByRestricted é o que o perfil Restrito deixa como está, e por quê: um número
// fixo poderia afrouxar quem já escolheu um menor.
var keptByRestricted = map[string]string{
	"git.protected":         "a lista é de cada organização",
	"authorship.label":      "identifica, e cada organização tem a sua",
	"sharing.maxSeconds":    "sem convites, não há prazo",
	"sharing.driveSeconds":  "sem controle, não há prazo",
	"blueprints.unfixed":    "impediria quase toda imagem por falhas que ninguém corrigiu",
	"review.maxDiffKB":      "o revisor fica desligado",
	"review.maxMinutes":     "o revisor fica desligado",
	"review.maxComments":    "o revisor fica desligado",
	"fix.maxAttempts":       "a correção do CI fica desligada",
	"fix.logKB":             "a correção do CI fica desligada",
	"recording.keepDays":    "a gravação fica desligada",
	"recording.sessionMB":   "a gravação fica desligada",
	"recording.personMB":    "a gravação fica desligada",
	"split.maxParts":        "dividir tarefas fica desligado",
	"split.parallel":        "dividir tarefas fica desligado",
	"apiTokens.maxDays":     "os tokens ficam desligados",
	"apiTokens.loginDays":   "os tokens ficam desligados",
	"personalTokensOff":     "sem a aplicação de cada servidor cadastrada, ninguém conectaria uma conta",
	"profiles.maxFileKb":    "é tamanho, e não acesso",
	"profiles.maxFiles":     "é tamanho, e não acesso",
	"profiles.maxSkills":    "é tamanho, e não acesso",
	"profiles.maxLevelKb":   "é tamanho, e não acesso",
	"profiles.maxPlaybooks": "é tamanho, e não acesso",

	"profiles.maxMcpServers": "é tamanho, e não acesso",
	"profiles.maxMcpKb":      "é tamanho, e não acesso",
	"profiles.mcpSeconds":    "é tempo, e não acesso",
}

// Uma regra nova não fica de fora em silêncio: ou está na exportação, na comparação e
// nos dois perfis, ou alguém escreveu aqui por que não.
func TestTodaRegraEstaNoArquivo(t *testing.T) {
	all := names("", reflect.TypeFor[cp.SecurityRules]())
	for name := range outside {
		if !slices.Contains(all, name) {
			t.Errorf("%s está em outside e não existe", name)
		}
	}
	if len(Rules())+len(outside) != len(all) {
		t.Errorf("%d no arquivo e %d fora, de %d", len(Rules()), len(outside), len(all))
	}
	factory := factory()
	exported := read(t, write(t, Export(factory)))
	_, all0 := compare(t, factory, exported)
	if all0.Same != len(Rules()) || len(all0.Changes)+len(all0.Kept) > 0 {
		t.Errorf("a exportação não tem todas as regras: %+v", all0)
	}
	for _, name := range Rules() {
		if Profiles()[Standard].values[name] == nil {
			t.Errorf("%s não está no perfil Padrão", name)
		}
		_, kept := keptByRestricted[name]
		if has := Profiles()[Restricted].values[name] != nil; has == kept {
			t.Errorf("%s: ponha no perfil Restrito, ou diga em keptByRestricted por que não (está=%t, fora=%t)", name, has, kept)
		}
	}
	if want := len(Rules()) - len(keptByRestricted); len(Profiles()[Restricted].values) != want {
		t.Errorf("keptByRestricted tem regra que não existe: %d, esperado %d", len(Profiles()[Restricted].values), want)
	}
}

// O perfil Padrão é o que vale numa instalação nova, e por isso serve de padrão.
func TestPadraoIgualAUmaInstalacaoNova(t *testing.T) {
	var chosen cp.SecurityRules
	if err := set(&chosen, Profiles()[Standard].values); err != nil {
		t.Fatal(err)
	}
	if chosen.APITokens != cp.DefaultAPITokenPolicy || chosen.Profiles != cp.DefaultProfilePolicy {
		t.Errorf("tokens ou skills: %+v %+v", chosen.APITokens, chosen.Profiles)
	}
	inForce := func(p cp.TeamPolicy) string {
		data, _ := json.Marshal(cp.EffectiveRules(p, nil))
		return strings.ReplaceAll(string(data), string(cp.FromOrganization), string(cp.FromInstallation))
	}
	if got, want := inForce(chosen.TeamPolicy), inForce(cp.TeamPolicy{}); got != want {
		t.Errorf("Padrão:\n%s\ninstalação nova:\n%s", got, want)
	}
}

// samples são regras bem diferentes entre si, das mais abertas às mais fechadas.
func samples() []cp.SecurityRules {
	open := factory()
	open.TeamPolicy = cp.TeamPolicy{
		MaintainersEdit: true, TeamAccounts: true, TeamAccountsAnyRepo: true, BoardMovers: true, PersonalTokensOff: true,
		Sharing:    cp.Sharing{OutsideTeam: new(true), Drive: new(true), Attachments: new(true), Preview: new(true), MaxSeconds: new(int64(cp.MaxShareSeconds)), DriveSeconds: new(int64(cp.MaxDriveSeconds)), DriveIdleSeconds: new(int64(cp.MaxDriveIdleSeconds))},
		Git:        cp.GitRules{ProtectDefault: new(cp.LevelOff), PushOptions: new(cp.LevelOff)},
		Blueprints: cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)},
		Review:     cp.ReviewRules{ForkLogin: new(true), MaxDiffKB: new(int64(2048))},
		Authorship: cp.Authorship{Label: new("robô"), TeamsChange: true, Commit: new(false)},
		Login:      cp.LoginRules{MaxSeconds: new(int64(cp.MaxLoginSeconds))},
	}
	open.APITokens = cp.APITokenPolicy{Enabled: true, MaxDays: 365}
	open.Profiles.Commands = true
	closed := factory()
	closed.TeamPolicy = cp.TeamPolicy{
		NoWebhooks: true,
		Sharing:    cp.Sharing{Watch: new(false), Suggest: new(false), Changes: new(false), Attachments: new(false), Preview: new(false), Handoff: new(false), MaxSeconds: new(int64(cp.MinShareSeconds)), DriveSeconds: new(int64(cp.MinDriveSeconds)), DriveIdleSeconds: new(int64(cp.MinDriveIdleSeconds))},
		Git:        cp.GitRules{ProtectDefault: new(cp.LevelAll), PushOptions: new(cp.LevelAll), Protected: []string{"release/*"}},
		Sandbox:    cp.SandboxRules{Docker: new(false), Preview: new(false), Browser: new(false), TeamVariables: new(false)},
		Blueprints: cp.BlueprintRules{BlockFrom: new(cp.SeverityMedium), Unfixed: new(true), Unverified: new(true)},
		Review:     cp.ReviewRules{Enabled: new(false), MaxDiffKB: new(int64(1)), MaxMinutes: new(int64(1)), MaxComments: new(int64(1))},
		Login:      cp.LoginRules{MaxSeconds: new(int64(cp.MinLoginSeconds)), IdleSeconds: new(int64(cp.MinIdleSeconds))},
	}
	closed.APITokens = cp.APITokenPolicy{MaxDays: 1, LoginDays: 1}
	closed.Profiles = cp.ProfilePolicy{MaxFileKB: 16, MaxFiles: 1, MaxSkills: 1, MaxLevelKB: 64, MaxPlaybooks: 1, MaxMCPServers: 1, MaxMCPKB: 16, MCPSeconds: 5}
	return []cp.SecurityRules{factory(), open, closed}
}

// Levar as regras de uma instalação a outra dá as mesmas regras, e uma segunda vez não
// muda nada.
func TestExportarEAplicar(t *testing.T) {
	for i, from := range samples() {
		f := read(t, write(t, Export(from)))
		for j, now := range samples() {
			before := now.Revision()
			next, c := compare(t, now, f)
			if now.Revision() != before {
				t.Errorf("%d em %d: comparar mudou as regras de agora", i, j)
			}
			if got, want := write(t, Export(next)), write(t, Export(from)); got != want {
				t.Errorf("%d em %d: ficou %s, esperado %s", i, j, got, want)
			}
			if len(c.Changes)+c.Same != len(Rules()) || (len(c.Changes) == 0) != (i == j) {
				t.Errorf("%d em %d: %+v", i, j, c)
			}
			if _, again := compare(t, next, f); len(again.Changes) != 0 {
				t.Errorf("%d em %d: a segunda vez ainda muda %+v", i, j, again.Changes)
			}
		}
	}
}

func TestRestritoNuncaAfrouxa(t *testing.T) {
	for i, now := range samples() {
		next, c := compare(t, now, Profiles()[Restricted])
		for _, change := range c.Changes {
			if change.Direction == cp.Loosened {
				t.Errorf("de %d: %+v", i, change)
			}
		}
		if err := next.Check(); err != nil {
			t.Errorf("de %d: %v", i, err)
		}
		// Quem já escolheu um prazo menor fica com ele, e a comparação não diz que o
		// perfil não tem valor para a regra.
		var stricter []Value
		if cp.EffectiveLogin(now.Login).MaxSeconds.Value == cp.MinLoginSeconds {
			stricter = []Value{{"login.idleSeconds", float64(cp.MinIdleSeconds)}, {"login.maxSeconds", float64(cp.MinLoginSeconds)}}
		}
		slices.SortFunc(c.Stricter, func(a, b Value) int { return strings.Compare(a.Rule, b.Rule) })
		if !slices.Equal(c.Stricter, stricter) {
			t.Errorf("de %d: já mais fechadas %+v", i, c.Stricter)
		}
		for _, v := range c.Kept {
			if keptByRestricted[v.Rule] == "" {
				t.Errorf("de %d: %s tem valor no perfil", i, v.Rule)
			}
		}
		if len(c.Kept) != len(keptByRestricted) {
			t.Errorf("de %d: mantém %+v", i, c.Kept)
		}
	}
}

// O que não muda continua sem escolha: segue o padrão se ele mudar numa versão nova.
func TestSoGravaOQueMuda(t *testing.T) {
	next, c := compare(t, factory(), Profiles()[Standard])
	if len(c.Changes) != 0 || !reflect.DeepEqual(next, factory()) {
		t.Errorf("o Padrão numa instalação nova: %+v %+v", c.Changes, next)
	}
	next, c = compare(t, factory(), read(t, rules(`"sandbox": {"docker": false, "preview": true}, "git": {"protected": [ ]}`)))
	want := factory()
	want.Sandbox.Docker = new(false)
	if !reflect.DeepEqual(next, want) || c.Same != 2 || len(c.Kept) != len(Rules())-3 {
		t.Errorf("%+v %+v", next, c)
	}
	if got := fmt.Sprint(c.Audit()); got != "[sandbox.docker de true para false]" {
		t.Error(got)
	}
	if i := slices.IndexFunc(c.Kept, func(v Value) bool { return v.Rule == "git.pushOptions" }); i < 0 || c.Kept[i].Value != "tasks" {
		t.Errorf("o que fica diz o valor de agora: %+v", c.Kept)
	}
	_, c = compare(t, factory(), read(t, rules(`"git": {"protectDefault": "off"}, "authorship": {"label": "robô"}`)))
	if got := fmt.Sprint(c.Audit()); got != `[authorship.label de "" para robô git.protectDefault de all para off (afrouxou)]` {
		t.Error(got)
	}
}

func TestArquivoRecusado(t *testing.T) {
	for name, c := range map[string]struct{ text, where string }{
		"vazio":                      {"", "arquivo: não é um JSON válido, perto da linha 1"},
		"cortado":                    {rules(`"noWebhooks": true`)[:100], "arquivo: não é um JSON válido, perto da linha 1"},
		"não é objeto":               {`[]`, "arquivo: era esperado um objeto"},
		"valor torto":                {rules("\n\n\"noWebhooks\": sim"), "perto da linha 3"},
		"chave torta":                {`{1: 2}`, "arquivo: não é um JSON válido, perto da linha 1"},
		"dois arquivos":              {rules(`"noWebhooks": true`) + `{}`, "não é um JSON válido"},
		"grande":                     {strings.Repeat(" ", MaxSize) + rules(`"noWebhooks": true`), "passa de 64 KB"},
		"outra codificação":          {"{\"\xff\": 1}", "UTF-8"},
		"outro formato":              {`{"name": "acme"}`, "format: este arquivo não é"},
		"sem versão":                 {`{"format": "remote-agents/policy"}`, "version: informe"},
		"versão mais nova":           {`{"format": "remote-agents/policy", "version": 2, "novo": {"a": {}}}`, "lê até a 1; atualize"},
		"só a versão mais nova":      {`{"format": "remote-agents/policy", "version": 2}`, "lê até a 1; atualize"},
		"de um time":                 {`{"format": "remote-agents/policy", "version": 1, "scope": "team", "rules": {"noWebhooks": true}}`, "scope: só se aplica"},
		"sem regras":                 {rules(""), "rules: o arquivo não tem nenhuma regra"},
		"regra desconhecida":         {rules(`"noWebhooks": true, "sandbox": {"gpu": true}`), "rules.sandbox.gpu: regra desconhecida"},
		"assunto vazio desconhecido": {rules(`"noWebhooks": true, "gpu": {}`), "rules.gpu: regra desconhecida"},
		"campo fora das regras":      {`{"format": "remote-agents/policy", "version": 1, "scope": "organization", "nota": "x", "rules": {"noWebhooks": true}}`, "nota: regra desconhecida"},
		"outras maiúsculas":          {rules(`"NoWebhooks": true`), "rules.NoWebhooks: regra desconhecida"},
		"nome com ponto":             {rules(`"sandbox.docker": true`), "sem ponto no nome"},
		"repetida":                   {rules(`"noWebhooks": true, "noWebhooks": false`), "rules.noWebhooks: aparece duas vezes"},
		"assunto repetido":           {rules(`"git": {"protected": []}, "git": {"protected": ["a"]}`), "rules.git: aparece duas vezes"},
		"grupo que não é objeto":     {rules(`"git": 5`), "rules.git: era esperado um objeto"},
		"regras que não são objeto":  {`{"format": "remote-agents/policy", "version": 1, "scope": "organization", "rules": 5}`, "rules: era esperado um objeto"},
		"branch invisível":           {rules(`"git": {"protected": ["main\u200b"]}`), "rules.git.protected"},
		"só dos times":               {rules(`"noTeamAccounts": true`), "rules.noTeamAccounts: não vai no arquivo da organização"},
		"tempos":                     {rules(`"limits": {"doneKeep": 0}`), "rules.limits"},
		"funda demais":               {rules(`"git": {"protected": {"a": {"b": 1}}}`), "rules.git.protected: o tipo"},
		"listas sem fim":             {rules(`"git": {"protected": ` + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + `}`), "arquivo: não é um JSON válido"},
		"nulo":                       {rules(`"sandbox": {"docker": null}`), "rules.sandbox.docker: não tem valor"},
		"outro tipo":                 {rules(`"sandbox": {"docker": "sim"}`), "rules.sandbox.docker: o tipo"},
		"número quebrado":            {rules(`"review": {"maxMinutes": 1.5}`), "rules.review.maxMinutes: o tipo"},
		"fora do intervalo":          {rules(`"review": {"maxMinutes": 121}`), "rules.review.maxMinutes: o tempo da revisão, em minutos, vai de 1 a 120"},
		"nível que não existe":       {rules(`"git": {"protectDefault": "talvez"}`), "rules.git.protectDefault: as regras de push"},
		"branch inválido":            {rules(`"git": {"protected": ["*"]}`), "rules.git.protected"},
		"branch nulo":                {rules(`"git": {"protected": [null]}`), "rules.git.protected"},
		"tokens":                     {rules(`"apiTokens": {"maxDays": 0}`), "rules.apiTokens.maxDays: a validade"},
	} {
		_, err := Parse([]byte(c.text))
		if !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), c.where) {
			t.Errorf("%s: %v, esperado %q", name, err, c.where)
		}
	}
	// Um nome enorme ou com caracteres de controle não vai inteiro para a mensagem.
	_, err := Parse([]byte(rules(`"\u202e` + strings.Repeat("x", 5000) + `": 1`)))
	if err == nil || len(err.Error()) > 400 || strings.Contains(err.Error(), "\u202e") {
		t.Errorf("mensagem: %.500v", err)
	}
}

// A demonstração e os testes da interface usam os mesmos perfis: por eles, uma regra
// nova sem nome na tela falha lá.
func TestInterfaceTemOsMesmosPerfis(t *testing.T) {
	data, err := os.ReadFile("../../../web/src/lib/policy-profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Standard, Restricted map[string]any
		// Sideless são as que não abrem nem fecham: as outras precisam dizer o risco.
		Sideless []string
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := got
	for name, at := range map[string]*map[string]any{Standard: &want.Standard, Restricted: &want.Restricted} {
		text, _ := json.Marshal(Profiles()[name].Document())
		var d Document
		_ = json.Unmarshal(text, &d)
		*at = d.Rules
	}
	want.Sideless = slices.DeleteFunc(slices.Clone(Rules()), cp.HasDirection)
	if !reflect.DeepEqual(got, want) {
		expected, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("web/src/lib/policy-profiles.json deveria ser:\n%s", expected)
	}
}
