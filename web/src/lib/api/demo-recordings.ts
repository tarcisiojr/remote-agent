import { ApiError, type PlatformApi, type Recording, type RecordingPolicy } from "./types"

type RecordingApi = Pick<
  PlatformApi,
  | "getSessionRecording"
  | "startRecording"
  | "stopRecording"
  | "listRecordings"
  | "getRecordingContent"
  | "recordingDownloadUrl"
  | "deleteRecording"
  | "listStoredRecordings"
>

const DAY = 86_400_000

/** Uma sessão inventada, com uma pausa longa no meio. */
const LINES: [number, string][] = [
  [0, "\u001b[2J\u001b[H\u001b[1m$ make test\u001b[0m\r\n"],
  [1.2, "Rodando 48 testes…\r\n"],
  [3, "\u001b[32m✓\u001b[0m carrinho soma os itens\r\n"],
  [3.6, "\u001b[32m✓\u001b[0m carrinho aplica o cupom\r\n"],
  [5, "\u001b[31m✗\u001b[0m frete grátis acima de R$ 100\r\n    esperado 0, recebido 12,9\r\n"],
  [6, "\r\n\u001b[1mCorrigindo src/frete.ts\u001b[0m\r\n"],
  [95, "\u001b[33m- if (total > 100)\u001b[0m\r\n\u001b[32m+ if (total >= 100)\u001b[0m\r\n"],
  [97, "\r\n\u001b[1m$ make test\u001b[0m\r\n"],
  [100, "\u001b[32m48 testes passaram\u001b[0m\r\n"],
  [101, "\u001b[1m$\u001b[0m export DEPLOY_TOKEN=************\r\n$ "],
]
const CAST = [
  JSON.stringify({ version: 2, width: 100, height: 24 }),
  ...LINES.map(([at, text]) => JSON.stringify([at, "o", text])),
  "",
].join("\n")

/** As gravações da demonstração, em memória. */
export function demoRecordings({
  now,
  policyOf,
  titleOf,
}: {
  now: () => number
  policyOf: (sandboxId: string) => RecordingPolicy
  titleOf: (sandboxId: string) => string
}): { api: RecordingApi; active: (sandboxId: string, session: string) => boolean } {
  let counter = 1
  let list: Recording[] = [
    {
      id: "rec-demo1",
      sandboxId: "sbx-antiga",
      sandboxTitle: "Frete grátis na loja",
      session: "fix-frete",
      startedAt: new Date(now() - 3 * DAY).toISOString(),
      recording: false,
      end: "session_ended",
      bytes: 148_000,
      durationMs: 101_000,
      expiresAt: new Date(now() + 27 * DAY).toISOString(),
    },
  ]
  const of = (sandboxId: string, session: string) =>
    list.filter((r) => r.sandboxId === sandboxId && r.session === session)
  const find = (id: string) => {
    const found = list.find((r) => r.id === id)
    if (!found) throw new ApiError(404, "not_found", "não encontrado")
    return found
  }
  const grown = (r: Recording): Recording =>
    r.recording ? { ...r, durationMs: now() - Date.parse(r.startedAt), bytes: CAST.length } : r
  return {
    active: (sandboxId, session) => of(sandboxId, session).some((r) => r.recording),
    api: {
      async getSessionRecording(sandboxId, session) {
        const mine = of(sandboxId, session).map(grown)
        return {
          policy: policyOf(sandboxId),
          available: true,
          current: mine.find((r) => r.recording),
          last: mine.find((r) => !r.recording),
        }
      },
      async startRecording(sandboxId, session) {
        const policy = policyOf(sandboxId)
        if (!policy.enabled.value) {
          throw new ApiError(403, "forbidden", "a organização ou o time não deixa gravar sessões")
        }
        if (of(sandboxId, session).some((r) => r.recording)) {
          throw new ApiError(409, "conflict", "esta sessão já está sendo gravada")
        }
        counter += 1
        const made: Recording = {
          id: `rec-demo${counter}`,
          sandboxId,
          sandboxTitle: titleOf(sandboxId),
          session,
          startedAt: new Date(now()).toISOString(),
          recording: true,
          bytes: 0,
          durationMs: 0,
          expiresAt: new Date(now() + policy.keepDays.value * DAY).toISOString(),
        }
        list = [made, ...list]
        return made
      },
      async stopRecording(sandboxId, session) {
        list = list.map((r) =>
          r.recording && r.sandboxId === sandboxId && r.session === session
            ? { ...grown(r), recording: false, end: "stopped" }
            : r
        )
      },
      async listRecordings() {
        return list.map(grown)
      },
      async getRecordingContent(id) {
        find(id)
        return CAST
      },
      recordingDownloadUrl: () => `data:application/x-asciicast,${encodeURIComponent(CAST)}`,
      async deleteRecording(id) {
        find(id)
        list = list.filter((r) => r.id !== id)
      },
      async listStoredRecordings() {
        const others = [
          { ownerName: "Bia Campos", ownerEmail: "bia@empresa.com", days: 1, bytes: 6_400_000, durationMs: 5_400_000 },
          { ownerName: "Caio Lima", ownerEmail: "caio@empresa.com", days: 12, bytes: 812_000, durationMs: 940_000 },
        ].map(({ days, ...r }, i) => ({
          ...r,
          id: `rec-outra${i}`,
          startedAt: new Date(now() - days * DAY).toISOString(),
          recording: false,
          expiresAt: new Date(now() + (30 - days) * DAY).toISOString(),
        }))
        const mine = list.map(grown).map(({ id, startedAt, recording, bytes, durationMs, expiresAt }) => ({
          ...{ id, startedAt, recording, bytes, durationMs, expiresAt },
          ownerName: "Demonstração",
          ownerEmail: "demo@empresa.com",
        }))
        return [...mine, ...others]
      },
    },
  }
}
