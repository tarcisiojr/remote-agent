import { expect } from "@playwright/test"

import { askScm } from "./scm.ts"
import type { Person } from "./test.ts"

interface Note {
  by: string
  body: string
}

interface Change {
  head: string
  notes: Note[]
  lines: (Note & { id: number; line: number; resolved: boolean })[]
  /** O que a plataforma tentou escrever além de comentários. */
  others: object[]
}

interface Review {
  number: number
  state: string
  detail?: string
  commit: string
}

/** Um repositório por cenário: cada um recebe os webhooks do próprio gatilho. */
const PROJECTS = {
  gitlab: { url: "https://git.example.com", project: "acme/revisao" },
  github: { url: "https://github.example.com", project: "acme/parecer" },
}

/** Os MRs ou PRs de um repositório simulado (platform/revisoes.py) e o gatilho que os revisa. */
export class ReviewedRepo {
  readonly triggerId: string
  private readonly project: string
  private readonly owner: Person

  private constructor(owner: Person, project: string, triggerId: string) {
    this.owner = owner
    this.project = project
    this.triggerId = triggerId
  }

  static async create(owner: Person, server: keyof typeof PROJECTS, options: object = {}): Promise<ReviewedRepo> {
    const { url, project } = PROJECTS[server]
    await owner.api.send("POST", "/api/v1/connections", {
      provider: server,
      baseUrl: url,
      token: "token-ana",
      repositories: { all: true, only: [] },
    })
    const trigger = await owner.api.send<{ id: string; webhookUrl: string; secret: string }>("POST", "/api/v1/triggers", {
      repoUrl: `${url}/${project}.git`,
      label: "agent",
      blueprint: "linux-claude",
      instructions: "[eco: revisar]",
      ...options,
    })
    await askScm("quadros/gancho", { project, server, secret: trigger.secret, path: new URL(trigger.webhookUrl).pathname })
    return new ReviewedRepo(owner, project, trigger.id)
  }

  private ask<T>(action: string, data: object = {}): Promise<T> {
    return askScm<T>(`revisoes/${action}`, { project: this.project, by: "ana", ...data })
  }

  async open(title: string, text: string, options: { fork?: boolean; draft?: boolean } = {}): Promise<number> {
    return (await this.ask<{ iid: number }>("abrir", { title, text, ...options })).iid
  }

  async push(iid: number, text: string) {
    await this.ask("enviar", { iid, text })
  }

  async ready(iid: number) {
    await this.ask("pronto", { iid })
  }

  async close(iid: number) {
    await this.ask("fechar", { iid })
  }

  async comment(iid: number, text: string, by = "ana") {
    await this.ask("comentar", { iid, text, by })
  }

  /** O repositório passa a exigir as conversas resolvidas para mesclar. */
  async requireResolvedThreads() {
    await this.ask("travar")
  }

  see(iid: number): Promise<Change> {
    return this.ask("ver", { iid })
  }

  /** Espera a plataforma tratar os webhooks e devolve a revisão da mudança, se há uma. */
  async review(iid: number): Promise<Review | undefined> {
    await askScm("quadros/assentar", {})
    const { results } = await this.owner.api.send<{ results: Review[] }>("GET", `/api/v1/triggers/${this.triggerId}/reviews`)
    return results.find((r) => r.number === iid)
  }

  /** Espera a revisão da ponta atual sair e devolve a mudança como ficou. */
  async reviewed(iid: number): Promise<Change> {
    const { head } = await this.see(iid)
    await expect
      .poll(
        async () => {
          const review = await this.review(iid)
          if (review?.state === "failed") throw new Error(`a revisão falhou: ${review.detail}`)
          return review?.commit === head && review.state
        },
        { message: `a revisão da mudança ${iid}`, timeout: 120_000 }
      )
      .toBe("done")
    return this.see(iid)
  }
}
