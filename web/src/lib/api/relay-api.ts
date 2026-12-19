import { ApiError, type PlatformApi, type SandboxInfo, type UploadResult } from "./types"

/** Prefixo das chamadas ao Relay; o servidor de desenvolvimento faz o proxy. */
export const API_BASE = "/api"

/** Tamanho máximo de anexo aceito pelo Relay (25 MiB). */
export const MAX_UPLOAD_BYTES = 25 * 1024 * 1024

interface ErrorEnvelope {
  error?: { code?: string; message?: string }
}

/**
 * Faz a requisição e converte respostas de erro em ApiError.
 * Falhas de rede viram ApiError com código "network".
 */
export async function request<T>(path: string, init?: RequestInit, fetcher: typeof fetch = fetch): Promise<T> {
  let res: Response
  try {
    res = await fetcher(`${API_BASE}${path}`, init)
  } catch {
    throw new ApiError(0, "network", "Não foi possível falar com o Relay.")
  }
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as ErrorEnvelope
    throw new ApiError(
      res.status,
      body.error?.code ?? "http_error",
      body.error?.message ?? `O Relay respondeu ${res.status}.`
    )
  }
  if (res.status === 204) {
    return undefined as T
  }
  return (await res.json()) as T
}

/** Cria a implementação da API que conversa com o Relay real. */
export function createRelayApi(fetcher: typeof fetch = fetch): PlatformApi {
  return {
    async listSandboxes() {
      const body = await request<{ items: SandboxInfo[] }>("/v1/sandboxes", undefined, fetcher)
      return body.items
    },
    createSession(sandboxId, name) {
      return request(
        `/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(name ? { name } : {}),
        },
        fetcher
      )
    },
    killSession(sandboxId, name) {
      return request(
        `/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions/${encodeURIComponent(name)}`,
        { method: "DELETE" },
        fetcher
      )
    },
    uploadAttachment(sandboxId, file) {
      if (file.size > MAX_UPLOAD_BYTES) {
        return Promise.reject(new ApiError(413, "too_large", "O arquivo passa do limite de 25 MB."))
      }
      const query = new URLSearchParams({ name: file.name || "anexo" })
      return request<UploadResult>(
        `/v1/sandboxes/${encodeURIComponent(sandboxId)}/uploads?${query}`,
        { method: "POST", body: file },
        fetcher
      )
    },
  }
}
