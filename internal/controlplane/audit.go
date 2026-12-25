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
// a ação o lê, na lista fechada abaixo.
var openDetails = []string{
	"sandbox.create", "sandbox.suspend_split", "sandbox.claim", "sandbox.move", "sandbox.delete", "sandbox.preview", "sandbox.editor_open", "sandbox.editor_end", "sandbox.web_editor_open", "sandbox.web_editor_end",
	"sandbox.delete_notice", "sandbox.delete_hold", "sandbox.delete_expired", "sandbox.keep_on", "sandbox.resize", "sandbox.access_reused", "sandbox.access_stale", "sandbox.access_repeated",
	"session.create", "session.create_by_agent", "session.kill",
	"session.share", "session.unshare", "session.share_end", "session.watch_open", "session.watch_close",
	"session.access_on", "session.access_off", "session.preview_open",
	"recording.start", "recording.stop", "recording.view", "recording.download", "recording.delete", "recording.expire",
	"session.control_give", "session.control_start", "session.control_end",
	"sandbox.handoff", "sandbox.handoff_accept", "sandbox.handoff_refuse", "sandbox.handoff_cancel", "sandbox.handoff_end",
	"git.push", "merge_request.create", "pull_request.create",
	"blueprint.create", "blueprint.choose", "blueprint.update", "blueprint.duplicate", "blueprint.delete", "blueprint.network",
	"schedule.create", "schedule.update", "schedule.delete", "schedule.run",
	"trigger.create", "trigger.delete", "trigger.users", "trigger.listen", "trigger.agent", "trigger.warm", "trigger.review", "trigger.fix", "trigger.wait_days", "trigger.prints", "trigger.variables", "review.publish", "print.publish", "print.publish_failed",
	"task.start", "task.issue", "task.done", "task.rejected", "task.move_sandbox", "task.wait", "task.cancel", "task.confirm", "task.ci", "task.ci_stopped",
	"split.propose", "split.start", "split.cancel", "split.delete", "split.continue", "split.separate", "split.part_start", "split.part_retry", "split.part_skip", "split.part_finish",
	"person.create", "person.access", "person.last_admin", "person.password_reset", "person.logins_end", "auth.logout_place", "person.second_factor_reset", "login.password_change", "login.second_factor_on", "login.second_factor_change", "login.second_factor_off", "login.second_factor_errors", "login.recovery_codes", "login.recovery_code", "login.provider_create", "login.provider_update", "login.provider_delete", "login.groups_update", "login.groups_unread",
	"directory.update", "directory.token_create", "directory.token_revoke", "directory.user_create", "directory.user_update", "directory.user_link", "directory.user_off", "directory.user_lost", "directory.user_on", "directory.user_delete", "directory.group_create", "directory.group_update", "directory.group_delete", "directory.refused",
	"organization.update", "organization.policy_apply", "organization.repositories", "team.repositories", "team.create", "team.update", "team.delete", "team.member_add", "team.member_role", "team.member_remove",
	"team.variable_put", "team.variable_delete",
	// As dos servidores pessoais (mcp.personal_*) ficam de fora. Do lado do servidor, todos são a
	// mesma conta: só aqui se sabe quem usou o quê.
	"mcp.create", "mcp.update", "mcp.delete", "mcp.changed", "mcp.use", "mcp.issuer", "mcp.login_connect", "mcp.login_disconnect", "mcp.login_failed", "mcp.login_tasks",
	"agent_login.first", "agent_login.changed", "agent_login.confirm", "agent_login.erase",
	"platform.key_changed", "images.cleanup", "images.cleanup_mode", "images.compact", "limits.update", "agents.update", "agents.save", "network.allow", "network.block", "network.remove", "network.identity",
	"network.request", "network.withdraw", "network.approve", "network.reject", "network.grant_revoke", "network.grant_expire",
	"notifications.google_chat", "chat.channel", "chat.link", "chat.unlink", "chat.message", "chat.mute", "theme.install",
	"usage.export", "audit.export", "retention.update", "retention.purge", "budget.price", "budget.team", "budget.notice",
	"token.create", "token.revoke", "token.policy",
	"webhook.create", "webhook.update", "webhook.delete", "webhook.secret", "webhook.ping", "webhook.resend", "webhook.stop", "webhook.lost", "webhook.resume", "webhook.policy",
	// As do perfil pessoal (profile.personal_*) ficam de fora.
	"profile.create", "profile.update", "profile.restore", "profile.state", "profile.delete", "profile.policy", "sandbox.profile",
}

// closedDetails são as outras ações: o detalhe pode trazer texto de alguém, ou ainda
// não se decidiu abri-lo. Toda ação está numa das duas listas, e um teste confere.
var closedDetails = []string{
	"agent.ask", "agent.progress", "agent.secret_request",
	"agents.delete",
	"attachment.upload",
	"auth.login",
	"blueprint.blocked", "blueprint.propose", "blueprint.refresh", "blueprint.reject", "blueprint.restore", "blueprint.run_cancel", "blueprint.scan", "blueprint.test", "blueprint.test_failed", "blueprint.unblocked", "blueprint.upkeep", "blueprint.upkeep_paused",
	"code_app.create", "code_app.delete", "code_app.update",
	"connection.create", "connection.delete", "connection.import", "connection.update",
	"image.new_flaw", "image.signature_failed",
	"image_exception.create", "image_exception.expire", "image_exception.revoke",
	"login.local_disable", "login.local_enable",
	"mcp.personal_changed", "mcp.personal_create", "mcp.personal_delete", "mcp.personal_issuer", "mcp.personal_login_connect", "mcp.personal_login_disconnect",
	"mcp.personal_login_failed", "mcp.personal_login_tasks", "mcp.personal_update", "mcp.personal_use",
	"memory.create", "memory.delete", "memory.disable", "memory.enable", "memory.update",
	"profile.personal_create", "profile.personal_delete", "profile.personal_restore", "profile.personal_state", "profile.personal_update",
	"sandbox.connection", "sandbox.delete_cancel", "sandbox.lost", "sandbox.lost_all", "sandbox.pin", "sandbox.profile_failed", "sandbox.recover", "sandbox.rename", "sandbox.resume", "sandbox.stopped_outside", "sandbox.suspend", "sandbox.suspend_access", "sandbox.suspend_done", "sandbox.suspend_idle", "sandbox.unpin", "sandbox.variable_free", "sandbox.variable_hold",
	"secret.delete", "secret.put",
	"session.attachment_download",
	"session.suggest", "session.suggest_accept", "session.suggest_refuse", "session.suggest_withdraw",
	"signing_key.rotate",
	"task.comment", "task.instruction", "task.move",
	"team.connection_create", "team.connection_delete", "team.connection_update",
	"theme.activate", "theme.delete",
	"trigger.connection", "trigger.flow", "trigger.instructions", "trigger.secret",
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
