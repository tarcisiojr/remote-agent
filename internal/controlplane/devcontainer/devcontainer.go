// Package devcontainer lê e escreve blueprints no formato Dev Container
// (https://containers.dev), com o Dockerfile à parte. Só uma parte da
// especificação vale na plataforma: o que enfraqueceria o isolamento da
// sandbox é recusado e o que não tem efeito vira um aviso.
package devcontainer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tailscale/hujson"
)

// Tool é a chave da plataforma em "customizations".
const Tool = "remote-agents"

// File é o que a plataforma usa de um devcontainer.json.
type File struct {
	Name        string
	Description string
	// Image é a imagem pronta; vazia usa a padrão da plataforma.
	Image string
	// Build indica que a imagem vem do Dockerfile.
	Build bool
	// Setup é o script rodado a cada início da sandbox (postStartCommand).
	Setup    string
	MemoryMB int
	CPUs     int
	DiskGB   int
	// Docker pede um Docker próprio da sandbox (feature docker-in-docker).
	Docker bool
	// Browser pede o navegador das sandboxes, que o agente usa pela plataforma.
	Browser bool
	// Agent é o programa das sessões; vazio mantém o atual.
	Agent        string
	Instructions string
	// Size é um tamanho do catálogo da instalação.
	Size string
	// Checks são os comandos que conferem uma versão antes de ela valer.
	Checks []string
}

// Limites de Checks.
const (
	MaxChecks      = 10
	MaxCheckLength = 500
)

// refused explica cada propriedade que não é aceita.
var refused = map[string]string{
	"privileged":        "as sandboxes não têm privilégios extras",
	"capAdd":            "as sandboxes não têm privilégios extras",
	"securityOpt":       "as sandboxes não têm privilégios extras",
	"runArgs":           "as opções do container são definidas pela plataforma",
	"mounts":            "os volumes são definidos pela plataforma",
	"workspaceMount":    "os volumes são definidos pela plataforma",
	"initializeCommand": "nada roda fora da sandbox",
	"dockerComposeFile": "cada sandbox é um container só",
	"dockerFile":        `use "build": {"dockerfile": "Dockerfile"}`,
}

// hints completa o aviso das propriedades ignoradas que têm equivalente.
var hints = map[string]string{
	"onCreateCommand":      "use o Dockerfile ou postStartCommand",
	"updateContentCommand": "use o Dockerfile ou postStartCommand",
	"postCreateCommand":    "use o Dockerfile ou postStartCommand",
	"postAttachCommand":    "use postStartCommand",
	"containerEnv":         "use ENV no Dockerfile",
	"remoteEnv":            "use ENV no Dockerfile",
}

type object = map[string]json.RawMessage

// Parse lê o arquivo (JSON com comentários) e devolve também os avisos sobre o
// que foi ignorado.
func Parse(data []byte) (File, []string, error) {
	std, err := hujson.Standardize(bytes.Clone(data))
	if err != nil {
		return File{}, nil, fmt.Errorf("devcontainer.json inválido: %w", err)
	}
	var root object
	if err := json.Unmarshal(std, &root); err != nil || root == nil {
		return File{}, nil, fmt.Errorf("devcontainer.json precisa ser um objeto JSON")
	}
	p := parser{}
	for _, key := range slices.Sorted(maps.Keys(root)) {
		p.property(key, root[key])
	}
	if p.err == nil && p.file.Build && p.file.Image != "" {
		p.err = fmt.Errorf(`use "image" ou "build", não os dois`)
	}
	return p.file, p.warnings, p.err
}

type parser struct {
	file     File
	warnings []string
	err      error
}

func (p *parser) fail(format string, args ...any) {
	if p.err == nil {
		p.err = fmt.Errorf(format, args...)
	}
}

func (p *parser) ignored(name, hint string) {
	w := fmt.Sprintf("%q foi ignorado", name)
	if hint != "" {
		w += ": " + hint
	}
	p.warnings = append(p.warnings, w)
}

func (p *parser) decode(name string, raw json.RawMessage, out any, want string) {
	if err := json.Unmarshal(raw, out); err != nil {
		p.fail("%q precisa ser %s", name, want)
	}
}

