import { act, render, screen, waitFor, within } from "@testing-library/react"
import { useQuery } from "@tanstack/react-query"
import userEvent from "@testing-library/user-event"
import { Toaster } from "sonner"
import { afterAll, beforeEach, expect, it, vi } from "vitest"

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { renderWithQuery } from "@/test/render"
import { rememberedSettings, noteSettings, takeLink } from "@/lib/session-link"
import { AuthGate, useMe } from "./auth-gate"

const { api } = vi.hoisted(() => ({
  api: {
    me: vi.fn(),
    getLoginOptions: vi.fn(),
    getProductName: vi.fn(),
    loginWithPassword: vi.fn(),
    startLoginFactor: vi.fn(),
    finishLogin: vi.fn(),
    getLoginTime: vi.fn(),
    touchLogin: vi.fn(),
  },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const { ApiError } = await import("@/lib/api")

function Hello() {
  return <p>Olá, {useMe().name}</p>
}

beforeEach(() => {
  vi.clearAllMocks()
  window.history.replaceState(null, "", "/")
  sessionStorage.clear()
  api.getProductName.mockResolvedValue("")
  api.getLoginTime.mockResolvedValue({ endsIn: 43_200, idleSeconds: 0 })
  api.touchLogin.mockResolvedValue({ endsIn: 43_200, idleSeconds: 0 })
  api.getLoginOptions.mockResolvedValue({ local: true, sso: true, providers: [{ id: "lp-1", name: "Google" }] })
})

// O sonner tira o aviso da tela 200 ms depois, mesmo desmontado: sem esperar, dispara sem o jsdom.
afterAll(() => new Promise((done) => setTimeout(done, 300)))

it("mostra a aplicação para quem já entrou", async () => {
  api.me.mockResolvedValue({ id: "u", name: "Ana", email: "a@x", role: "dev" })
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  expect(screen.getByLabelText("Carregando")).toBeTruthy()
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
})

it("exige o AuthGate para saber quem entrou", () => {
  vi.spyOn(console, "error").mockImplementation(() => {})
  expect(() => render(<Hello />)).toThrow(/dentro de AuthGate/)
})

it("avisa quando o servidor está fora do ar e tenta de novo", async () => {
  api.me.mockRejectedValueOnce(new Error("rede")).mockResolvedValue({ id: "u", name: "Ana" })
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  expect(await screen.findByRole("img", { name: "Remote Agents" })).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
})

it("entra com e-mail e senha, trocando a senha no primeiro acesso", async () => {
  api.me.mockRejectedValue(new ApiError(401, "unauthenticated", "entre"))
  api.getProductName.mockResolvedValue("Agentes da Empresa")
  api.loginWithPassword
    .mockRejectedValueOnce(new ApiError(401, "invalid_credentials", "e-mail ou senha incorretos"))
    .mockRejectedValueOnce(new ApiError(403, "password_change_required", "troque a senha"))
    .mockResolvedValue(undefined)
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  expect(await screen.findByRole("heading", { name: "Agentes da Empresa" })).toBeTruthy()
  await screen.findByText("Entrar com SSO")
  expect(document.title).toBe("Agentes da Empresa")
  expect(screen.getByText("Entrar com SSO").closest("a")!.getAttribute("href")).toBe("/api/auth/login")
  expect(screen.getByText("Entrar com Google").closest("a")!.getAttribute("href")).toContain("provider=lp-1")

  await userEvent.type(screen.getByLabelText("E-mail"), "ana@x.com")
  await userEvent.type(screen.getByLabelText("Senha"), "errada{Enter}")
  expect(await screen.findByText("e-mail ou senha incorretos")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Mostrar senha" }))
  expect((screen.getByLabelText("Senha") as HTMLInputElement).type).toBe("text")

  await userEvent.click(screen.getByRole("button", { name: "Entrar" }))
  const next = await screen.findByLabelText("Nova senha")
  await userEvent.type(next, "uma-senha-nova-longa{Enter}")
  await waitFor(() =>
    expect(api.loginWithPassword).toHaveBeenLastCalledWith("ana@x.com", "errada", "uma-senha-nova-longa")
  )
})

it("mostra o erro que voltou do provedor e só os provedores quando não há senha", async () => {
  window.history.replaceState(null, "", "/?login_error=denied")
  api.me.mockRejectedValue(new ApiError(401, "unauthenticated", "entre"))
  api.getLoginOptions.mockResolvedValue({ local: false, sso: true, providers: [] })
  renderWithQuery(<AuthGate>x</AuthGate>)
  expect(await screen.findByText("Entrar com SSO")).toBeTruthy()
  expect(screen.getByRole("alert")).toBeTruthy()
  expect(window.location.search).toBe("")
  expect(screen.queryByLabelText("E-mail")).toBeNull()
})

it("avisa quando não consegue ler as formas de entrar", async () => {
  api.me.mockRejectedValue(new ApiError(401, "unauthenticated", "entre"))
  api.getLoginOptions
    .mockRejectedValueOnce(new Error("fora do ar"))
    .mockResolvedValue({ local: false, sso: false, providers: [] })
  renderWithQuery(<AuthGate>x</AuthGate>)
  expect(await screen.findByText("fora do ar")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  await waitFor(() => expect(screen.queryByText("fora do ar")).toBeNull())
})

const ended = () => new ApiError(401, "unauthenticated", "entre")

/** Uma tela que consulta sozinha, como a lista de sandboxes. */
function Polling({ read }: { read: () => Promise<string> }) {
  const { data, refetch } = useQuery({ queryKey: ["dados"], queryFn: read })
  return (
    <>
      <p>{data}</p>
      <button onClick={() => void refetch()}>Consultar</button>
    </>
  )
}

it("quando o login acaba, pede para entrar de novo, volta ao lugar e esquece o que foi lido", async () => {
  window.history.replaceState(null, "", "/#/sandbox/sbx-1/main")
  noteSettings("secrets")
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  api.getLoginOptions.mockResolvedValue({ local: true, sso: false, providers: [] })
  api.loginWithPassword.mockResolvedValue(undefined)
  const read = vi.fn().mockResolvedValue("de Ana")
  renderWithQuery(
    <AuthGate>
      <Polling read={read} />
    </AuthGate>
  )
  expect(await screen.findByText("de Ana")).toBeTruthy()

  read.mockRejectedValue(ended())
  api.me.mockRejectedValue(ended())
  await userEvent.click(screen.getByRole("button", { name: "Consultar" }))
  expect(await screen.findByText("Seu login acabou")).toBeTruthy()
  expect(rememberedSettings()).toBe("secrets")
  expect(takeLink()).toEqual({ sandboxId: "sbx-1", name: "main" })

  api.me.mockResolvedValue({ id: "v", name: "Bia" })
  read.mockReturnValue(new Promise(() => {}))
  await userEvent.type(await screen.findByLabelText("E-mail"), "bia@example.com")
  await userEvent.type(screen.getByLabelText("Senha"), "uma-senha{Enter}")
  expect(await screen.findByRole("button", { name: "Consultar" })).toBeTruthy()
  expect(screen.queryByText("de Ana")).toBeNull()
  noteSettings(null)
})

it("um erro que não é do login não tira a pessoa da tela", async () => {
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  renderWithQuery(
    <AuthGate>
      <Polling read={() => Promise.reject(new ApiError(500, "internal", "falhou"))} />
      <Hello />
    </AuthGate>
  )
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Consultar" }))
  expect(api.me).toHaveBeenCalledTimes(1)
})

const loginEndsIn = (endsIn: number) => {
  api.getLoginTime.mockResolvedValue({ endsIn, idleSeconds: 0 })
  api.touchLogin.mockResolvedValue({ endsIn, idleSeconds: 0 })
}

/** Uma tela em que a pessoa está escrevendo. */
const openWriting = async () => {
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  loginEndsIn(200)
  api.loginWithPassword.mockResolvedValue(undefined)
  renderWithQuery(
    <>
      <AuthGate>
        <Hello />
        <textarea aria-label="Rascunho" />
      </AuthGate>
      <Toaster />
    </>
  )
  await userEvent.type(await screen.findByLabelText("Rascunho"), "meia frase")
  await userEvent.click(await screen.findByRole("button", { name: "Entrar de novo" }))
  return within(await screen.findByRole("dialog", { name: "Entre de novo para renovar o login" }))
}
const nextFrame = () => new Promise((done) => requestAnimationFrame(done))
const draft = () => (screen.getByLabelText("Rascunho") as HTMLTextAreaElement).value

it("do aviso, entra de novo por cima da tela, sem perder o que estava escrito", async () => {
  let dialog = await openWriting()
  expect(draft()).toBe("meia frase")
  // O aviso que abriu o login leva um instante para sair da tela.
  await waitFor(() => expect(screen.queryByText(/Seu login acaba às/)).toBeNull())
  // Já fora da tela, o sonner ainda o dispensa pelo id até dois quadros depois, e levaria o novo junto.
  await nextFrame()
  await nextFrame()
  await userEvent.click(dialog.getByRole("button", { name: "Agora não" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(draft()).toBe("meia frase")

  // Quem desistiu ainda precisa de um jeito de renovar: o aviso volta.
  await userEvent.click(await screen.findByRole("button", { name: "Entrar de novo" }))
  dialog = within(await screen.findByRole("dialog"))
  loginEndsIn(43_200)
  await userEvent.type(await dialog.findByLabelText("E-mail"), "ana@example.com")
  await userEvent.type(dialog.getByLabelText("Senha"), "uma-senha{Enter}")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(draft()).toBe("meia frase")
})

it("um formulário aberto num popover continua embaixo do aviso e do login", async () => {
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  loginEndsIn(200)
  renderWithQuery(
    <>
      <AuthGate>
        <Popover>
          <PopoverTrigger>Nova</PopoverTrigger>
          <PopoverContent>
            <textarea aria-label="Rascunho" />
          </PopoverContent>
        </Popover>
      </AuthGate>
      <Toaster />
    </>
  )
  await userEvent.click(await screen.findByRole("button", { name: "Nova" }))
  await userEvent.type(await screen.findByLabelText("Rascunho"), "meia frase")
  await userEvent.click(await screen.findByText("Entrar de novo"))
  const email = await screen.findByLabelText("E-mail")
  await userEvent.type(email, "ana@example.com")
  expect((email as HTMLInputElement).value).toBe("ana@example.com")
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByLabelText("E-mail")).toBeNull())
  expect(draft()).toBe("meia frase")
  // Sem o login por cima, volta a fechar como sempre.
  await userEvent.click(screen.getByLabelText("Rascunho"))
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByLabelText("Rascunho")).toBeNull())
})

it("o provedor abre em outra aba, e ao voltar a tela percebe que o login foi renovado", async () => {
  const dialog = await openWriting()
  const link = (await dialog.findByText("Entrar com SSO")).closest("a")!
  expect(link.target).toBe("_blank")
  window.dispatchEvent(new Event("focus"))
  expect(await screen.findByRole("dialog")).toBeTruthy() // voltou sem ter entrado
  loginEndsIn(43_200)
  window.dispatchEvent(new Event("focus"))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(draft()).toBe("meia frase")
})

it("se quem entrou de novo é outra pessoa, a tela dela começa do zero", async () => {
  await openWriting()
  api.me.mockResolvedValue({ id: "v", name: "Bia" })
  window.dispatchEvent(new Event("focus"))
  expect(await screen.findByText("Olá, Bia")).toBeTruthy()
  expect(draft()).toBe("")
})

const needs = (code: string) => new ApiError(403, code, code)

/** Digita a senha certa numa conta que ainda precisa do código. */
const enterUntilCode = async (code: string) => {
  api.me.mockRejectedValue(ended())
  api.loginWithPassword.mockRejectedValue(needs(code))
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  await userEvent.type(await screen.findByLabelText("E-mail"), "ana@example.com")
  await userEvent.type(screen.getByLabelText("Senha"), "uma-senha-longa{Enter}")
}

it("pede o código a quem tem segundo fator, aceita colado e só então entra", async () => {
  await enterUntilCode("second_factor_required")
  const field = await screen.findByLabelText("Código do aplicativo")
  expect(field).toHaveFocus()
  expect(field).toHaveAttribute("autocomplete", "one-time-code")
  expect(field).toHaveAttribute("inputmode", "numeric")
  expect(screen.queryByText("Entrar com SSO")).toBeNull()
  expect(screen.getByRole("button", { name: "Entrar" })).toBeDisabled()

  api.finishLogin.mockRejectedValueOnce(new ApiError(401, "wrong_code", "código incorreto"))
  await userEvent.paste("123 456")
  await userEvent.keyboard("{Enter}")
  expect(await screen.findByText(/^Código incorreto ou já usado. Espere o próximo/)).toBeTruthy()
  expect(field).toBeInvalid()

  api.finishLogin.mockResolvedValue({ recoveryCodes: [] })
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  await userEvent.click(screen.getByRole("button", { name: "Entrar" }))
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
  expect(api.finishLogin).toHaveBeenLastCalledWith("123 456")
})

it("entra com um código de recuperação", async () => {
  await enterUntilCode("second_factor_required")
  api.finishLogin.mockResolvedValue({ recoveryCodes: [] })
  await userEvent.click(await screen.findByRole("button", { name: /usar um código de recuperação/ }))
  const field = screen.getByLabelText("Código de recuperação")
  expect(field).toHaveAttribute("inputmode", "text")
  await userEvent.type(field, "abcd-efgh-ijkl-mnop{Enter}")
  await waitFor(() => expect(api.finishLogin).toHaveBeenCalledWith("abcd-efgh-ijkl-mnop"))
})

it("volta à senha quando o login à espera do código acabou, ou a pedido", async () => {
  await enterUntilCode("second_factor_required")
  api.finishLogin.mockRejectedValue(new ApiError(401, "login_step_ended", "o login demorou demais"))
  await userEvent.type(await screen.findByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText("o login demorou demais")).toBeTruthy()
  expect(screen.getByLabelText("E-mail")).toHaveValue("ana@example.com")
  expect(screen.getByLabelText("Senha")).toHaveValue("")
  expect(screen.getByLabelText("Senha")).toHaveFocus()
  expect(screen.getByText("Entrar com SSO")).toBeTruthy()

  await userEvent.type(screen.getByLabelText("Senha"), "uma-senha-longa{Enter}")
  await userEvent.click(await screen.findByRole("button", { name: "Voltar" }))
  expect(screen.getByLabelText("Senha")).toBeTruthy()
  expect(screen.queryByText("o login demorou demais")).toBeNull()
})

it("sem terminar o segundo fator, a senha provisória continua a valer, e continua no campo", async () => {
  api.me.mockRejectedValue(ended())
  api.loginWithPassword
    .mockRejectedValueOnce(needs("password_change_required"))
    .mockRejectedValueOnce(needs("second_factor_required"))
  renderWithQuery(<AuthGate>x</AuthGate>)
  await userEvent.type(await screen.findByLabelText("E-mail"), "ana@example.com")
  await userEvent.type(screen.getByLabelText("Senha"), "provisoria{Enter}")
  await userEvent.type(await screen.findByLabelText("Nova senha"), "uma-senha-nova-longa{Enter}")
  await userEvent.click(await screen.findByRole("button", { name: "Voltar" }))
  expect(screen.getByLabelText("Senha")).toHaveValue("provisoria")
})

it("quem precisa ligar o segundo fator guarda os códigos antes de a plataforma abrir", async () => {
  api.startLoginFactor.mockResolvedValue({ secret: "ABCDEFGH", uri: "otpauth://totp/x?secret=ABCDEFGH" })
  await enterUntilCode("second_factor_setup_required")
  expect(await screen.findByRole("heading", { name: "Ligue o segundo fator para entrar" })).toHaveFocus()
  expect(screen.getByRole("img", { name: /QR code/ })).toBeTruthy()
  expect(screen.getByText("ABCD EFGH")).toBeTruthy()

  api.finishLogin.mockResolvedValue({ recoveryCodes: ["aaaa-1111", "bbbb-2222"] })
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText("bbbb-2222")).toBeTruthy()
  // Quem foi guardar os códigos em outro lugar e voltou ainda os encontra aqui.
  const reads = api.me.mock.calls.length
  window.dispatchEvent(new Event("visibilitychange"))
  window.dispatchEvent(new Event("focus"))
  expect(api.me).toHaveBeenCalledTimes(reads)
  await userEvent.click(screen.getByRole("button", { name: "Já guardei, entrar" }))
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
})

it("ao entrar de novo por cima da tela, os códigos também esperam", async () => {
  const dialog = await openWriting()
  api.loginWithPassword.mockRejectedValue(needs("second_factor_setup_required"))
  api.startLoginFactor.mockResolvedValue({ secret: "ABCDEFGH", uri: "otpauth://totp/x?secret=ABCDEFGH" })
  api.finishLogin.mockResolvedValue({ recoveryCodes: ["aaaa-1111"] })
  await userEvent.type(await dialog.findByLabelText("E-mail"), "ana@example.com")
  await userEvent.type(dialog.getByLabelText("Senha"), "uma-senha{Enter}")
  await userEvent.type(await dialog.findByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await dialog.findByText("aaaa-1111")).toBeTruthy()
  // Sair daqui perderia os códigos: nem o Esc fecha.
  expect(dialog.queryByRole("button", { name: "Agora não" })).toBeNull()
  await userEvent.keyboard("{Escape}")
  expect(dialog.getByText("aaaa-1111")).toBeTruthy()
  loginEndsIn(43_200)
  const asked = api.getLoginTime.mock.calls.length
  window.dispatchEvent(new Event("focus"))
  await waitFor(() => expect(api.getLoginTime.mock.calls.length).toBeGreaterThan(asked))
  expect(dialog.getByText("aaaa-1111")).toBeTruthy()
  await userEvent.click(dialog.getByRole("button", { name: "Já guardei, entrar" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(draft()).toBe("meia frase")
})

const NEW_FACTOR = { secret: "ABCDEFGH", uri: "otpauth://totp/x?secret=ABCDEFGH" }

it("se o login falha depois de ligar o fator, mostra os códigos e manda entrar de novo", async () => {
  api.startLoginFactor.mockResolvedValue(NEW_FACTOR)
  api.me.mockRejectedValue(ended())
  api.loginWithPassword
    .mockRejectedValueOnce(needs("password_change_required"))
    .mockRejectedValueOnce(needs("second_factor_setup_required"))
  api.finishLogin.mockResolvedValue({ recoveryCodes: ["aaaa-1111"], loginAgain: true })
  renderWithQuery(<AuthGate>x</AuthGate>)
  await userEvent.type(await screen.findByLabelText("E-mail"), "ana@example.com")
  await userEvent.type(screen.getByLabelText("Senha"), "provisoria{Enter}")
  await userEvent.type(await screen.findByLabelText("Nova senha"), "uma-senha-nova-longa{Enter}")
  await userEvent.type(await screen.findByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText("aaaa-1111")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Já guardei, entrar de novo" }))
  expect(await screen.findByText(/^O segundo fator está ligado. Entre de novo/)).toBeTruthy()
  // A senha nova já foi gravada: a provisória não serve mais.
  expect(screen.getByLabelText("Senha")).toHaveValue("")
})

it("quem volta e recomeça a ligar no login vê que a chave é outra", async () => {
  api.startLoginFactor.mockResolvedValue(NEW_FACTOR)
  await enterUntilCode("second_factor_setup_required")
  await screen.findByRole("img", { name: /QR code/ })
  expect(screen.queryByText(/Esta é uma chave nova/)).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await userEvent.type(screen.getByLabelText("Senha"), "uma-senha-longa{Enter}")
  expect(await screen.findByText(/Esta é uma chave nova/)).toBeTruthy()
})

it("a chave e os códigos do login não ficam na memória", async () => {
  api.me.mockRejectedValue(ended())
  api.loginWithPassword.mockRejectedValue(needs("second_factor_setup_required"))
  api.startLoginFactor.mockResolvedValue(NEW_FACTOR)
  api.finishLogin.mockResolvedValue({ recoveryCodes: ["aaaa-1111"] })
  const { client } = renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  await userEvent.type(await screen.findByLabelText("E-mail"), "ana@example.com")
  await userEvent.type(screen.getByLabelText("Senha"), "uma-senha-longa{Enter}")
  await userEvent.type(await screen.findByLabelText("Código do aplicativo"), "123456{Enter}")
  api.me.mockResolvedValue({ id: "u", name: "Ana" })
  await userEvent.click(await screen.findByRole("button", { name: "Já guardei, entrar" }))
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
  const kept = () =>
    JSON.stringify(
      client
        .getMutationCache()
        .getAll()
        .map((m) => m.state.data ?? null)
    )
  await waitFor(() => expect(kept()).not.toMatch(/ABCDEFGH|aaaa-1111/))
})

it("ir ao aplicativo de códigos e voltar não perde o login pela metade", async () => {
  await enterUntilCode("second_factor_required")
  await userEvent.type(await screen.findByLabelText("Código do aplicativo"), "123")
  let answer = () => {}
  api.me.mockImplementation(() => new Promise((_, reject) => (answer = () => reject(ended()))))
  const reads = api.me.mock.calls.length
  window.dispatchEvent(new Event("visibilitychange"))
  await waitFor(() => expect(api.me.mock.calls.length).toBeGreaterThan(reads))
  await act(async () => answer())
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "456")
  expect(screen.getByLabelText("Código do aplicativo")).toHaveValue("123456")
})
