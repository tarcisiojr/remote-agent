import { expect, it } from "vitest"

import type { AgentActivity, WorkspaceChanges } from "./api/types"
import { branchProblem, draftSummary, MAX_SUMMARY, unsentText } from "./handoff"

const changes = (p: Partial<WorkspaceChanges> = {}): WorkspaceChanges => ({
  repo: true,
  branch: "login",
  sent: "a1",
  commits: [],
  files: [],
  activity: [],
  ...p,
})
const commit = (subject: string) => ({ hash: "a", at: "2026-12-22T10:00:00Z", subject })
const step = (kind: AgentActivity["kind"], minute: number, detail: string, subagent?: boolean) => ({
  at: `2026-12-22T10:${minute}:00Z`,
  kind,
  detail,
  subagent,
})

it("propõe o resumo com o que já se sabe, e deixa o que falta para a pessoa", () => {
  expect(
    draftSummary(
      "Corrigir o login",
      changes({
        commits: [commit("Valida a senha"), commit("Testa o prazo")],
        activity: [
          step("prompt", 10, "a senha do banco é 123"),
          step("done", 20, "Ajustei o prazo."),
          step("done", 11, "Li o código."),
          step("done", 30, "Subagente terminou.", true),
        ],
      })
    )
  ).toBe(
    "Corrigir o login\n\nFeito:\n- Valida a senha\n- Testa o prazo\n\nOnde o agente parou:\nAjustei o prazo.\n\nFalta:\n- "
  )
  // Sem título, sem commits e sem diário, só a pergunta.
  expect(draftSummary("", changes())).toBe("Falta:\n- ")
  expect(draftSummary("", changes({ activity: null }))).toBe("Falta:\n- ")
})

it("cabe no limite, sem perder o que falta", () => {
  const many = draftSummary("x", changes({ commits: Array.from({ length: 23 }, (_, i) => commit(`c${i}`)) }))
  expect(many).toContain("- c19\n- e mais 3 commits")
  const long = draftSummary("x", changes({ commits: Array.from({ length: 20 }, () => commit("a".repeat(400))) }))
  expect(long.length).toBeLessThanOrEqual(MAX_SUMMARY)
  expect(long.endsWith("…\n\nFalta:\n- ")).toBe(true)
})

it("nunca diz que está tudo enviado sem saber", () => {
  expect(unsentText({ commits: 0, files: 0, stashes: 0 })).toBeNull()
  expect(unsentText(undefined)).toBe("Não foi possível conferir se falta enviar algo.")
  expect(unsentText({ commits: 2, files: 3, stashes: 0 })).toBe(
    "2 commits e 3 arquivos só existem nesta sandbox e não vão."
  )
  expect(unsentText({ commits: 0, files: 1, stashes: 0 })).toBe("1 arquivo só existe nesta sandbox e não vai.")
  expect(unsentText({ commits: 1, files: 1, stashes: 1 })).toContain("1 commit, 1 arquivo e 1 stash")
})

it("diz por que o branch não pode ir e o que fazer", () => {
  expect(branchProblem(changes())).toBeNull()
  expect(branchProblem(changes({ repo: false }))).toMatch(/Não há um repositório/)
  expect(branchProblem(changes({ sent: undefined }))).toMatch(/versão anterior/)
  expect(branchProblem(changes({ branch: "HEAD" }))).toMatch(/não está em um branch/)
  expect(branchProblem(changes({ sent: "" }))).toMatch(/ainda não tem o branch login\. Envie-o/)
})
