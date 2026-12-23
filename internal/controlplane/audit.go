package controlplane

import (
	"context"
	"slices"
	"strings"
)

// Platform assina o que ninguém pediu, como a execução de um agendamento na hora.
var Platform = User{Name: "Plataforma"}

// openDetails são as ações cujo detalhe qualquer leitor da atividade ou da
// auditoria vê: nomes, endereços e valores de configuração. O detalhe das
// outras pode trazer texto das sessões, das tarefas ou das notas, e só quem fez
// a ação o lê. Uma ação nova fica do lado fechado até alguém a pôr aqui.
var openDetails = []string{
	"sandbox.create", "sandbox.claim", "sandbox.move", "sandbox.delete", "sandbox.preview",
	"sandbox.delete_notice", "sandbox.delete_hold", "sandbox.delete_expired", "sandbox.keep_on", "sandbox.resize", "sandbox.access_reused", "sandbox.access_stale", "sandbox.access_repeated",
	"session.create", "session.create_by_agent", "session.kill",
	"session.share", "session.unshare", "session.share_end", "session.watch_open", "session.watch_close",
	"session.control_give", "session.control_start", "session.control_end",
	"sandbox.handoff", "sandbox.handoff_accept", "sandbox.handoff_refuse", "sandbox.handoff_cancel", "sandbox.handoff_end",
	"git.push", "merge_request.create", "pull_request.create",
	"blueprint.create", "blueprint.choose", "blueprint.update", "blueprint.duplicate", "blueprint.delete", "blueprint.network",
	"schedule.create", "schedule.update", "schedule.delete", "schedule.run",
	"trigger.create", "trigger.delete", "trigger.users", "trigger.listen", "trigger.agent", "trigger.warm",
	"task.start", "task.issue", "task.done", "task.rejected", "task.move_sandbox", "task.wait",
	"person.create", "person.access", "person.last_admin", "person.password_reset", "login.password_change", "login.provider_create", "login.provider_update", "login.provider_delete",
	"organization.update", "organization.repositories", "team.repositories", "team.create", "team.update", "team.delete", "team.member_add", "team.member_role", "team.member_remove",
	"platform.key_changed", "images.cleanup", "images.cleanup_mode", "images.compact", "limits.update", "agents.update", "agents.save", "network.allow", "network.block", "network.remove", "network.identity",
	"network.request", "network.withdraw", "network.approve", "network.reject", "network.grant_revoke", "network.grant_expire",
	"notifications.google_chat", "theme.install",
	"usage.export", "audit.export", "retention.update", "retention.purge", "budget.price", "budget.team", "budget.notice",
	"token.create", "token.revoke", "token.policy",
	"webhook.create", "webhook.update", "webhook.delete", "webhook.secret", "webhook.ping", "webhook.resend", "webhook.stop", "webhook.lost", "webhook.policy",
	// As do perfil pessoal (profile.personal_*) ficam de fora.
	"profile.create", "profile.update", "profile.restore", "profile.state", "profile.delete", "profile.policy", "sandbox.profile",
}

func openDetail(action string) bool {
	return slices.Contains(openDetails, action) || strings.HasPrefix(action, "integration.")
}

// redact tira dos registros o detalhe que o leitor não pode ver. ownerID é o
// dono do que está sendo lido, quando é uma coisa só.
func redact(entries []AuditEntry, reader User, ownerID string) []AuditEntry {
	for i, e := range entries {
		if e.Detail != "" && reader.ID != ownerID && reader.ID != e.ActorID && !openDetail(e.Action) {
			entries[i].Detail, entries[i].DetailHidden = "", true
		}
	}
	return entries
}

// PageAudit devolve um trecho da auditoria a quem pode lê-la.
func (s *Service) PageAudit(ctx context.Context, user User, q PageQuery) ([]AuditEntry, error) {
	if err := Authorize(user, ReadAudit, OrgWide); err != nil {
		return nil, err
	}
	list, err := s.store.PageAudit(ctx, q)
	return redact(list, user, ""), err
}
