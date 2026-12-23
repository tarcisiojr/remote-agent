package controlplane

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

const (
	// AuditPatience é por quanto tempo um registro da auditoria espera para chegar ao
	// destino. Um fim de semana com ele fora do ar não pode abrir um buraco.
	AuditPatience = 72 * time.Hour
	// auditGapJoin junta perdas próximas num período só.
	auditGapJoin = 7 * 24 * time.Hour
	// auditLossNotice é de quanto em quanto tempo se conta de novo que um webhook perde
	// registros.
	auditLossNotice = 24 * time.Hour
)

// AuditBy monta o registro do que actor fez, para quem o grava junto da mudança.
func AuditBy(actor User, action, target, detail string) AuditEntry {
	return auditOf(actor, action, target, detail)
}

// AuditGap é o período mais recente em que faltam registros da auditoria no destino.
type AuditGap struct {
	// Since é a hora do primeiro que falta; zero se nunca faltou nenhum.
	Since time.Time `json:"since"`
	// Until é a do último; zero se a cópia ainda está parada.
	Until time.Time `json:"until,omitzero"`
	// ToldAt é quando a última perda foi contada à administração.
	ToldAt time.Time `json:"-"`
}

func (g AuditGap) joins(at time.Time) bool {
	return !g.Since.IsZero() && (g.Until.IsZero() || at.Before(g.Until.Add(auditGapJoin)))
}

// Lose marca que o registro de at não chegou.
func (g AuditGap) Lose(at time.Time) AuditGap {
	if !g.joins(at) {
		g.Since, g.Until = at, at
		return g
	}
	if at.Before(g.Since) {
		g.Since = at
	}
	if !g.Until.IsZero() && at.After(g.Until) {
		g.Until = at
	}
	return g
}

// Open marca que a cópia parou em at.
func (g AuditGap) Open(at time.Time) AuditGap {
	if !g.joins(at) {
		g.Since = at
	}
	g.Until = time.Time{}
	return g
}

// Tell diz se já é hora de contar uma perda, e marca que ela foi contada.
func (g *AuditGap) Tell(now time.Time) bool {
	if now.Sub(g.ToldAt) < auditLossNotice {
		return false
	}
	g.ToldAt = now
	return true
}

// CopiesAudit diz se o webhook leva a auditoria para fora, com as regras p.
func (w Webhook) CopiesAudit(p WebhookPolicy) bool {
	return p.Enabled && w.State == WebhookActive && w.Scope == WebhookOrganization && slices.Contains(w.Events, EventAuditRecorded) && p.Allows(w.Host)
}

// AuditCopies são os webhooks da organização e as regras, antes ou depois de uma mudança.
type AuditCopies struct {
	Policy   WebhookPolicy
	Webhooks map[string]Webhook
}

// Compare diz o que a mudança fez com a cópia da auditoria: os webhooks que pararam, os
// que trocaram de endereço, como eram antes, e os que voltaram, como estão agora.
func (before AuditCopies) Compare(after AuditCopies) (stopped, moved, back []Webhook) {
	for id, w := range before.Webhooks {
		now, ok := after.Webhooks[id]
		switch {
		case !w.CopiesAudit(before.Policy):
			if ok && now.CopiesAudit(after.Policy) {
				back = append(back, now)
			}
		case !ok || !now.CopiesAudit(after.Policy):
			stopped = append(stopped, w)
		case now.URL != w.URL:
			moved = append(moved, w)
		}
	}
	for _, list := range [][]Webhook{stopped, moved, back} {
		slices.SortFunc(list, func(a, b Webhook) int { return cmp.Compare(a.ID, b.ID) })
	}
	return stopped, moved, back
}

// ResumeEntry conta ao destino que voltou, e a quem lê a auditoria, o que faltou nele.
func ResumeEntry(w Webhook, now time.Time) AuditEntry {
	return auditOf(Platform, "webhook.resume", w.ID, fmt.Sprintf("%s: podem faltar registros de %s a %s", w.Name, w.AuditGap.Since.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339)))
}

// WebhookChange é o que uma mudança de webhook ou de regras fez com a cópia da auditoria.
type WebhookChange struct {
	// Left são os destinos que deixaram de recebê-la, como eram antes.
	Left []Webhook
	// Draining diz que o webhook apagado ainda entrega o que já estava na fila. Só
	// depois disso o segredo dele pode sair do cofre.
	Draining bool
}

// DeliveryEnd é o que o fim de uma tentativa causou.
type DeliveryEnd struct {
	Stopped bool // desligou o webhook
	Told    bool // registrou uma perda, que agora se avisa
}

// Aftermath é o que o fim da tentativa r de d faz com a cópia da auditoria de w: o
// período que falta, os registros a gravar e se há uma perda a avisar. O desligamento já
// tem o aviso dele.
func (r DeliveryResult) Aftermath(w Webhook, d Delivery, stopped bool, now time.Time) (gap AuditGap, notes []AuditEntry, told bool) {
	gap = w.AuditGap
	if r.Lost {
		gap = gap.Lose(d.CreatedAt)
	}
	if stopped {
		if w.Scope == WebhookOrganization && slices.Contains(w.Events, EventAuditRecorded) {
			gap = gap.Open(now)
		}
		return gap, []AuditEntry{r.StopEntry}, false
	}
	if r.Lost && gap.Tell(r.At) {
		return gap, []AuditEntry{r.LostEntry}, true
	}
	return gap, nil, false
}
