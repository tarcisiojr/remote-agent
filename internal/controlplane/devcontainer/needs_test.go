package devcontainer_test

import (
	"reflect"
	"testing"

	"remote-agents/internal/controlplane/devcontainer"
)

func TestNeedsLeSoOQueOArquivoPedeDaMaquina(t *testing.T) {
	cases := map[string]struct {
		in   string
		want devcontainer.File
	}{
		"completo": {
			in:   `{"image": "x", "runArgs": ["--privileged"], "hostRequirements": {"memory": "8gb", "cpus": 4, "storage": "40gb", "gpu": true}}`,
			want: devcontainer.File{MemoryMB: 8192, CPUs: 4, DiskGB: 40},
		},
		"docker por feature": {in: `{"features": {"ghcr.io/devcontainers/features/docker-outside-of-docker:1": {}}}`, want: devcontainer.File{Docker: true}},
		"docker por compose": {in: `{"dockerComposeFile": ["a.yml"]}`, want: devcontainer.File{Docker: true}},
		"outras features":    {in: `{"features": {"ghcr.io/devcontainers/features/go:1": {}}}`},
		"features inválidas": {in: `{"features": []}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := devcontainer.Needs([]byte(c.in))
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Needs = %+v, %v; esperado %+v", got, err, c.want)
			}
		})
	}
	for _, bad := range []string{`{`, `[]`, `{"hostRequirements": {"memory": "8 giga"}}`} {
		if _, err := devcontainer.Needs([]byte(bad)); err == nil {
			t.Errorf("%s deveria falhar", bad)
		}
	}
}
