import { screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

/** Escolhe uma ação no menu "…" de uma linha. */
export async function rowAction(name: string, action: string) {
  await userEvent.click(await screen.findByRole("button", { name: `Mais ações de ${name}` }))
  await userEvent.click(await screen.findByRole("menuitem", { name: action }))
}
