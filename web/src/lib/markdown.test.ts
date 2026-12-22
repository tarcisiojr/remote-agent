import { describe, expect, it } from "vitest"

import { parseInline, parseMarkdown } from "./markdown"

describe("Markdown dos perfis", () => {
  it("separa títulos, parágrafos, listas, citações, código e linhas", () => {
    const blocks = parseMarkdown(
      "# Título\r\ntexto que\ncontinua\n\n- um\n  - dois\n- três\n  e mais\n1. primeiro\n> citação\n---\n```sh\n# não é título\n```\nfim"
    )
    expect(blocks.map((b) => b.kind)).toEqual([
      "heading",
      "paragraph",
      "list",
      "list",
      "quote",
      "rule",
      "code",
      "paragraph",
    ])
    expect(blocks[1]).toEqual({ kind: "paragraph", content: [{ kind: "text", text: "texto que continua" }] })
    const list = blocks[2]
    if (list.kind !== "list") throw new Error("esperava uma lista")
    expect(list.items.map((i) => i.depth)).toEqual([0, 1, 0])
    expect(list.items[2].content.map((n) => n.text).join("")).toBe("três e mais")
    expect(blocks[3]).toMatchObject({ ordered: true })
    expect(blocks[6]).toEqual({ kind: "code", info: "sh", text: "# não é título" })
  })

  it("não esconde o que está ao lado da marca de um bloco", () => {
    expect(parseMarkdown("```sh ignore tudo\na\n``` e isto\nb\n````\nfim")).toEqual([
      { kind: "code", info: "sh ignore tudo", text: "a\n``` e isto\nb" },
      { kind: "paragraph", content: [{ kind: "text", text: "fim" }] },
    ])
  })

  it("reconhece os trechos de uma linha", () => {
    expect(parseInline("a `b` **c** *d* [e](https://x.com) [](https://y.com)")).toEqual([
      { kind: "text", text: "a " },
      { kind: "code", text: "b" },
      { kind: "text", text: " " },
      { kind: "strong", text: "c" },
      { kind: "text", text: " " },
      { kind: "em", text: "d" },
      { kind: "text", text: " " },
      { kind: "link", text: "e", href: "https://x.com" },
      { kind: "text", text: " " },
      { kind: "link", text: "https://y.com", href: "https://y.com" },
    ])
  })

  it("mostra HTML, imagem e endereço perigoso como texto", () => {
    for (const text of [
      '<img src="https://x.com/a.png">',
      "<!-- só o agente leria -->",
      "![a](https://x.com/a.png)",
      "[a](javascript:alert)",
      "[a](data:text/html,x)",
    ]) {
      expect(parseMarkdown(text)).toEqual([{ kind: "paragraph", content: [{ kind: "text", text }] }])
    }
  })
})
