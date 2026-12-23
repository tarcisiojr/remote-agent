import { expect, it } from "vitest"

import { parseDiff, relativePath, timeline } from "./model"

it("junta o que o agente fez, os commits e a plataforma, do mais novo ao mais antigo", () => {
  const items = timeline(
    {
      repo: true,
      commits: [{ hash: "abcdef123456", at: "2026-12-20T10:03:00Z", subject: "Corrige" }],
      files: [],
      activity: [
        {
          at: "2026-12-20T10:01:00Z",
          kind: "edit",
          tool: "Edit",
          detail: "/home/dev/workspace/src/a.go",
          session: "s1",
        },
        { at: "2026-12-20T10:02:00Z", kind: "failure", tool: "Bash", detail: "make" },
        { at: "2026-12-20T10:04:00Z", kind: "platform", tool: "report_progress", subagent: true },
        { at: "2026-12-20T10:00:00Z", kind: "prompt" },
      ],
    },
    [{ id: "1", at: "2026-12-20T10:05:00Z", actor: "A", action: "sandbox.create", target: "x", detail: "" }]
  )
  expect(items.map((i) => [i.kind, i.title, i.detail])).toEqual([
    ["platform-event", expect.any(String), undefined],
    ["platform", "Usou a plataforma", "report_progress"],
    ["commit", "Commit", "Corrige · abcdef1"],
    ["failure", "Uma ferramenta falhou: Bash", "make"],
    ["edit", "Editou", "src/a.go"],
    ["prompt", "Recebeu uma instrução", undefined],
  ])
  expect(items[1].subagent).toBe(true)
  expect(items[4]).toMatchObject({ code: true, session: "s1" })
  expect(timeline(undefined)).toEqual([])
})

it("mostra o caminho relativo ao repositório", () => {
  expect(relativePath("/home/dev/workspace/a/b.ts")).toBe("a/b.ts")
  expect(relativePath("/etc/hosts")).toBe("/etc/hosts")
})

it("numera as linhas do diff", () => {
  const lines = parseDiff(
    [
      "diff --git a/x b/x",
      "index 1..2 100644",
      "rename from y",
      "--- a/x",
      "+++ b/x",
      "@@ -3,3 +3,3 @@ f()",
      " a",
      "-b",
      "+c",
      "\\ No newline at end of file",
      "",
    ].join("\n")
  )
  expect(lines.map((l) => [l.kind, l.number])).toEqual([
    ["meta", undefined],
    ["hunk", undefined],
    ["context", 3],
    ["remove", 4],
    ["add", 4],
    ["meta", undefined],
  ])
})
