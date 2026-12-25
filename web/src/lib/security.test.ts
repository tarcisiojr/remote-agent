import { describe, expect, it } from "vitest"

import { effectiveRules, looserThanFactory } from "./security"

describe("o que vale", () => {
  it("nasce com o padrão da plataforma, e nada mais aberto do que ele", () => {
    const rules = effectiveRules()
    expect(rules.git).toEqual({
      protectDefault: { value: "all", origin: "installation" },
      protected: { value: [], origin: "installation" },
      pushOptions: { value: "tasks", origin: "installation" },
    })
    expect(rules.sandbox.docker).toEqual({ value: true, origin: "installation" })
    expect(looserThanFactory(rules)).toEqual([])
    expect(looserThanFactory(effectiveRules({ login: { maxSeconds: 604_800 } }))).toEqual([
      expect.stringMatching(/^Um login no navegador vale por 7 dias/),
    ])
  })

  it("o time desliga o editor no navegador, encurta o prazo e reduz a memória, e não abre nada", () => {
    const { sandbox } = effectiveRules(
      { sandbox: { webEditor: true } },
      { sandbox: { webEditor: false, webEditorSeconds: 900, webEditorMemoryMb: 8192 } }
    )
    expect(sandbox.webEditor).toEqual({ value: false, origin: "team" })
    expect(sandbox.webEditorSeconds).toEqual({ value: 900, origin: "team" })
    expect(sandbox.webEditorMemoryMb.value).toBe(2048)
    expect(effectiveRules({}, { sandbox: { webEditor: true } }).sandbox.webEditor.value).toBe(false)
    expect(looserThanFactory(effectiveRules({ sandbox: { webEditor: true } }))).toEqual([
      expect.stringContaining("numa aba do navegador"),
    ])
  })
  it("o time desliga o editor e encurta o acesso, e não abre nenhum dos dois", () => {
    const { sandbox } = effectiveRules(
      { sandbox: { editor: true, editorSeconds: 3600 } },
      { sandbox: { editor: false, editorSeconds: 900 } }
    )
    expect(sandbox.editor).toEqual({ value: false, origin: "team" })
    expect(sandbox.editorSeconds).toEqual({ value: 900, origin: "team" })
    const opened = effectiveRules({}, { sandbox: { editor: true, editorSeconds: 43_200 } })
    expect(opened.sandbox.editor.value).toBe(false)
    expect(opened.sandbox.editorSeconds.value).toBe(28_800)
    expect(looserThanFactory(effectiveRules({ sandbox: { editor: true } }))).toEqual([
      expect.stringContaining("editor da própria máquina"),
    ])
  })

  it("o time fecha mais, e o que abriria não conta", () => {
    const org = {
      maintainersEdit: true,
      teamAccounts: true,
      boardMovers: true,
      git: { protectDefault: "tasks" as const, protected: ["main"] },
      sandbox: { preview: false },
    }
    const team = {
      maintainersEdit: false,
      noWebhooks: true,
      noTeamAccounts: true,
      noBoardMovers: true,
      git: { protectDefault: "all" as const, protected: ["main", "release/*"], pushOptions: "off" as const },
      sandbox: { docker: false, preview: true, browser: false, teamVariables: false },
    }
    const rules = effectiveRules(org, team)
    expect(rules.git).toEqual({
      protectDefault: { value: "all", origin: "team" },
      protected: { value: ["main", "release/*"], origin: "team" },
      pushOptions: { value: "tasks", origin: "installation" },
    })
    expect(rules.sandbox).toEqual({
      docker: { value: false, origin: "team" },
      preview: { value: false, origin: "organization" },
      browser: { value: false, origin: "team" },
      teamVariables: { value: false, origin: "team" },
      taskVariables: { value: true, origin: "installation" },
      publishPrints: { value: false, origin: "installation" },
      editor: { value: false, origin: "installation" },
      editorSeconds: { value: 28_800, origin: "installation" },
      webEditor: { value: false, origin: "installation" },
      webEditorSeconds: { value: 28_800, origin: "installation" },
      webEditorMemoryMb: { value: 2048, origin: "installation" },
      confirmLogin: { value: true, origin: "installation" },
    })
    for (const rule of [
      rules.maintainersEdit,
      rules.webhooks,
      rules.teamAccounts.enabled,
      rules.teamAccounts.anyRepo,
      rules.boardMovers,
    ]) {
      expect(rule).toEqual({ value: false, origin: "team" })
    }
    expect(effectiveRules(org).git.protected.origin).toBe("organization")
  })

  it("nas imagens, o time só impede mais", () => {
    expect(effectiveRules().blueprints).toEqual({
      blockFrom: { value: "critical", origin: "installation" },
      unfixed: { value: false, origin: "installation" },
      unverified: { value: false, origin: "installation" },
    })
    const org = { blueprints: { blockFrom: "high" as const, unverified: true } }
    const looser = { blueprints: { blockFrom: "never" as const, unfixed: true, unverified: false } }
    expect(effectiveRules(org, looser).blueprints).toEqual({
      blockFrom: { value: "high", origin: "organization" },
      unfixed: { value: true, origin: "team" },
      unverified: { value: true, origin: "organization" },
    })
    expect(effectiveRules(org, { blueprints: { blockFrom: "medium" } }).blueprints.blockFrom).toEqual({
      value: "medium",
      origin: "team",
    })
    expect(looserThanFactory(effectiveRules({ blueprints: { blockFrom: "never" } }))).toEqual([
      expect.stringContaining("falha crítica"),
    ])
  })

  it("aponta cada regra mais aberta do que numa instalação nova", () => {
    const open = {
      maintainersEdit: true,
      teamAccounts: true,
      teamAccountsAnyRepo: true,
      boardMovers: true,
      git: { protectDefault: "off" as const, pushOptions: "off" as const },
      sharing: { outsideTeam: true, drive: true, attachments: true, preview: true, maxSeconds: 7 * 86_400 },
    }
    expect(looserThanFactory(effectiveRules(open))).toHaveLength(10)
    expect(looserThanFactory(effectiveRules({ sharing: { chatContent: true } }))).toEqual([
      expect.stringContaining("serviço de chat"),
    ])
    // Um branch protegido já recusa as opções de push.
    const guarded = { ...open, git: { ...open.git, protected: ["main"] } }
    expect(looserThanFactory(effectiveRules(guarded))).toHaveLength(9)
    // Sem o preview das sandboxes, ninguém abre o de um convite.
    const noPreview = { ...open, sandbox: { preview: false } }
    expect(looserThanFactory(effectiveRules(noPreview))).toHaveLength(9)
    expect(effectiveRules(noPreview).sharing.preview).toEqual({ value: false, origin: "organization" })
    expect(looserThanFactory(effectiveRules({ git: { protectDefault: "tasks" } }))).toEqual([
      "Nas sandboxes das pessoas, dá para publicar direto no branch padrão.",
    ])
  })
})
