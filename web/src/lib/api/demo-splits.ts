import { ApiError, type PartAction, type Split, type SplitPart, type SplitRequest, type SplitRoom } from "./types"

const MINUTE = 60_000

/** As tarefas divididas da demonstração: uma proposta, uma em andamento e uma que terminou. */
export function demoSplits(now: () => number) {
  const t0 = now()
  const at = (ms: number) => new Date(ms).toISOString()
  let counter = 0
  const part = (id: string, key: string, p: Partial<SplitPart> & Pick<SplitPart, "title" | "state">): SplitPart => ({
    key,
    attempt: 1,
    branch: `agent/${id}/${key}-${p.attempt ?? 1}`,
    ...p,
  })
  const base = (id: string, minutes: number) => ({
    id,
    blueprint: "linux-claude",
    permissionMode: "bypassPermissions",
    variables: { mode: "none" as const },
    createdAt: at(t0 - minutes * MINUTE),
    updatedAt: at(t0 - (minutes / 2) * MINUTE),
  })
  const splits = new Map<string, Split>(
    [
      {
        ...base("spl-4c1e09", 6),
        state: "proposed" as const,
        byAgent: true,
        parent: "sbx-api",
        title: "Trocar o login por OAuth",
        goal: "A sessão atual continua valendo até expirar. Ninguém muda a tabela de usuários.",
        repoUrl: "https://gitlab.com/empresa/api.git",
        base: "main",
        parts: [
          {
            ...part("", "p1", { title: "Rotas da API", state: "waiting" }),
            text: "Criar as rotas de ida e volta do OAuth, com testes.",
          },
          {
            ...part("", "p2", { title: "Tela de entrada", state: "waiting" }),
            text: "Trocar o formulário pelo botão do provedor e tratar a recusa.",
          },
          {
            ...part("", "p3", { title: "Documentação", state: "waiting" }),
            text: "Explicar como cadastrar o aplicativo no provedor.",
          },
        ],
      },
      {
        ...base("spl-8d20ab", 48),
        state: "running" as const,
        title: "Busca nos relatórios",
        goal: "A busca ignora acentos.",
        repoUrl: "https://github.com/empresa/web.git",
        base: "main",
        cost: { cost: 1_840_000, currency: "USD" },
        parts: [
          part("spl-8d20ab", "p1", {
            title: "Índice no banco",
            state: "done",
            text: "Criar o índice e a consulta.",
            summary: "Criei o índice e a consulta sem acentos. Os testes passam.",
            commit: "4be19c02d7",
            sandboxId: "sbx-parte1",
          }),
          part("spl-8d20ab", "p2", {
            title: "Campo de busca",
            state: "running",
            text: "Criar o campo na tela de relatórios.",
            sandboxId: "sbx-web",
            sandboxState: "running",
            session: "migracao",
            alert: { kind: "question", text: "Posso apagar a coluna antiga?", at: at(t0 - 50 * MINUTE) },
          }),
          part("spl-8d20ab", "p3", {
            title: "Exportar o que foi achado",
            state: "failed",
            attempt: 2,
            text: "Exportar só as linhas que a busca mostra.",
            detail: "a sandbox da parte foi apagada antes de o agente terminar",
            pastChanges: ["https://github.com/empresa/web/pull/58"],
          }),
          part("spl-8d20ab", "p4", {
            title: "Testes de ponta a ponta",
            state: "waiting",
            text: "Cobrir a busca com e sem resultado.",
            detail: "esperando a vez: até 2 partes trabalham ao mesmo tempo",
          }),
        ],
      },
      {
        ...base("spl-93b5d1", 60 * 5),
        state: "done" as const,
        separate: true,
        title: "Tirar os avisos do compilador",
        repoUrl: "https://gitlab.com/empresa/api.git",
        parts: [
          part("spl-93b5d1", "p1", {
            title: "Pacote de cobrança",
            state: "done",
            commit: "52aa0d91c3",
            summary: "Tirei os 14 avisos do pacote.",
            changeUrl: "https://gitlab.com/empresa/api/-/merge_requests/212",
          }),
          part("spl-93b5d1", "p2", {
            title: "Pacote de entrega",
            state: "done",
            commit: "b7310ce84f",
            summary: "Tirei os 9 avisos do pacote.",
          }),
        ],
        leftOut: ["agent/spl-93b5d1/p2-1"],
      },
      {
        ...base("spl-1f77c3", 60 * 26),
        state: "done" as const,
        title: "Subir a versão do framework",
        repoUrl: "https://gitlab.com/empresa/filas.git",
        base: "main",
        cost: { cost: 3_100_000, currency: "USD" },
        parts: [
          part("spl-1f77c3", "p1", {
            title: "Consumidores",
            state: "done",
            commit: "a01b2c3d4e",
            summary: "Migrei os três consumidores.",
          }),
          part("spl-1f77c3", "p2", { title: "Painel", state: "skipped" }),
        ],
        join: part("spl-1f77c3", "join", {
          title: "Juntar as partes",
          state: "done",
          commit: "77e1f0a9b2",
          summary: "Juntei os branches e resolvi um conflito no arquivo de dependências.",
          changeUrl: "https://gitlab.com/empresa/filas/-/merge_requests/31",
        }),
      },
    ].map((s) => [s.id, s])
  )

  const find = (id: string) => {
    const found = splits.get(id)
    if (!found) throw new ApiError(404, "not_found", "não encontrado")
    return found
  }
  const touch = (s: Split) => {
    s.updatedAt = at(now())
    return structuredClone(s)
  }
  const end = (s: Split, state: "done" | "canceled") => {
    s.state = state
    for (const p of [...s.parts, ...(s.join ? [s.join] : [])]) {
      if (["waiting", "starting", "running"].includes(p.state))
        Object.assign(p, { state: "canceled", session: undefined })
    }
  }
  const write = (s: Split, req: SplitRequest) => {
    Object.assign(s, { title: req.title, goal: req.goal, separate: req.separate, base: req.base })
    s.state = "running"
    s.parts = req.parts.map((p, i) =>
      part(s.id, `p${i + 1}`, {
        ...p,
        state: i < 2 ? "starting" : "waiting",
        detail: i < 2 ? undefined : "esperando a vez: até 2 partes trabalham ao mesmo tempo",
      })
    )
    return touch(s)
  }

  return {
    async listSplits() {
      return [...splits.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt)).map((s) => structuredClone(s))
    },
    async getSplit(id: string) {
      return structuredClone(find(id))
    },
    async splitRoom(parts: number, separate: boolean): Promise<SplitRoom> {
      const need = parts + (separate ? 0 : 1)
      const reserved = [...splits.values()]
        .filter((s) => s.state === "running")
        .reduce((n, s) => n + s.parts.filter((p) => p.state === "waiting").length + (s.separate || s.join ? 0 : 1), 0)
      return { need, have: 5, reserved, limit: 11, missing: Math.max(0, 5 + reserved + need - 11) }
    },
    async createSplit(req: SplitRequest) {
      counter += 1
      const made: Split = {
        ...base(`spl-demo${counter}`, 0),
        state: "running",
        title: req.title,
        repoUrl: req.repoUrl ?? "",
        blueprint: req.blueprint ?? "auto",
        parts: [],
      }
      splits.set(made.id, made)
      return write(made, req)
    },
    async confirmSplit(id: string, req: SplitRequest) {
      return write(find(id), req)
    },
    async continueSplit(id: string) {
      find(id).held = false
    },
    async cancelSplit(id: string) {
      const s = find(id)
      end(s, "canceled")
      touch(s)
    },
    async separateSplit(id: string) {
      const s = find(id)
      s.separate = true
      return touch(s)
    },
    async deleteSplit(id: string) {
      find(id)
      splits.delete(id)
    },
    async movePart(id: string, key: string, action: PartAction) {
      const s = find(id)
      const p = [...s.parts, s.join].find((x) => x?.key === key)
      if (!p) throw new ApiError(404, "not_found", "não encontrado")
      const cleared = {
        detail: undefined,
        session: undefined,
        sandboxId: undefined,
        sandboxState: undefined,
        alert: undefined,
      }
      if (action === "retry") {
        const attempt = p.attempt + 1
        Object.assign(p, cleared, {
          state: "waiting",
          attempt,
          branch: `agent/${id}/${key}-${attempt}`,
          commit: undefined,
          summary: undefined,
          changeUrl: undefined,
          pastChanges: p.changeUrl ? [...(p.pastChanges ?? []), p.changeUrl] : p.pastChanges,
        })
      } else if (action === "skip") {
        Object.assign(p, cleared, { state: "skipped" })
      } else {
        Object.assign(p, cleared, {
          state: "done",
          commit: "c0ffee1234",
          summary: "A pessoa deu esta parte por concluída.",
        })
      }
      touch(s)
    },
  }
}
