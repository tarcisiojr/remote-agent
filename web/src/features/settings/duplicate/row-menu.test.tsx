import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import { rowAction } from "@/test/row-menu"
import { ConfirmDialog } from "../confirm-delete-button"
import { DuplicateForm } from "./duplicate-form"
import { RowMenu } from "./row-menu"

const menu = (props: Partial<Parameters<typeof RowMenu>[0]> = {}) => (
  <RowMenu
    name="Acme"
    onDuplicate={vi.fn()}
    remove={(open, setOpen) => (
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title="Apagar Acme?"
        description="Some da lista."
        confirmLabel="Apagar"
        onConfirm={vi.fn()}
      />
    )}
    {...props}
  />
)

it("desistir de apagar devolve o foco ao menu", async () => {
  render(menu())
  await rowAction("Acme", "Apagar")
  await userEvent.click(await screen.findByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.getByRole("button", { name: "Mais ações de Acme" })).toHaveFocus())
})

it("o que não se pode apagar ainda se duplica", async () => {
  const onDuplicate = vi.fn()
  render(menu({ removeDisabled: true, onDuplicate }))
  await userEvent.click(screen.getByRole("button", { name: "Mais ações de Acme" }))
  expect(await screen.findByRole("menuitem", { name: "Apagar" })).toHaveAttribute("aria-disabled", "true")
  await userEvent.click(screen.getByRole("menuitem", { name: "Duplicar" }))
  expect(onDuplicate).toHaveBeenCalledWith(screen.getByRole("button", { name: "Mais ações de Acme" }))
})

it("Esc fecha a cópia, menos com uma lista aberta por cima", async () => {
  const onCancel = vi.fn()
  render(
    <DuplicateForm from="Acme" focus="nome" onCancel={onCancel}>
      <input id="nome" aria-label="Nome" defaultValue="Acme (cópia)" />
      <button aria-expanded="true">Lista</button>
    </DuplicateForm>
  )
  expect(screen.getByLabelText("Nome")).toHaveFocus()
  screen.getByRole("button", { name: "Lista" }).focus()
  await userEvent.keyboard("{Escape}")
  expect(onCancel).not.toHaveBeenCalled()
  screen.getByLabelText("Nome").focus()
  await userEvent.keyboard("{Escape}")
  expect(onCancel).toHaveBeenCalledOnce()
})
