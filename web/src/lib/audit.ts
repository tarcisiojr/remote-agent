const ACTIONS: Record<string, string> = {
  "auth.login": "entrou",
  "sandbox.create": "criou a sandbox",
  "sandbox.suspend": "suspendeu a sandbox",
  "sandbox.suspend_idle": "suspendeu por ociosidade a sandbox",
  "sandbox.resume": "retomou a sandbox",
  "sandbox.delete": "apagou a sandbox",
  "session.create": "abriu sessão em",
  "session.create_by_agent": "teve uma sessão aberta pelo agente em",
  "session.kill": "encerrou sessão em",
  "attachment.upload": "enviou anexo para",
  "blueprint.create": "salvou o blueprint",
  "blueprint.propose": "recebeu do agente uma proposta de blueprint em",
  "blueprint.reject": "recusou a proposta de blueprint de",
  "blueprint.update": "editou o blueprint",
  "blueprint.restore": "restaurou o blueprint original",
  "blueprint.duplicate": "duplicou um blueprint em",
  "blueprint.delete": "apagou o blueprint",
  "secret.put": "salvou a variável",
  "secret.delete": "removeu a variável",
  "integration.gitlab.connect": "conectou o GitLab",
  "integration.gitlab.disconnect": "desconectou o GitLab",
  "integration.github.connect": "conectou o GitHub",
  "integration.github.disconnect": "desconectou o GitHub",
  "merge_request.create": "abriu MR a partir de",
  "pull_request.create": "abriu PR a partir de",
  "trigger.create": "criou o gatilho",
  "trigger.delete": "removeu o gatilho",
  "task.start": "iniciou a tarefa",
  "task.instruction": "instruiu a tarefa",
  "theme.install": "instalou o tema",
  "theme.activate": "ativou o tema",
  "theme.delete": "removeu o tema",
}

/** Descrição legível de uma ação da auditoria; ações novas aparecem pelo código. */
export function auditLabel(action: string): string {
  return ACTIONS[action] ?? action
}
