import { randomBytes } from "node:crypto"
import { expect, test as base, type Page } from "@playwright/test"

import { Api, type Sandbox } from "./api.ts"
import { adminPassword, platform } from "./platform.ts"
import { signIn } from "./ui.ts"

/** Uma conta criada para um teste, com a API já logada nela. */
export interface Person {
  name: string
  email: string
  password: string
  api: Api
  /** Cria uma sandbox pela API e espera ela conectar. */
  createSandbox(request: { title: string; repoUrl?: string; blueprint?: string; teamId?: string }): Promise<Sandbox>
}

interface Fixtures {
  /** Cria uma pessoa só deste teste: ninguém mais vê as sandboxes dela. */
  newPerson: (name: string, role?: "dev" | "admin") => Promise<Person>
  /** A pessoa do teste (papel dev). */
  person: Person
  /** A página com a pessoa do teste já dentro da plataforma. */
  app: Page
}

export const test = base.extend<Fixtures, { admin: Api }>({
  admin: [
    // eslint-disable-next-line no-empty-pattern
    async ({}, use) => {
      const api = await Api.login(platform.admin.email, adminPassword)
      await use(api)
      await api.close()
    },
    { scope: "worker" },
  ],

  newPerson: async ({ admin }, use) => {
    const people: Person[] = []
    await use(async (name, role = "dev") => {
      const email = `${name.toLowerCase()}-${randomBytes(4).toString("hex")}@example.com`
      const created = await admin.send<{ password: string }>("POST", "/api/v1/access/people", { name, email, role })
      const password = randomBytes(12).toString("hex")
      const api = await Api.login(email, created.password, password)
      const person: Person = { name, email, password, api, createSandbox: (request) => createSandbox(api, request) }
      people.push(person)
      return person
    })
    for (const person of people) await person.api.close()
  },

  person: async ({ newPerson }, use) => use(await newPerson("Ana")),

  app: async ({ page, person }, use) => {
    await signIn(page, person)
    await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
    await use(page)
  },
})

async function createSandbox(api: Api, request: { title: string; repoUrl?: string; blueprint?: string; teamId?: string }): Promise<Sandbox> {
  const { id } = await api.send<Sandbox>("POST", "/api/v1/sandboxes", { blueprint: "linux-claude", ...request })
  await expect
    .poll(
      async () => {
        const { state, connected, ...rest } = await api.sandbox(id)
        if (state === "failed") throw new Error(`a sandbox falhou: ${JSON.stringify(rest)}`)
        return state === "running" && connected
      },
      { message: `sandbox ${id} conectada`, timeout: 60_000 }
    )
    .toBe(true)
  return api.sandbox(id)
}

export { expect }
