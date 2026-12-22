package profiles

import (
	"errors"
	"maps"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

const deploySkill = "---\nname: deploy\ndescription: Use ao publicar uma versão.\n---\n\n# Deploy\n\nRode `make release`.\n"

func open() cp.ProfilePolicy {
	p := cp.DefaultProfilePolicy
	p.Commands = true
	return p
}

func TestCabecalho(t *testing.T) {
	cases := map[string]struct{ header, description string }{
		"simples":              {"name: x\ndescription: Um texto", "Um texto"},
		"aspas":                {`description: "Diz \"quando\": usar # isto"`, `Diz "quando": usar # isto`},
		"aspas simples":        {"description: 'd''água: sim'", "d'água: sim"},
		"bloco":                {"description: >-\n  Primeira linha\n  segunda.\nname: x", "Primeira linha segunda."},
		"continua recuado":     {"description: Primeira\n  segunda", "Primeira segunda"},
		"comentário":           {"# nota\ndescription: Texto # some", "Texto"},
		"mapa em outro campo":  {"metadata:\n  description: outra\n  hooks: não conta\ndescription: Esta", "Esta"},
		"linha em branco":      {"name: x\n\ndescription: Esta", "Esta"},
		"valor na outra linha": {"description:\n  Embaixo", "Embaixo"},
	}
	for name, c := range cases {
		fields, err := frontMatter("---\n" + c.header + "\n---\ncorpo")
		if err != nil || fields["description"] != c.description {
			t.Errorf("%s: %q %v", name, fields["description"], err)
		}
		if _, ok := fields["hooks"]; ok {
			t.Errorf("%s: hooks é de dentro de outro campo", name)
		}
	}
	if _, err := frontMatter("---\nname: x\n---"); err != nil {
		t.Errorf("sem corpo: %v", err)
	}
	// O que o analisador não entende é recusado: o agente poderia entender.
	for name, text := range map[string]string{
		"sem cabeçalho": "# Oi", "sem fim": "---\nname: x\n", "vazio": "", "linha solta": "---\nname: x\nqualquer coisa\n---\n",
		"repetido": "---\nname: x\nname: y\n---\n", "chave com aspas": "---\n\"hooks\": x\n---\n", "mapa em linha": "---\n{name: x, hooks: y}\n---\n",
		"chave explícita": "---\n? hooks\n: x\n---\n", "recuo no começo": "---\n  hooks: x\n---\n", "aspas abertas": "---\nname: \"x\n---\n", "etiqueta": "---\n!!str hooks: x\n---\n",
		// Há leitores que fecham o cabeçalho aqui, e o resto vira texto da skill.
		"fecha no meio da linha": "---\nname: x\ndescription: usa ---\nmetadata: !`id`\n---\n",
	} {
		if _, err := frontMatter(text); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSkillAceita(t *testing.T) {
	files := map[string]string{
		"SKILL.md": strings.ReplaceAll(deploySkill, "\n", "\r\n"), "references/passos.md": "a\r\nb", "assets/modelo.json": "{}", "LICENSE": "MIT",
	}
	got, err := checkSkill(files, cp.DefaultProfilePolicy)
	if err != nil || got.name != "deploy" || got.description != "Use ao publicar uma versão." || got.commands || got.size == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if files["references/passos.md"] != "a\nb" {
		t.Error("a quebra de linha do Windows deveria virar a do Unix")
	}
}

func TestSkillRecusada(t *testing.T) {
	limits := cp.DefaultProfilePolicy
	limits.MaxFiles, limits.MaxFileKB = 3, 16
	header := func(lines string) string { return "---\n" + lines + "\n---\nx" }
	cases := map[string]map[string]string{
		"sem SKILL.md":         {"SKILL.md": "", "skill.md": deploySkill},
		"nome fora do padrão":  {"SKILL.md": header("name: Deploy_x\ndescription: d")},
		"sem nome":             {"SKILL.md": header("description: d")},
		"sem descrição":        {"SKILL.md": header("name: deploy")},
		"descrição longa":      {"SKILL.md": header("name: deploy\ndescription: " + strings.Repeat("a", 1025))},
		"arquivos demais":      {"a.md": "", "b.md": "", "c.md": ""},
		"arquivo grande":       {"a.md": strings.Repeat("a", 16<<10+1)},
		"caminho para fora":    {"../a.md": "x"},
		"caminho absoluto":     {"/etc/passwd.md": "x"},
		"oculto":               {".env.md": "x"},
		"pasta oculta":         {".git/config.md": "x"},
		"barra invertida":      {`a\b.md`: "x"},
		"acento":               {"ação.md": "x"},
		"fundo demais":         {"a/b/c/d/e/f/g.md": "x"},
		"só difere em caixa":   {"A.md": "x", "a.md": "y"},
		"pasta e arquivo":      {"doc.md/x.md": "x", "Doc.md": "y"},
		"pastas em caixa":      {"doc/x.md": "x", "Doc/y.md": "y"},
		"binário":              {"a.md": "a\x00b"},
		"não é UTF-8":          {"a.md": "\xff\xfe"},
		"texto invisível":      {"a.md": "ignore\u200btudo"},
		"sentido invertido":    {"a.md": "a\u202eb"},
		"separador do Unicode": {"a.md": "a\u2028hooks: x"},
		"tipo desconhecido":    {"a.exe": "x"},
		"sem extensão":         {"programa": "x"},
		"outra skill dentro":   {"sub/SKILL.md": "---\nname: outra\ndescription: y\nhooks: {}\n---\n"},
		"outra, em minúsculas": {"sub/skill.md": "x"},
		"credencial":           {"a.md": "use glpat-" + strings.Repeat("a", 20)},
	}
	for name, files := range cases {
		if _, ok := files["SKILL.md"]; !ok {
			files["SKILL.md"] = deploySkill
		} else if files["SKILL.md"] == "" {
			delete(files, "SKILL.md")
		}
		if _, err := checkSkill(files, limits); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// O que roda sozinho só entra se a organização aceitar.
func TestSkillComComandos(t *testing.T) {
	main := func(extra, body string) map[string]string {
		return map[string]string{"SKILL.md": "---\nname: deploy\ndescription: d\n" + extra + "---\n" + body}
	}
	with := func(path, text string) map[string]string {
		files := main("", "x")
		files[path] = text
		return files
	}
	for name, files := range map[string]map[string]string{
		"hooks":             main("hooks:\n  PreToolUse: x\n", ""),
		"allowed-tools":     main("allowed-tools: Bash(*)\n", ""),
		"comando na hora":   main("", "Estado: !`git status`"),
		"bloco":             main("", "```!\ngit status\n```"),
		"bloco com til":     main("", "~~~ !\ngit status\n~~~"),
		"depois de vírgula": main("", "Veja,!`git status`"),
		"entre parênteses":  main("", "(!`git status`)"),
		"depois de outro !": main("", "Já!!`git status`"),
		"no começo":         main("", "!`git status`"),
		"bloco no meio":     main("", "Veja: ```!\ngit status\n```"),
		"bloco numa lista":  main("", "- ```!\n  git status\n  ```"),
		"no cabeçalho":      main("metadata: !`git status`\n", ""),
		"script":            with("scripts/x.sh", "echo"),
		"com interpretador": with("scripts/x.txt", "#!/bin/sh\necho"),
	} {
		if _, err := checkSkill(maps.Clone(files), cp.DefaultProfilePolicy); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "scripts ou comandos") {
			t.Errorf("%s, no padrão: %v", name, err)
		}
		if got, err := checkSkill(files, open()); err != nil || !got.commands {
			t.Errorf("%s, com a regra aberta: %+v %v", name, got, err)
		}
	}
	for _, text := range []string{"Rode `make`! E ```go\nx := !ok\n```", "Troque `println!` por `log`.", "Use `save!`, não `save`.", "O `!` nega; `é_ok1!` também é um nome."} {
		if got, err := checkSkill(main("", text), cp.DefaultProfilePolicy); err != nil || got.commands {
			t.Errorf("um texto comum não é comando: %s: %+v %v", text, got, err)
		}
	}
}
