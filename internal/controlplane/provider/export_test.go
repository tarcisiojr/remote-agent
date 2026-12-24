package provider

import (
	"strings"
	"testing"
)

// Simulated são os dois providers contra um Docker e um cluster de mentira, para
// os testes que passam pelo control plane. O segundo valor devolve o ambiente que
// o container da sandbox tem agora.
func Simulated() map[string]func(t *testing.T) (Provider, func(ref string) map[string]string) {
	return map[string]func(t *testing.T) (Provider, func(ref string) map[string]string){
		"docker":     simulatedDocker,
		"kubernetes": simulatedKube,
	}
}

func simulatedKube(t *testing.T) (Provider, func(string) map[string]string) {
	k, fake := setupKube(t)
	fake.message = "[]" // nenhum login guardado
	return k, func(ref string) map[string]string {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		out := map[string]string{}
		data, _ := fake.objects["secrets/"+ref]["stringData"].(map[string]any)
		for name, value := range data {
			out[name], _ = value.(string)
		}
		return out
	}
}

func simulatedDocker(t *testing.T) (Provider, func(string) map[string]string) {
	d, fake := setup(t)
	fake.output = "[]" // nenhum login guardado
	return d, func(ref string) map[string]string {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		out := map[string]string{}
		vars, _ := fake.containers[ref]["Env"].([]any)
		for _, v := range vars {
			name, value, _ := strings.Cut(v.(string), "=")
			out[name] = value
		}
		return out
	}
}