func (p *parser) property(key string, raw json.RawMessage) {
	if why, ok := refused[key]; ok {
		p.fail("%q não é aceito: %s", key, why)
		return
	}
	switch key {
	case "$schema":
	case "name":
		p.decode(key, raw, &p.file.Name, "um texto")
	case "image":
		p.decode(key, raw, &p.file.Image, "um texto")
	case "build":
		p.build(raw)
	case "features":
		p.features(raw)
	case "postStartCommand":
		p.file.Setup = p.command(key, raw)
	case "hostRequirements":
		p.requirements(raw)
	case "customizations":
		p.customizations(raw)
	case "remoteUser", "containerUser":
		var user string
		p.decode(key, raw, &user, "um texto")
		if user != "dev" {
			p.ignored(key, `as sandboxes usam sempre "dev"`)
		}
	default:
		p.ignored(key, hints[key])
	}
}

// DockerFeature é a feature oficial que pede Docker dentro do ambiente. A
// plataforma não a instala: fornece um Docker isolado na mesma microVM.
const DockerFeature = "ghcr.io/devcontainers/features/docker-in-docker"

func (p *parser) features(raw json.RawMessage) {
	var o object
	p.decode("features", raw, &o, "um objeto")
	for _, key := range slices.Sorted(maps.Keys(o)) {
		name, _, _ := strings.Cut(key, ":")
		if name != DockerFeature {
			p.fail("a feature %q não é aceita: instale pelo Dockerfile; só %s tem suporte", key, DockerFeature)
			return
		}
		p.file.Docker = true
		var options object
		p.decode("features."+key, o[key], &options, "um objeto")
		for _, option := range slices.Sorted(maps.Keys(options)) {
			p.ignored("features.docker-in-docker."+option, "a plataforma define a versão e as opções")
		}
	}
}

func (p *parser) build(raw json.RawMessage) {
	var o object
	p.decode("build", raw, &o, "um objeto")
	for _, key := range slices.Sorted(maps.Keys(o)) {
		switch key {
		case "dockerfile":
			var name string
			p.decode("build.dockerfile", o[key], &name, "um texto")
			if path.Base(name) != "Dockerfile" {
				p.fail(`"build.dockerfile" precisa ser "Dockerfile"`)
			}
			p.file.Build = true
		case "options", "args", "target":
			p.fail("%q não é aceito", "build."+key)
		default:
			p.ignored("build."+key, "")
		}
	}
	if !p.file.Build {
		p.fail(`"build" precisa de "dockerfile"`)
	}
}

