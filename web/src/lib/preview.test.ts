import { describe, expect, it, vi } from "vitest"

import { openPreview } from "./preview"

function fakeTab() {
  return { opener: {} as unknown, location: { href: "" }, close: vi.fn() }
}

describe("openPreview", () => {
  it("abre a aba antes do link e sem opener", async () => {
    const tab = fakeTab()
    const open = vi.fn(() => tab as unknown as Window)
    let opened = false
    await openPreview(async () => {
      opened = open.mock.calls.length === 1
      return "http://sbx-a-8090.preview.localhost/x"
    }, open)
    expect(opened).toBe(true)
    expect(tab.opener).toBeNull()
    expect(tab.location.href).toBe("http://sbx-a-8090.preview.localhost/x")
  })

  it("fecha a aba quando o link falha", async () => {
    const tab = fakeTab()
    await expect(
      openPreview(
        () => Promise.reject(new Error("não")),
        vi.fn(() => tab as unknown as Window)
      )
    ).rejects.toThrow("não")
    expect(tab.close).toHaveBeenCalled()
  })

  it("com a aba bloqueada, abre já com o endereço", async () => {
    const open = vi.fn(() => null)
    await openPreview(async () => "http://x/", open)
    expect(open).toHaveBeenLastCalledWith("http://x/", "_blank", "noopener")
  })
})
