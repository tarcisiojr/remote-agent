// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"

import { applyThemeCss } from "./org-theme"

const links = () => [...document.head.querySelectorAll<HTMLLinkElement>("link[rel=stylesheet]")]

afterEach(() => {
  vi.useRealTimers()
  document.head.innerHTML = ""
})

it("troca a folha anterior só depois de a nova carregar", async () => {
  const first = applyThemeCss("/api/theme.css")
  links()[0].dispatchEvent(new Event("load"))
  await expect(first).resolves.toBe(true)

  const second = applyThemeCss("/api/v1/themes/thm-1/theme.css")
  expect(links()).toHaveLength(2)
  links()[1].dispatchEvent(new Event("load"))
  await second
  expect(links()).toHaveLength(1)
  expect(links()[0].href).toContain("thm-1")
})

it("mantém o tema atual quando o novo falha ou demora", async () => {
  const ok = applyThemeCss("/api/theme.css")
  links()[0].dispatchEvent(new Event("load"))
  await ok

  const failed = applyThemeCss("/x.css")
  links()[1].dispatchEvent(new Event("error"))
  await expect(failed).resolves.toBe(false)

  vi.useFakeTimers()
  const slow = applyThemeCss("/lento.css", 100)
  vi.advanceTimersByTime(100)
  await expect(slow).resolves.toBe(false)
  expect(links().map((l) => new URL(l.href).pathname)).toEqual(["/api/theme.css"])
})
