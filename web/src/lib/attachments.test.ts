import { describe, expect, it } from "vitest"

import { attachmentName, filesFrom, formatBytes } from "./attachments"

const now = new Date(2026, 11, 19, 9, 5, 7)

describe("attachmentName", () => {
  it("mantém nomes reais de arquivo", () => {
    expect(attachmentName({ name: "erro-login.png", type: "image/png" }, now)).toBe("erro-login.png")
  })

  it("renomeia prints colados com data e hora", () => {
    expect(attachmentName({ name: "image.png", type: "image/png" }, now)).toBe("print-20261219-090507.png")
  })

  it("deduz a extensão pelo tipo quando o nome não ajuda", () => {
    expect(attachmentName({ name: "", type: "image/jpeg" }, now)).toBe("print-20261219-090507.jpg")
    expect(attachmentName({ name: "", type: "image/svg+xml" }, now)).toBe("print-20261219-090507.svg")
    expect(attachmentName({ name: "", type: "application/octet-stream" }, now)).toBe("print-20261219-090507.bin")
  })
})

describe("filesFrom", () => {
  it("lida com origem nula ou sem arquivos", () => {
    expect(filesFrom(null)).toEqual([])
    expect(filesFrom({ files: null })).toEqual([])
  })

  it("converte a lista de arquivos", () => {
    const file = new File(["x"], "a.txt")
    const list = { 0: file, length: 1, item: () => file, [Symbol.iterator]: [file][Symbol.iterator].bind([file]) }
    expect(filesFrom({ files: list as unknown as FileList })).toEqual([file])
  })
})

describe("formatBytes", () => {
  it.each([
    [512, "512 B"],
    [2048, "2 KB"],
    [25 * 1024 * 1024, "25,0 MB"],
  ])("%i → %s", (bytes, text) => {
    expect(formatBytes(bytes)).toBe(text)
  })
})
