import { expect } from "@playwright/test"

import type { Person } from "./test.ts"
import { askScm } from "./scm.ts"

/** As colunas dos quadros dos cenários; "Ideias" fica fora do fluxo. */
const COLUMNS = ["Ideias", "Fila", "Fazendo", "Aguardando", "Em revisão", "Pronto"]

interface Server {
  provider: "gitlab" | "github"
  url: string
  project: string
}

/** Um projeto por cenário: cada um recebe os webhooks do próprio gatilho. */
export const SERVERS = {
  /** Um projeto em subgrupo. */
  gitlab: { provider: "gitlab", url: "https://git.example.com", project: "acme/apps/loja" },
  /** O da fila de espera. */
  queue: { provider: "gitlab", url: "https://git.example.com", project: "acme/apps/fila" },
  /** Um GitHub Enterprise, com o projeto da organização. */
  github: { provider: "github", url: "https://github.example.com", project: "acme/portal" },
} satisfies Record<string, Server>

interface Seen {
  path: { column: string; by: string }[]
  notes: { by: string; body: string }[]
  state: string
  changes: { iid: number; branch: string; notes: { by: string; body: string }[] }[]
}

interface Task {
  id: string
  issueIid: number
  state: string
  detail?: string
  sandboxId?: string
  board?: { stage: string; board: string }
}

/**
 * Um quadro no servidor simulado, com o gatilho de uma pessoa que o recebe.
 * Tudo que as pessoas fazem passa por aqui, sem abrir a plataforma.
 */
export class Board {
  readonly name: string
  readonly id: string
  readonly triggerId: string
  private readonly server: Server
  private readonly owner: Person

  private constructor(owner: Person, server: Server, name: string, id: string, triggerId: string) {
    this.owner = owner
    this.server = server
    this.name = name
    this.id = id
    this.triggerId = triggerId
  }

  static async create(owner: Person, server: Server, name: string, teamId?: string): Promise<Board> {
    await owner.api.send("POST", "/api/v1/connections", {
      provider: server.provider,
      baseUrl: server.url,
      token: "token-ana",
      repositories: { all: true, only: [] },
    })
    const trigger = await owner.api.send<{ id: string; webhookUrl: string; secret: string }>("POST", "/api/v1/triggers", {
      repoUrl: `${server.url}/${server.project}.git`,
      label: "agent",
      blueprint: "linux-claude",
      teamId,
    })
    const { project, provider } = server
    await askScm("quadros/gancho", { project, server: provider, secret: trigger.secret, path: new URL(trigger.webhookUrl).pathname })
    const { id } = await askScm<{ id: string }>("quadros/quadro", { project, name, columns: COLUMNS })
    return new Board(owner, server, name, id, trigger.id)
  }

  private ask<T>(action: string, data: object = {}): Promise<T> {
    return askScm<T>(`quadros/${action}`, { project: this.server.project, ...data })
  }

  async issue(title: string, body: string, options: { by?: string; column?: string } = {}): Promise<number> {
    const data = { board: this.id, title, body, by: options.by ?? "ana", column: options.column }
    return (await this.ask<{ iid: number }>("issue", data)).iid
  }

  async drag(iid: number, column: string, by = "ana") {
    await this.ask("arrastar", { iid, column, by })
  }

  /** Comenta na issue, ou no MR ou PR, se iid é o dele. */
  async comment(iid: number, text: string) {
    await this.ask("comentar", { iid, text, by: "ana" })
  }

  async merge(iid: number) {
    await this.ask("aceitar", { iid, by: "ana" })
  }

  async repeatLastEvent() {
    await this.ask("repetir")
  }

  see(iid: number): Promise<Seen> {
    return this.ask("ver", { iid })
  }

  /** Espera o cartão passar por estas colunas, nesta ordem e sem nenhuma a mais. */
  async expectPath(iid: number, columns: string[], timeout = 60_000) {
    const path = async () => (await this.see(iid)).path.map((p) => p.column)
    await expect.poll(path, { message: `o caminho do cartão ${iid}`, timeout }).toEqual(columns)
  }

  async tasks(iid: number): Promise<Task[]> {
    const { results } = await this.owner.api.send<{ results: Task[] }>("GET", "/api/v1/tasks")
    return results.filter((t) => t.issueIid === iid)
  }

  /**
   * Apaga as sandboxes da pessoa. A de uma tarefa concluída tem prazo para sair, e
   * apareceria no efeito dos limites que outro cenário confere.
   */
  static async cleanUp(owner: Person) {
    const list = async () => (await owner.api.send<{ results: { id: string }[] }>("GET", "/api/v1/sandboxes")).results
    for (const { id } of await list()) await owner.api.send("DELETE", `/api/v1/sandboxes/${id}`)
    await expect.poll(async () => (await list()).length, { message: "as sandboxes do cenário apagadas", timeout: 60_000 }).toBe(0)
  }

  /** O que o servidor mandou já foi tratado pela plataforma. */
  async settled() {
    await this.ask("assentar")
  }
}
