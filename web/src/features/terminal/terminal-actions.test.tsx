import { createRef } from "react"
import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { AuthStrip } from "./auth-strip"
import { MergeRequestPopover } from "./merge-request-popover"
import { SessionMenu } from "./session-menu"
import type { TerminalHandle } from "./terminal-view"
import { TouchControls } from "./touch-controls"

const { api, toast } = vi.hoisted(() => ({
  api: { killSession: vi.fn(), getGitHub: vi.fn(), createMergeRequest: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => {
  vi.clearAllMocks()
  api.getGitHub.mockResolvedValue({ configured: true, baseUrl: "https://github.com", username: "ana" })
})

it("copia e abre o link de login pedido pelo agente", async () => {
  const user = userEvent.setup()
  render(<AuthStrip url="https://claude.ai/oauth?code=1" />)
  expect(screen.getByText("claude.ai")).toBeTruthy()
  expect(screen.getByText("Abrir").closest("a")?.getAttribute("href")).toBe("https://claude.ai/oauth?code=1")
  await user.click(screen.getByRole("button", { name: "Copiar o link de login" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Link copiado"))
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValueOnce(new Error("negado"))
  await user.click(screen.getByRole("button", { name: "Copiar o link de login" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("encerra a sessão depois de confirmar", async () => {
  api.killSession.mockRejectedValueOnce(new Error("falhou")).mockResolvedValue(undefined)
  const onClosed = vi.fn()
  renderWithQuery(<SessionMenu sandboxId="sbx-1" name="fix" onClosed={onClosed} />)
  const kill = async () => {
    await userEvent.click(screen.getByRole("button", { name: "Mais ações da sessão" }))
    await userEvent.click(await screen.findByRole("menuitem", { name: "Encerrar sessão" }))
    await userEvent.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Encerrar sessão" })
    )
  }
  await kill()
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  await kill()
  await waitFor(() => expect(onClosed).toHaveBeenCalled())
  expect(api.killSession).toHaveBeenCalledWith("sbx-1", "fix")
  expect(toast.success).toHaveBeenCalledWith("Sessão fix encerrada")
})

it("abre um PR como draft com o link no aviso", async () => {
  const open = vi.spyOn(window, "open").mockReturnValue(null)
  api.createMergeRequest.mockRejectedValueOnce(new Error("branch não enviado"))
  api.createMergeRequest.mockResolvedValue({ iid: 12, webUrl: "https://github.com/dono/api/pull/12" })
  renderWithQuery(<MergeRequestPopover sandboxId="sbx-1" repoUrl="https://github.com/dono/api" defaultTarget="dev" />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir PR" }))
  const submit = await screen.findByRole("button", { name: "Abrir pull request" })
  expect((submit as HTMLButtonElement).disabled).toBe(true)
  expect((screen.getByLabelText("Destino") as HTMLInputElement).value).toBe("dev")
  await userEvent.type(screen.getByLabelText("Branch de origem"), "agent/issue-7")
  await userEvent.type(screen.getByLabelText("Título"), "Corrige login")
  await userEvent.type(screen.getByLabelText("Descrição"), "Detalhes")
  await userEvent.click(submit)
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Não foi possível abrir o PR", expect.anything()))
  await userEvent.click(submit)
  await waitFor(() => expect(toast.success).toHaveBeenCalled())
  expect(api.createMergeRequest).toHaveBeenLastCalledWith("sbx-1", {
    sourceBranch: "agent/issue-7",
    targetBranch: "dev",
    title: "Corrige login",
    description: "Detalhes",
  })
  const [message, options] = toast.success.mock.calls[0]
  expect(message).toBe("PR #12 aberto como draft")
  options.action.onClick()
  expect(open).toHaveBeenCalledWith("https://github.com/dono/api/pull/12", "_blank", "noopener")
})

function fakeTerminal(links: string[] = []) {
  const ref = createRef<TerminalHandle>() as { current: TerminalHandle }
  ref.current = {
    submit: vi.fn(),
    paste: vi.fn(),
    key: vi.fn(),
    links: vi.fn(() => links),
    focus: vi.fn(),
  } as unknown as TerminalHandle
  return ref
}

it("escreve ao agente, aperta teclas, cola e anexa pelo toque", async () => {
  const user = userEvent.setup()
  const terminal = fakeTerminal(["https://claude.ai/login"])
  const onAttach = vi.fn()
  render(<TouchControls terminal={terminal} onAttach={onAttach} />)
  const send = screen.getByRole("button", { name: "Enviar" })
  expect((send as HTMLButtonElement).disabled).toBe(true)
  await user.type(screen.getByLabelText("Mensagem para o agente"), "rode os testes")
  await user.click(send)
  expect(terminal.current.submit).toHaveBeenCalledWith("rode os testes")

  await user.click(screen.getByRole("button", { name: "Esc" }))
  await user.click(screen.getByRole("button", { name: "Control + C" }))
  expect(terminal.current.key).toHaveBeenCalledWith("\x1b")
  expect(terminal.current.key).toHaveBeenCalledWith("\x03")

  await navigator.clipboard.writeText("copiado")
  await user.click(screen.getByRole("button", { name: "Colar" }))
  await waitFor(() => expect(terminal.current.paste).toHaveBeenCalledWith("copiado"))
  vi.spyOn(navigator.clipboard, "readText").mockRejectedValueOnce(new Error("negado"))
  await user.click(screen.getByRole("button", { name: "Colar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  await user.click(screen.getByRole("button", { name: "Anexar arquivo" }))
  expect(onAttach).toHaveBeenCalled()

  await user.click(screen.getByRole("button", { name: "Links" }))
  expect((await screen.findByText("https://claude.ai/login")).getAttribute("href")).toBe("https://claude.ai/login")
})

it("avisa quando não há links na tela", async () => {
  render(<TouchControls terminal={fakeTerminal()} onAttach={vi.fn()} />)
  await userEvent.click(screen.getByRole("button", { name: "Links" }))
  expect(await screen.findByText("Nenhum link na tela agora.")).toBeTruthy()
})
