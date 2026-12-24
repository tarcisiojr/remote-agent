import { expect, it } from "vitest"

import type { Split, SplitPart } from "@/lib/api"
import {
  changesOf,
  draftOf,
  draftReady,
  maySeparate,
  partMoves,
  partStatus,
  progress,
  requestOf,
  splitAsks,
  splitStatus,
} from "./model"

const part = (p: Partial<SplitPart> = {}): SplitPart => ({
  key: "p1",
  title: "API",
  state: "running",
  attempt: 1,
  ...p,
})
const split = (p: Partial<Split> = {}): Split => ({
  id: "spl-1",
  state: "running",
  title: "Login",
  repoUrl: "https://git.example.com/acme/api.git",
  blueprint: "linux",
  permissionMode: "bypassPermissions",
  variables: { mode: "none" },
  parts: [part(), part({ key: "p2" })],
  createdAt: "2026-12-20T12:00:00Z",
  updatedAt: "2026-12-20T12:00:00Z",
  ...p,
})
const asking = part({ alert: { kind: "question", text: "Posso?", at: "2026-12-20T12:00:00Z" } })

it("diz quem espera a pessoa", () => {
  expect(splitAsks(split())).toBe(false)
  expect(splitStatus(split({ parts: [asking, part({ state: "failed" })] })).label).toBe("2 partes esperam você")
  expect(splitStatus(split({ parts: [part({ sandboxState: "suspended" })] })).label).toBe("Uma parte espera você")
  expect(partStatus(split(), asking)).toEqual({ label: "O agente fez uma pergunta", look: "ask" })
  // O agente que só terminou de falar não espera ninguém.
  expect(partStatus(split(), part({ alert: { kind: "done", at: "2026-12-20T12:00:00Z" } })).look).toBe("work")
  expect(splitAsks(split({ held: true }))).toBe(true)
  expect(splitAsks(split({ state: "proposed" }))).toBe(true)
  expect(splitAsks(split({ state: "canceled", parts: [part({ state: "failed" })] }))).toBe(false)
  expect(splitStatus(split({ state: "canceled", stopping: true })).label).toBe("Cancelada, desligando as sandboxes")
})

it("conta as partes sem as dispensadas", () => {
  const parts = [part({ state: "done", commit: "a" }), part({ state: "skipped" }), part({ state: "waiting" })]
  expect(progress(split({ parts }))).toBe("1 de 2 prontas")
  expect(progress(split({ state: "proposed" }))).toBe("2 partes")
  expect(partStatus(split(), part({ state: "done" })).label).toBe("Pronta, sem mudanças")
})

it("oferece em cada parte só o que a API aceita", () => {
  expect(partMoves(split(), part())).toEqual({ retry: true, skip: true, finish: true })
  expect(partMoves(split(), part({ state: "waiting" }))).toEqual({ retry: false, skip: true, finish: false })
  const joining = split({ state: "joining" })
  expect(partMoves(joining, part({ state: "done" }))).toEqual({ retry: false, skip: false, finish: false })
  expect(partMoves(joining, part({ key: "join", state: "failed" }))).toEqual({
    retry: true,
    skip: false,
    finish: false,
  })
  expect(partMoves(split({ held: true }), part())).toEqual({ retry: false, skip: false, finish: false })
  expect(partMoves(split({ state: "done" }), part({ state: "failed" })).retry).toBe(false)
})

it("separa os MRs enquanto a etapa final não abriu o dela", () => {
  expect(maySeparate(split())).toBe("switch")
  const join = part({ key: "join", state: "done", changeUrl: "https://git.example.com/1" })
  expect(maySeparate(split({ state: "joining", join }))).toBeUndefined()
  expect(changesOf(split({ join }))).toEqual([{ title: "Com tudo", url: "https://git.example.com/1" }])
  const done = part({ state: "done", commit: "a" })
  expect(maySeparate(split({ state: "done", separate: true, parts: [done] }))).toBe("missing")
  const opened = { ...done, changeUrl: "https://git.example.com/2" }
  expect(maySeparate(split({ state: "done", separate: true, parts: [opened] }))).toBeUndefined()
  expect(changesOf(split({ parts: [opened] }))).toEqual([{ title: "API", url: "https://git.example.com/2" }])
  expect(maySeparate(split({ state: "canceled" }))).toBeUndefined()
})

it("o rascunho de uma proposta não traz variáveis, e só vai completo", () => {
  const proposal = split({
    state: "proposed",
    parts: [part({ text: "faça" }), part({ title: "Tela", text: " tela " })],
  })
  const draft = draftOf({ ...proposal, variables: { mode: "all" } })
  expect(draft.variables).toEqual({ mode: "none" })
  expect(draftReady(draft, 4)).toBe(true)
  expect(draftReady(draft, 1)).toBe(false)
  expect(draftReady({ ...draft, parts: [draft.parts[0]] }, 4)).toBe(false)
  expect(draftReady(draftOf(), 4)).toBe(false)
  expect(requestOf(draft, false)).toMatchObject({
    parts: [{ text: "faça" }, { title: "Tela", text: "tela" }],
    permissionMode: undefined,
  })
})