// command aceita o texto (roda no shell) ou a lista de argumentos.
func (p *parser) command(name string, raw json.RawMessage) string {
	var line string
	if json.Unmarshal(raw, &line) == nil {
		return strings.TrimSpace(line)
	}
	var args []string
	p.decode(name, raw, &args, "um texto ou uma lista de textos")
	for i, a := range args {
		args[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(args, " ")
}

var memoryPattern = regexp.MustCompile(`^(\d{1,6})(mb|gb)$`)

func (p *parser) requirements(raw json.RawMessage) {
	var o object
	p.decode("hostRequirements", raw, &o, "um objeto")
	for _, key := range slices.Sorted(maps.Keys(o)) {
		if key == "cpus" {
			p.decode("hostRequirements.cpus", o[key], &p.file.CPUs, "um número inteiro")
			if p.file.CPUs < 1 {
				p.fail(`"hostRequirements.cpus" precisa ser um número inteiro maior que zero`)
			}
			continue
		}
		if key == "storage" {
			p.storage(o[key])
			continue
		}
		if key != "memory" {
			p.ignored("hostRequirements."+key, "")
			continue
		}
		var text string
		p.decode("hostRequirements.memory", o[key], &text, `um texto como "4gb"`)
		m := memoryPattern.FindStringSubmatch(strings.ToLower(text))
		if m == nil {
			p.fail(`"hostRequirements.memory" precisa ser como "4gb" ou "1536mb"`)
			return
		}
		p.file.MemoryMB, _ = strconv.Atoi(m[1])
		if m[2] == "gb" {
			p.file.MemoryMB *= 1024
		}
	}
}

var storagePattern = regexp.MustCompile(`^([1-9]\d{0,5})gb$`)

func (p *parser) storage(raw json.RawMessage) {
	var text string
	p.decode("hostRequirements.storage", raw, &text, `um texto como "20gb"`)
	m := storagePattern.FindStringSubmatch(strings.ToLower(text))
	if m == nil {
		p.fail(`"hostRequirements.storage" precisa ser como "20gb"`)
		return
	}
	p.file.DiskGB, _ = strconv.Atoi(m[1])
}

func (p *parser) customizations(raw json.RawMessage) {
	var tools object
	p.decode("customizations", raw, &tools, "um objeto")
	var mine object
	if own, ok := tools[Tool]; ok { // as de outras ferramentas (ex.: vscode) são normais
		p.decode("customizations."+Tool, own, &mine, "um objeto")
	}
	for _, key := range slices.Sorted(maps.Keys(mine)) {
		name := "customizations." + Tool + "." + key
		switch key {
		case "description":
			p.decode(name, mine[key], &p.file.Description, "um texto")
		case "agent":
			p.decode(name, mine[key], &p.file.Agent, "um texto")
		case "size":
			p.decode(name, mine[key], &p.file.Size, "um texto")
		case "browser":
			p.decode(name, mine[key], &p.file.Browser, "true ou false")
		case "instructions":
			p.file.Instructions = p.lines(name, mine[key])
		case "checks":
			p.file.Checks = p.checks(name, mine[key])
		default:
			p.fail("%q não existe", name)
		}
	}
}

func (p *parser) checks(name string, raw json.RawMessage) []string {
	var list []string
	p.decode(name, raw, &list, "uma lista de comandos")
	if len(list) > MaxChecks {
		p.fail("%q aceita até %d comandos", name, MaxChecks)
	}
	for i, command := range list {
		list[i] = strings.TrimSpace(command)
		switch {
		case list[i] == "":
			p.fail("%q tem um comando vazio", name)
		case utf8.RuneCountInString(list[i]) > MaxCheckLength:
			p.fail("cada comando de %q tem até %d caracteres", name, MaxCheckLength)
		case strings.ContainsRune(list[i], 0):
			p.fail("%q tem um comando inválido", name)
		}
	}
	return list
}

// lines aceita um texto ou uma lista de linhas, mais legível em JSON.
func (p *parser) lines(name string, raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var list []string
	p.decode(name, raw, &list, "um texto ou uma lista de linhas")
	return strings.Join(list, "\n")
}

// Render escreve o arquivo na forma que a interface mostra para edição.
func Render(f File) string {
	type build struct {
		Dockerfile string `json:"dockerfile"`
	}
	type requirements struct {
		CPUs   int    `json:"cpus,omitempty"`
		Memory string `json:"memory,omitempty"`
		Disk   string `json:"storage,omitempty"`
	}
	type custom struct {
		Description  string   `json:"description,omitempty"`
		Agent        string   `json:"agent,omitempty"`
		Size         string   `json:"size,omitempty"`
		Browser      bool     `json:"browser,omitempty"`
		Instructions any      `json:"instructions,omitempty"`
		Checks       []string `json:"checks,omitempty"`
	}
	out := struct {
		Name         string            `json:"name"`
		Image        string            `json:"image,omitempty"`
		Build        *build            `json:"build,omitempty"`
		Features     map[string]object `json:"features,omitempty"`
		Requirements *requirements     `json:"hostRequirements,omitempty"`
		Setup        string            `json:"postStartCommand,omitempty"`
		Custom       map[string]custom `json:"customizations"`
	}{Name: f.Name, Image: f.Image, Setup: f.Setup}
	if f.Build {
		out.Image, out.Build = "", &build{"Dockerfile"}
	}
	if f.Docker {
		out.Features = map[string]object{DockerFeature + ":2": {}}
	}
	if f.MemoryMB > 0 || f.CPUs > 0 || f.DiskGB > 0 {
		out.Requirements = &requirements{CPUs: f.CPUs}
	}
	if f.MemoryMB > 0 {
		out.Requirements.Memory = strconv.Itoa(f.MemoryMB) + "mb"
		if f.MemoryMB%1024 == 0 {
			out.Requirements.Memory = strconv.Itoa(f.MemoryMB/1024) + "gb"
		}
	}
	if f.DiskGB > 0 {
		out.Requirements.Disk = strconv.Itoa(f.DiskGB) + "gb"
	}
	c := custom{Description: f.Description, Agent: f.Agent, Size: f.Size, Browser: f.Browser, Checks: f.Checks}
	if text := strings.TrimSpace(f.Instructions); strings.Contains(text, "\n") {
		c.Instructions = strings.Split(text, "\n")
	} else if text != "" {
		c.Instructions = text
	}
	out.Custom = map[string]custom{Tool: c}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out) // só textos e números: não há como falhar
	return buf.String()
}
