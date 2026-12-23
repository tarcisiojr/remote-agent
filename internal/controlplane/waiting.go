package controlplane

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Este arquivo tem os tipos da fila das tarefas e a ordem dela. Quem a faz andar é
// automation. Ver ADR 0046.

// Por quantos dias uma tarefa espera na fila. O padrão cobre um mês inteiro sem verba no
// time, e uma folga.
const (
	DefaultWaitDays = 35
	MaxWaitDays     = 90
)

// Como uma pessoa pediu o trabalho de uma tarefa. Vazio, não se sabe, ou ninguém pediu.
const (
	AskedByLabel   = "label"
	AskedByCard    = "card"
	AskedByComment = "comment"
	AskedByIssue   = "issue" // o gatilho escuta toda issue nova
	AskedByBoard   = "board" // o dono ligou o quadro, e o cartão já estava na fila
	// AskedToGoOn não é um pedido: a tarefa já andava, e a plataforma tem algo a dizer ao
	// agente, como a falha do CI. O que a fez existir não se confere de novo.
	AskedToGoOn = "go_on"
)

// TaskAsk é o pedido de trabalho numa tarefa.
type TaskAsk struct {
	By       string // o usuário no servidor de código
	How      string
	IssueSum string // ver IssueSum; vazio, o pedido não trouxe o texto
	// At é a hora do pedido no servidor de código; zero, agora. O evento pode chegar depois de
	// a issue ser fechada, e a ordem dos dois importa.
	At time.Time
}

// TaskWait é o que se guarda de uma tarefa para a fila.
type TaskWait struct {
	// Since é desde quando ela espera; nil, não espera.
	Since *time.Time `json:"-"`
	// Reason é o código do que ela espera; o texto é Task.Detail.
	Reason string `json:"-"`
	// AskedAt é a hora do último pedido, e How e IssueSum, os de TaskAsk.
	AskedAt  *time.Time `json:"-"`
	How      string     `json:"-"`
	IssueSum string     `json:"-"`
	// Restored diz que ela voltou de um backup. A plataforma de onde ele saiu pode tê-la
	// começado depois: uma pessoa precisa confirmar.
	Restored bool `json:"-"`
}

// uploadURL é o começo do endereço de um anexo: o webhook do GitLab o traz completo, e a API,
// só a partir de /uploads/.
var uploadURL = regexp.MustCompile(`https?://[^\s()<>\[\]"']*?/uploads/`)

// IssueSum resume o título e o texto de uma issue, para saber se mudaram. Vazio, os dois
// estão vazios.
func IssueSum(title, body string) string {
	text := strings.TrimSpace(strings.ReplaceAll(title+"\n"+body, "\r\n", "\n"))
	text = uploadURL.ReplaceAllString(text, "/uploads/")
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

// FairOrder põe na ordem da fila as tarefas que esperam, dadas da mais antiga para a mais
// nova: uma de cada gatilho por volta, a começar pelo que está há mais tempo sem vez. Dentro
// de um gatilho vale a chegada. turn é a última vez de cada um; nil, nunca teve.
func FairOrder(tasks []Task, turn func(triggerID string) *time.Time) []Task {
	var ids []string
	lines := map[string][]Task{}
	for _, t := range tasks {
		if _, ok := lines[t.TriggerID]; !ok {
			ids = append(ids, t.TriggerID)
		}
		lines[t.TriggerID] = append(lines[t.TriggerID], t)
	}
	last := func(id string) time.Time {
		if at := turn(id); at != nil {
			return *at
		}
		return time.Time{}
	}
	// Estável: entre os que nunca tiveram vez, a primeira tarefa mais antiga vem antes.
	slices.SortStableFunc(ids, func(a, b string) int { return last(a).Compare(last(b)) })
	out := make([]Task, 0, len(tasks))
	for round := 0; len(out) < len(tasks); round++ {
		for _, id := range ids {
			if round < len(lines[id]) {
				out = append(out, lines[id][round])
			}
		}
	}
	return out
}

// TeamSlots diz quantas sandboxes ainda cabem ligadas no time. limited é falso se ele não
// tem quota. Como Room, só evita a tentativa que não daria certo.
func (s *Service) TeamSlots(ctx context.Context, teamID string) (free int, limited bool, err error) {
	b, err := s.teamBudget(ctx, teamID)
	if err != nil || b.Running == 0 {
		return 0, false, err
	}
	list, err := s.store.ListSandboxes(ctx, sharedWith(teamID))
	return max(0, b.Running-countOn(list)), true, err
}

// waitFor troca o motivo de uma espera sem mexer em quando ela começou.
func waitFor(reason *string, since *time.Time, now string, at time.Time) {
	switch {
	case now == "":
		*since = time.Time{}
	case *reason == "":
		*since = at.UTC()
	}
	*reason = now
}

// WaitDaysOr é o prazo do gatilho, ou o padrão se ele não disse nenhum.
func WaitDaysOr(days int) int { return cmp.Or(days, DefaultWaitDays) }
