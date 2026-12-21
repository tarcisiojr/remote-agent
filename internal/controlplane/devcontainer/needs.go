package devcontainer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tailscale/hujson"
)

// Needs lê de um devcontainer.json qualquer, como o de um repositório, só o que
// ele pede da máquina: hostRequirements e Docker (a feature docker-in-docker ou
// docker-outside-of-docker, ou um dockerComposeFile). O resto do arquivo não
// importa aqui, e nada nele é recusado, ao contrário de Parse.
//
//	need, err := devcontainer.Needs(data)
//	if err == nil && need.MemoryMB > 4096 { ... }
func Needs(data []byte) (File, error) {
	std, err := hujson.Standardize(bytes.Clone(data))
	if err != nil {
		return File{}, fmt.Errorf("devcontainer.json inválido: %w", err)
	}
	var root object
	if err := json.Unmarshal(std, &root); err != nil || root == nil {
		return File{}, fmt.Errorf("devcontainer.json precisa ser um objeto JSON")
	}
	p := parser{}
	if raw, ok := root["hostRequirements"]; ok {
		p.requirements(raw)
	}
	_, compose := root["dockerComposeFile"]
	p.file.Docker = compose || wantsDocker(root["features"])
	return p.file, p.err
}

// wantsDocker procura, nas features, uma das que dão Docker ao ambiente.
func wantsDocker(raw json.RawMessage) bool {
	var features object
	if json.Unmarshal(raw, &features) != nil {
		return false
	}
	for key := range features {
		name, _, _ := strings.Cut(key, ":")
		if strings.HasSuffix(name, "/docker-in-docker") || strings.HasSuffix(name, "/docker-outside-of-docker") {
			return true
		}
	}
	return false
}
