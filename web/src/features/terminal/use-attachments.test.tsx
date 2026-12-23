import { renderHook } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { api, ApiError } from "@/lib/api"
import type { TerminalHandle } from "./terminal-view"
import { useAttachments } from "./use-attachments"

afterEach(() => vi.restoreAllMocks())

function setup() {
  const terminal = { current: { focus: vi.fn(), type: vi.fn() } satisfies Pick<TerminalHandle, "focus" | "type"> }
  const { result } = renderHook(() => useAttachments("sbx-api", "fix", terminal))
  return { upload: result.current, terminal }
}

describe("useAttachments", () => {
  it("envia cada arquivo e digita o caminho no terminal", async () => {
    vi.spyOn(toast, "loading").mockReturnValue("t1")
    const success = vi.spyOn(toast, "success").mockReturnValue("t1")
    const send = vi.spyOn(api, "uploadAttachment").mockImplementation(async (_s, file) => ({
      path: `/anexos/${file.name}`,
    }))
    const { upload, terminal } = setup()

    await upload([new File(["x"], "log's.txt"), new File(["y"], "image.png", { type: "image/png" })])

    expect(send).toHaveBeenCalledTimes(2)
    expect(terminal.current.type).toHaveBeenNthCalledWith(1, `'/anexos/log'\\''s.txt' `)
    expect(send.mock.calls.map(([, , session]) => session)).toEqual(["fix", "fix"])
    const printName = send.mock.calls[1][1].name
    expect(printName).toMatch(/^print-\d{8}-\d{6}\.png$/)
    expect(success).toHaveBeenCalledTimes(2)
  })

  it("avisa o erro sem digitar nada", async () => {
    vi.spyOn(toast, "loading").mockReturnValue("t1")
    const error = vi.spyOn(toast, "error").mockReturnValue("t1")
    vi.spyOn(api, "uploadAttachment").mockRejectedValue(new ApiError(413, "too_large", "Grande demais."))
    const { upload, terminal } = setup()

    await upload([new File(["x"], "a.bin")])

    expect(terminal.current.type).not.toHaveBeenCalled()
    expect(error).toHaveBeenCalledWith("Não foi possível anexar a.bin", { id: "t1", description: "Grande demais." })
  })

  it("trata erros que não são Error", async () => {
    vi.spyOn(toast, "loading").mockReturnValue("t1")
    const error = vi.spyOn(toast, "error").mockReturnValue("t1")
    vi.spyOn(api, "uploadAttachment").mockRejectedValue("falhou")
    const { upload } = setup()
    await upload([new File(["x"], "a.bin")])
    expect(error.mock.calls[0][1]).toMatchObject({ description: "Erro desconhecido." })
  })
})
