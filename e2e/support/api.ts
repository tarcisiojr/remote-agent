import { request, type APIRequestContext, type APIResponse } from "@playwright/test"

import { platform } from "./platform.ts"

export interface Sandbox {
  id: string
  title: string
  state: string
  connected: boolean
  /** O que se perdeu, se o ambiente dela sumiu por fora. */
  loss?: string
  /** `input` diz se o agente aceita uma instrução; ausente quando ele não informa. */
  sessions: { name: string; createdAt: string; input?: string }[]
  /** O que a plataforma fará com ela sozinha. */
  lifecycle?: { awake?: string; suspendAt?: string; hold?: string }
}

/** A API da plataforma, com a sessão de uma pessoa. */
export class Api {
  readonly http: APIRequestContext

  private constructor(http: APIRequestContext) {
    this.http = http
  }

  /** Sem login, a API responde 401. */
  static async anonymous(baseURL = platform.url): Promise<Api> {
    return new Api(
      await request.newContext({ baseURL, extraHTTPHeaders: { "X-Requested-With": "e2e" } })
    )
  }

  static async login(email: string, password: string, newPassword?: string, baseURL?: string): Promise<Api> {
    const api = await Api.anonymous(baseURL)
    await api.send("POST", "/api/auth/password", { email, password, newPassword })
    return api
  }

  /** Faz o pedido e devolve a resposta como veio, para conferir recusas. */
  fetch(method: string, path: string, data?: unknown): Promise<APIResponse> {
    return this.http.fetch(path, { method, data })
  }

  /** Faz o pedido e devolve o corpo; falha se a API recusar. */
  async send<T>(method: string, path: string, data?: unknown): Promise<T> {
    const response = await this.fetch(method, path, data)
    const text = await response.text()
    if (!response.ok()) throw new Error(`${method} ${path}: ${response.status()} ${text}`)
    return (text ? JSON.parse(text) : undefined) as T
  }

  sandbox(id: string): Promise<Sandbox> {
    return this.send("GET", `/api/v1/sandboxes/${id}`)
  }

  close(): Promise<void> {
    return this.http.dispose()
  }
}
