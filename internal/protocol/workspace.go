package protocol

import "time"

// Estes tipos são a resposta do agentd sobre o workspace. O control plane a
// repassa sem mexer, e a API a descreve por aqui.

// Changes é o que mudou no workspace desde a branch de base.
type Changes struct {
	// Repo é falso quando o workspace não é um repositório git.
	Repo   bool   `json:"repo"`
	Branch string `json:"branch,omitempty"`
	// Sent é o commit em que o servidor de código tem Branch, pelo que o repositório
	// já sabe dele. Vazio, o servidor não a tem; ausente, o agentd é de antes disto.
	Sent *string `json:"sent,omitempty"`
	// Origin é o endereço do servidor de Sent, sem credencial; vazio quando não há um
	// só, como num origin que lê de um repositório e envia a outro.
	Origin string `json:"origin,omitempty"`
	// Base é a branch com que se compara (ex.: origin/main); vazia, só as
	// mudanças ainda não commitadas.
	Base      string       `json:"base,omitempty"`
	Commits   []Commit     `json:"commits"`
	Files     []FileChange `json:"files"`
	Truncated bool         `json:"truncated,omitempty"`
	Activity  []Activity   `json:"activity"`
	// Unsent conta o que só existe no workspace; nil quando não dá para saber.
	Unsent *Unsent `json:"unsent,omitempty"`
}

// Unsent é o trabalho que nenhum repositório remoto tem.
type Unsent struct {
	Commits int `json:"commits"` // de qualquer branch local
	Files   int `json:"files"`   // mudados ou novos; sem repositório, todos
	Stashes int `json:"stashes"`
}

// Commit é um commit da branch que não está na base.
type Commit struct {
	Hash    string    `json:"hash"`
	At      time.Time `json:"at"`
	Subject string    `json:"subject"`
}

// FileChange é um arquivo diferente da base, commitado ou não.
type FileChange struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
}

// FileDiff é o diff de um arquivo, no formato unificado.
type FileDiff struct {
	Path      string `json:"path"`
	Patch     string `json:"patch"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Activity é um passo do agente numa sessão.
type Activity struct {
	At      time.Time `json:"at"`
	Session string    `json:"session,omitempty"`
	Kind    string    `json:"kind"`
	Tool    string    `json:"tool,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	// Subagent marca o passo de um subagente, e não do agente da sessão.
	Subagent bool `json:"subagent,omitempty"`
}
