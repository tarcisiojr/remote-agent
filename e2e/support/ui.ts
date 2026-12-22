import { expect, type Locator, type Page } from "@playwright/test"

import type { Person } from "./test.ts"

/** Entra pela tela de login. */
export async function signIn(page: Page, person: Pick<Person, "email" | "password">) {
  await page.goto("/")
  await page.getByLabel("E-mail").fill(person.email)
  await page.getByLabel("Senha", { exact: true }).fill(person.password)
  await page.getByRole("button", { name: "Entrar", exact: true }).click()
}

/** O grupo da sandbox na barra lateral; o contador de sessões só aparece com ela conectada. */
export function sandboxHeading(page: Page, title: string): Locator {
  return page.getByRole("button", { name: new RegExp(`^${title}`) })
}

export async function expectConnected(page: Page, title: string) {
  await expect(sandboxHeading(page, title)).toHaveText(/\d+$/, { timeout: 60_000 })
}

/** Cria uma sandbox pela interface e espera ela conectar. */
export async function createSandbox(page: Page, title: string) {
  await page.getByRole("button", { name: "Nova sandbox" }).click()
  await page.getByLabel("Do que se trata").fill(title)
  await page.getByRole("button", { name: "Criar sandbox" }).click()
  await expectConnected(page, title)
}

/** Escolhe uma ação no menu da sandbox. */
export async function sandboxAction(page: Page, title: string, action: string) {
  await page.getByRole("button", { name: `Ações de ${title}` }).click()
  await page.getByRole("menuitem", { name: action }).click()
}

/** Abre uma sessão pela interface e espera o agente eco responder. */
export async function openSession(
  page: Page,
  sandboxTitle: string,
  name: string,
  /** Outro agente homologado, pelo nome dele e pelo que ele mostra ao esperar a pessoa. */
  other?: { agent: string; prompt: string }
): Promise<TerminalPage> {
  await page.getByRole("button", { name: `Nova sessão em ${sandboxTitle}` }).click()
  await page.getByRole("dialog", { name: "Nova sessão" }).getByRole("textbox").fill(name)
  if (other) {
    await page.getByRole("combobox", { name: "Agente" }).click()
    await page.getByRole("option", { name: other.agent, exact: true }).click()
  }
  await page.getByRole("button", { name: "Criar sessão" }).click()
  const terminal = new TerminalPage(page)
  await terminal.expectText(other?.prompt ?? "eco>")
  return terminal
}

/** O terminal da sessão em foco. */
export class TerminalPage {
  readonly page: Page
  readonly screen: Locator

  constructor(page: Page) {
    this.page = page
    this.screen = page.locator(".xterm-rows")
  }

  /**
   * Digita uma linha e tecla Enter, como a pessoa: depois de ver o prompt. Um
   * terminal recém-aberto começa vazio, e o que se digita antes de ele conectar
   * se perde.
   */
  async type(line: string) {
    // Cada agente simulado tem o seu: "eco>", "claude>".
    await expect.poll(() => this.text(), { message: "o terminal mostra o prompt" }).toMatch(/[a-z]+>\s*$/)
    await this.page.getByRole("textbox", { name: "Terminal input" }).focus()
    await this.page.keyboard.type(line)
    await this.page.keyboard.press("Enter")
  }

  /** Espera o texto aparecer, mesmo quebrado entre linhas da tela. */
  async expectText(text: string) {
    await expect.poll(() => this.text(), { message: `o terminal mostra "${text}"`, timeout: 30_000 }).toContain(text)
  }

  /** O que está na tela, sem as quebras do fim de cada linha. */
  async text(): Promise<string> {
    const rows = await this.screen.locator("> div").allTextContents()
    return rows.map((row) => row.replaceAll("\u00a0", " ")).join("")
  }
}
