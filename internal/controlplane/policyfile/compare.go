package policyfile

import (
	"embed"
	"encoding/json"
	"sync"

	cp "remote-agents/internal/controlplane"
)

// Change é uma regra que o arquivo muda.
type Change struct {
	// Rule é o nome dela na API: "git.protected".
	Rule string `json:"rule"`
	// From e To são o valor de agora e o do arquivo.
	From any `json:"from"`
	To   any `json:"to"`
	// Direction diz se ela ficou mais aberta: "loosened", "tightened" ou, sem lado, "changed".
	Direction cp.Direction `json:"direction"`
}

// Value é uma regra e o valor dela.
type Value struct {
	Rule  string `json:"rule"`
	Value any    `json:"value"`
}

// Comparison é o que muda se o arquivo for aplicado.
type Comparison struct {
	// Revision é a das regras comparadas e a do arquivo: aplicar exige a mesma.
	Revision string `json:"revision"`
	// Changes são as regras que mudam.
	Changes []Change `json:"changes"`
	// Kept são as que o arquivo não traz: ficam como estão.
	Kept []Value `json:"kept"`
	// Stricter são as que já são mais fechadas que no perfil Restrito, que só fecha: também
	// ficam como estão.
	Stricter []Value `json:"stricter"`
	// Same é quantas o arquivo traz com o valor que já vale.
	Same int `json:"same"`
	// BlockedBlueprints é quantos blueprints em uso deixariam de abrir sandboxes novas,
	// pela imagem que têm.
	BlockedBlueprints int `json:"blockedBlueprints"`
	// NeedsOwnFactor diz que quem compara precisa ligar antes o próprio segundo fator: aplicar
	// será recusado.
	NeedsOwnFactor bool `json:"needsOwnFactor"`
}

// Audit são as mudanças para a auditoria.
func (c Comparison) Audit() []cp.RuleChange {
	out := make([]cp.RuleChange, 0, len(c.Changes))
	for _, change := range c.Changes {
		out = append(out, cp.RuleChange{Rule: change.Rule, From: text(change.From), To: text(change.To), Loosened: change.Direction == cp.Loosened})
	}
	return out
}

func text(value any) string {
	if s, ok := value.(string); ok && s != "" {
		return s
	}
	data, _ := json.Marshal(value) // veio de um JSON: não falha
	return string(data)
}

// Compare diz o que o arquivo muda em now, e devolve as regras como ficariam. Só
// grava como escolha da organização o que muda: o resto continua seguindo quem seguia.
func Compare(now cp.SecurityRules, f File) (cp.SecurityRules, Comparison, error) {
	out := Comparison{Revision: now.Revision() + "-" + f.digest(), Changes: []Change{}, Kept: []Value{}, Stricter: []Value{}}
	before, changed := inForce(now), values{}
	for _, name := range Rules() {
		to, ok := f.values[name]
		switch {
		case !ok:
			out.Kept = append(out.Kept, Value{name, plain(before[name])})
		case string(to) == string(before[name]):
			out.Same++
		case f.onlyCloses && loosens(now, name, to):
			out.Stricter = append(out.Stricter, Value{name, plain(before[name])})
		default:
			changed[name] = to
			out.Changes = append(out.Changes, Change{Rule: name, From: plain(before[name]), To: plain(to)})
		}
	}
	next, err := clone(now)
	if err == nil {
		err = set(&next, changed)
	}
	if err != nil {
		return cp.SecurityRules{}, Comparison{}, err
	}
	for i, c := range out.Changes {
		out.Changes[i].Direction = cp.DirectionOf(c.Rule, now, next)
	}
	return next, out, nil
}

// loosens diz se trocar só esta regra a deixaria mais aberta.
func loosens(now cp.SecurityRules, name string, to json.RawMessage) bool {
	next, err := clone(now)
	if err == nil {
		err = set(&next, values{name: to})
	}
	return err == nil && cp.DirectionOf(name, now, next) == cp.Loosened
}

// clone copia as regras, para que gravar num ponteiro da cópia não mude as de agora.
func clone(r cp.SecurityRules) (out cp.SecurityRules, err error) {
	data, err := json.Marshal(r)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}

func plain(raw json.RawMessage) (out any) {
	_ = json.Unmarshal(raw, &out) // já foi conferido
	return out
}

// Os perfis que vêm com a plataforma.
const (
	// Standard é igual a uma instalação nova.
	Standard = "standard"
	// Restricted fecha o que dá para fechar sem saber da instalação.
	Restricted = "restricted"
)

//go:embed profiles/*.json
var files embed.FS

// Profiles são os perfis prontos, pelo nome. São arquivos como os outros.
var Profiles = sync.OnceValue(func() map[string]File {
	out := map[string]File{}
	for _, name := range []string{Standard, Restricted} {
		data, err := files.ReadFile("profiles/" + name + ".json")
		if err != nil {
			panic(err)
		}
		if out[name], err = Parse(data); err != nil {
			panic("perfil " + name + ": " + err.Error())
		}
	}
	out[Restricted] = File{values: out[Restricted].values, onlyCloses: true}
	return out
})
