package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"remote-agents/internal/controlplane/devcontainer"
)

// Resources é o que a sandbox recebeu, como o control plane manda em
// AGENTD_RESOURCES (JSON). DiskGB zero é o padrão da instalação.
type Resources struct {
	MemoryMB int  `json:"memoryMb"`
	CPUs     int  `json:"cpus"`
	DiskGB   int  `json:"diskGb,omitempty"`
	Docker   bool `json:"docker"`
}

// ParseResources lê AGENTD_RESOURCES; vazio ou inválido dá nil, e o aviso
// sobre o devcontainer do repositório não é feito.
func ParseResources(text string) *Resources {
	var r Resources
	if strings.TrimSpace(text) == "" || json.Unmarshal([]byte(text), &r) != nil {
		return nil
	}
	return &r
}

// devcontainerPaths são onde o padrão procura o arquivo, nesta ordem.
var devcontainerPaths = []string{".devcontainer/devcontainer.json", ".devcontainer.json"}

// repoNeedsNote lê o devcontainer.json do repositório e, se ele pede mais do
// que a sandbox tem, devolve o aviso para o contexto do agente. Descobrir isso
// antes de começar evita horas tentando num ambiente que não comporta o projeto.
func (b Bootstrap) repoNeedsNote() (string, error) {
	if b.Resources == nil {
		return "", nil
	}
	for _, name := range devcontainerPaths {
		data, err := os.ReadFile(filepath.Join(b.Workdir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("lendo %s: %w", name, err)
		}
		need, err := devcontainer.Needs(data)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		return shortfallNote(name, need, *b.Resources), nil
	}
	return "", nil
}

// shortfallNote lista o que falta; vazio quando a sandbox atende.
func shortfallNote(name string, need devcontainer.File, have Resources) string {
	var missing []string
	if need.MemoryMB > have.MemoryMB {
		missing = append(missing, fmt.Sprintf("%s de memória (esta tem %s)", gigabytes(need.MemoryMB), gigabytes(have.MemoryMB)))
	}
	if need.CPUs > have.CPUs {
		missing = append(missing, fmt.Sprintf("%d processadores (esta tem %d)", need.CPUs, have.CPUs))
	}
	if have.DiskGB > 0 && need.DiskGB > have.DiskGB {
		missing = append(missing, fmt.Sprintf("%d GB de disco (esta tem %d GB)", need.DiskGB, have.DiskGB))
	}
	if need.Docker && !have.Docker {
		missing = append(missing, "Docker (esta não tem)")
	}
	if len(missing) == 0 {
		return ""
	}
	return "## O repositório pede mais do que esta sandbox tem\n\n" +
		"O " + name + " do repositório pede " + strings.Join(missing, ", ") + ". " +
		"Antes de começar, chame list_blueprints, escolha um que atenda e chame move_to_blueprint, " +
		"a menos que a tarefa claramente não precise disso (por exemplo, só editar documentação)."
}

func gigabytes(mb int) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1024)
}
