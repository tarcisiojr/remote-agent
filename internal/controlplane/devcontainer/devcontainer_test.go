package devcontainer

import (
	"reflect"
	"strings"
	"testing"
)

func TestLeOFormatoDevContainer(t *testing.T) {
	f, warnings, err := Parse([]byte(`{
  // comentários e vírgula sobrando são aceitos
  "$schema": "x",
  "name": "API",
  "build": {"dockerfile": "./Dockerfile", "context": ".."},
  "features": {"ghcr.io/devcontainers/features/docker-in-docker:2": {"moby": false}},
  "postStartCommand": ["npm", "it's"],
  "hostRequirements": {"memory": "4GB", "cpus": 2, "storage": "32GB", "gpu": true},
  "remoteUser": "vscode", "containerUser": "dev",
  "postCreateCommand": "x", "forwardPorts": [3000],
  "customizations": {
    "vscode": {"extensions": []},
    "remote-agents": {"description": "d", "agent": "claude", "instructions": ["a", "b"], "checks": [" npm test ", "go build ./..."]},
  },
}`))
	want := File{Name: "API", Description: "d", Build: true, Setup: `'npm' 'it'\''s'`, MemoryMB: 4096, CPUs: 2, DiskGB: 32, Docker: true, Agent: "claude", Instructions: "a\nb", Checks: []string{"npm test", "go build ./..."}}
	if err != nil || !reflect.DeepEqual(f, want) {
		t.Fatalf("%+v %v", f, err)
	}
	got := strings.Join(warnings, "|")
	for _, w := range []string{"build.context", "docker-in-docker.moby", "hostRequirements.gpu", "remoteUser", "postCreateCommand\" foi ignorado: use o Dockerfile", "forwardPorts"} {
		if !strings.Contains(got, w) {
			t.Errorf("faltou o aviso de %s: %s", w, got)
		}
	}
	if len(warnings) != 6 {
		t.Errorf("avisos: %q", warnings)
	}
}

func TestEscreveELeDeVolta(t *testing.T) {
	for _, f := range []File{
		{Name: "Só o nome"},
		{Name: "Completo", Description: "a & b", Image: "img:1", Setup: "a\nb", MemoryMB: 1536, CPUs: 3, Agent: "claude", Instructions: "uma linha"},
		{Name: "Só processadores", CPUs: 1},
		{Name: "Só disco", DiskGB: 40},
		{Name: "Com navegador", Browser: true},
		{Name: "Build", Build: true, Docker: true, MemoryMB: 2048, Instructions: "duas\nlinhas"},
		{Name: "Conferido", Checks: []string{`test -f "a & b"`, "false"}},
	} {
		got, warnings, err := Parse([]byte(Render(f)))
		if err != nil || !reflect.DeepEqual(got, f) || len(warnings) > 0 {
			t.Errorf("%+v virou %+v (%v %v)", f, got, warnings, err)
		}
	}
	if s := Render(File{Name: "a & b", MemoryMB: 2048}); !strings.Contains(s, "a & b") || !strings.Contains(s, `"2gb"`) {
		t.Errorf("texto para edição: %s", s)
	}
}

func TestRecusaOQueNaoVale(t *testing.T) {
	for src, want := range map[string]string{
		`{`: "inválido",
		`{"customizations": {"remote-agents": {"checks": "npm test"}}}`:                                      "uma lista de comandos",
		`{"customizations": {"remote-agents": {"checks": ["a", " "]}}}`:                                      "vazio",
		`{"customizations": {"remote-agents": {"checks": ["a\u0000b"]}}}`:                                    "inválido",
		`{"customizations": {"remote-agents": {"checks": ["` + strings.Repeat("é", 501) + `"]}}}`:            "500 caracteres",
		`{"customizations": {"remote-agents": {"checks": ["1","2","3","4","5","6","7","8","9","10","11"]}}}`: "até 10",
		`[]`:                                     "objeto",
		`null`:                                   "objeto",
		`{"privileged": true}`:                   "privilégios",
		`{"mounts": []}`:                         "volumes",
		`{"features": {"ghcr.io/x/node:1": {}}}`: "Dockerfile",
		`{"features": []}`:                       "objeto",
		`{"features": {"ghcr.io/devcontainers/features/docker-in-docker": 1}}`: "objeto",
		`{"name": 1}`: "um texto",
		`{"image": "a", "build": {"dockerfile": "Dockerfile"}}`: "não os dois",
		`{"build": {}}`:                                          "dockerfile",
		`{"build": {"dockerfile": "outro"}}`:                     "Dockerfile",
		`{"build": {"dockerfile": "Dockerfile", "options": []}}`: "build.options",
		`{"postStartCommand": {"a": "b"}}`:                       "lista",
		`{"hostRequirements": {"memory": "muita"}}`:              "4gb",
		`{"hostRequirements": {"cpus": 0}}`:                      "maior que zero",
		`{"hostRequirements": {"storage": "0gb"}}`:               "20gb",
		`{"hostRequirements": {"storage": 20}}`:                  "20gb",
		`{"hostRequirements": {"cpus": "2"}}`:                    "número inteiro",
		`{"customizations": {"remote-agents": {"agente": "x"}}}`: "não existe",
	} {
		if _, _, err := Parse([]byte(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestConfereODockerfile(t *testing.T) {
	allowed := func(image string) bool { return image == "base:1" }
	ok := "# comentário\nFROM --platform=linux/arm64 base:1 AS Build\nRUN apt-get install \\ \n  # no meio\n  ADD\nFROM base:1\nCOPY --chown=dev --from=build /a /a\nCOPY --from=0 /b /b\nFROM build\n"
	if err := CheckDockerfile(ok, allowed); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		"RUN ls":                            "falta o FROM",
		"FROM":                              "sem imagem",
		"FROM alpine":                       "não está liberada",
		"FROM $X":                           "não está liberada",
		"FRO\\\nM alpine":                   "não está liberada",
		"FROM base:1\nADD http://x /x":      "ADD",
		"FROM base:1\nONBUILD ADD x y":      "ONBUILD",
		"FROM base:1\nAD\\\nD http://x /x":  "ADD",
		"FROM base:1\nRUN <<EOF":            "heredoc",
		"FROM base:1\nAD D x":               "desconhecida",
		"FROM base:1\nCOPY a b":             "--from",
		"FROM base:1\nCOPY --from=evil a b": "não está liberada",
		"# escape=`\nFROM base:1":           "diretiva",
		"#syntax=evil\nFROM base:1":         "diretiva",
	} {
		if err := CheckDockerfile(src, allowed); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", src, err)
		}
	}
}
