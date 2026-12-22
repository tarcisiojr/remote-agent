import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it } from "vitest"

import { ShortcutsPopover } from "./shortcuts-popover"

it("lista os atalhos de teclado", async () => {
  render(<ShortcutsPopover />)
  await userEvent.click(screen.getByRole("button", { name: /Atalhos/ }))
  expect(await screen.findByText("Próxima sessão")).toBeTruthy()
  expect(screen.getByText("Anexar arquivo")).toBeTruthy()
  expect(screen.getByText("Ir para sessão ou sandbox")).toBeTruthy()
})
