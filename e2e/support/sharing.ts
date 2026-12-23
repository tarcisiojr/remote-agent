import type { Browser, Page } from "@playwright/test"

import type { Api } from "./api.ts"
import { expect, type Person } from "./test.ts"
import { signIn } from "./ui.ts"

/** Um time com as pessoas dadas, e a mais uma como maintainer se houver. */
export async function makeTeam(admin: Person["api"], members: Person[], maintainers: Person[] = []) {
  const name = `Dados ${members[0].email.split(/[-@]/)[1]}`
  const { id } = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  for (const person of [...members, ...maintainers]) {
    const role = maintainers.includes(person) ? "maintainer" : "member"
    await admin.send("POST", `/api/v1/teams/${id}/members`, { email: person.email, role })
  }
  return { id, name }
}

/** Troca as regras de compartilhar da organização; vazio, volta às de fábrica. */
export async function setSharing(admin: Api, sharing: object) {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sharing } })
}

/** Outra pessoa, no navegador dela. */
export async function browserOf(browser: Browser, person: Person): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  await signIn(page, person)
  return page
}

/** O campo de sugerir, na tela de quem acompanha. */
export const suggestField = (guest: Page) => guest.getByRole("textbox", { name: "Sugerir um texto para o agente" })

/** A colega sugere pela tela dela. */
export async function suggest(guest: Page, text: string) {
  await suggestField(guest).fill(text)
  await guest.getByRole("button", { name: "Sugerir", exact: true }).click()
  await expect(suggestField(guest)).toHaveValue("")
}

/** Convida pela API e abre a sessão no navegador da colega. */
export async function shareWith(browser: Browser, owner: Person, person: Person, sandboxId: string, session: string, level: string) {
  const shares = `/api/v1/sandboxes/${sandboxId}/sessions/${session}/shares`
  const made = await owner.api.send<{ shares: { id: string }[] }>("POST", shares, { email: person.email, seconds: 600, level })
  const guest = await browserOf(browser, person)
  await guest.getByRole("region", { name: "Compartilhadas comigo" }).getByRole("button").click()
  await expect(guest.getByText(/Você está acompanhando a sessão de/)).toBeVisible()
  return { guest, shareId: made.shares[0].id }
}
