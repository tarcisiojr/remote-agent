import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { expect, it, vi } from "vitest"

import { usePages } from "./use-pages"

it("junta as páginas e para na última", async () => {
  const fetchPage = vi.fn(async (cursor?: string) =>
    cursor ? { items: [3], nextCursor: null } : { items: [1, 2], nextCursor: "c1" }
  )
  const client = new QueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  const { result } = renderHook(() => usePages(["x"], fetchPage, 60_000), { wrapper })
  await waitFor(() => expect(result.current.items).toEqual([1, 2]))
  expect(result.current.hasNextPage).toBe(true)
  await act(async () => void (await result.current.fetchNextPage()))
  await waitFor(() => expect(result.current.items).toEqual([1, 2, 3]))
  expect(fetchPage).toHaveBeenLastCalledWith("c1")
  expect(result.current.hasNextPage).toBe(false)
})
