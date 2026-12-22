import { screen } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { useSessionShares } from "./use-sharing"

const { api } = vi.hoisted(() => ({ api: { getSessionShares: vi.fn() } }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

afterEach(() => vi.useRealTimers())

function Probe({ waiting }: { waiting: number }) {
  const { data } = useSessionShares("sbx-1", "fix", { waiting })
  return <p>{data ? `${data.suggestions.length} sugestões` : "carregando"}</p>
}

it("acha a sugestão de um convite feito em outra aba", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  api.getSessionShares.mockResolvedValue({ shares: [], suggestions: [] })
  renderWithQuery(<Probe waiting={0} />)
  await screen.findByText("0 sugestões")
  await vi.advanceTimersByTimeAsync(20_000)
  expect(api.getSessionShares).toHaveBeenCalledOnce() // sem convites, não insiste

  renderWithQuery(<Probe waiting={1} />)
  await vi.waitFor(() => expect(api.getSessionShares).toHaveBeenCalledTimes(2))
  api.getSessionShares.mockResolvedValue({ shares: [{ id: "shr1" }], suggestions: [{ id: "sug1" }] })
  await vi.advanceTimersByTimeAsync(5_000)
  expect(await screen.findByText("1 sugestões")).toBeTruthy()
})
