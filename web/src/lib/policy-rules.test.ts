import { expect, it } from "vitest"

import { describeRule, openingOf, POLICY_RULES } from "./policy-rules"
import profiles from "./policy-profiles.json"
import { FACTORY } from "./security"

const names = (tree: object, prefix = ""): string[] =>
  Object.entries(tree).flatMap(([name, value]) =>
    value && typeof value === "object" && !Array.isArray(value) ? names(value, `${prefix}${name}.`) : [prefix + name]
  )

// O control plane confere que o Padrão tem todas as regras e que este arquivo é igual ao dele.
it("toda regra do perfil Padrão tem nome na tela, e diz o que causa ao abrir, fechar ou mudar", () => {
  expect(Object.keys(POLICY_RULES).sort()).toEqual(names(profiles.standard).sort())
  for (const [rule, { opening, closing, changing }] of Object.entries(POLICY_RULES)) {
    const sideless = profiles.sideless.includes(rule)
    expect([rule, !!opening, !!closing, !!changing]).toEqual([rule, !sideless, !sideless, sideless])
  }
})

it("o risco diz o que passa a valer com o valor novo", () => {
  expect(openingOf("git.protectDefault", "off", "all")).toMatch(/também nas tarefas/)
  expect(openingOf("git.protectDefault", "tasks", "all")).toMatch(/As tarefas continuam impedidas/)
  expect(openingOf("git.pushOptions", "off", "all")).toMatch(/^Também nas tarefas/)
  expect(openingOf("git.pushOptions", "tasks", "all")).toMatch(/^Nas sandboxes que as pessoas abrem/)
  expect(openingOf("git.protected", ["b", "c"], ["a", "b", "d/*"])).toMatch(/direto em a, d\/\*, sem revisão/)
  expect(openingOf("blueprints.blockFrom", "never", "high")).toMatch(/até as críticas/)
  expect(openingOf("blueprints.blockFrom", "critical", "high")).toMatch(/faixa “críticas”/)
  expect(openingOf("apiTokens.loginDays", 0, 30)).toMatch(/nunca mais entre/)
  expect(openingOf("apiTokens.loginDays", 60, 30)).toMatch(/por mais tempo sem/)
  expect(openingOf("sandbox.gpu", true, false)).toBeUndefined()
})

// FACTORY fica no código para a tela não carregar os perfis; aqui se vê que são os mesmos valores.
it("os valores de uma instalação nova são os do perfil Padrão", () => {
  const { git, sandbox, blueprints, review } = profiles.standard
  expect({ ...git, ...sandbox, ...blueprints, ...review }).toEqual({ ...FACTORY, protected: [] })
})

it("mostra os valores como a pessoa os lê", () => {
  const show = (rule: string, value: unknown) => describeRule(rule).value(value as never)
  expect(show("noWebhooks", true)).toBe("Proibido")
  expect(show("git.protected", [])).toBe("Nenhum")
  expect(show("git.protected", ["a", "b/*"])).toBe("a, b/*")
  expect(show("git.protectDefault", "tasks")).toBe("Só nas tarefas")
  expect(show("blueprints.blockFrom", "never")).toBe("Só avisar")
  expect(show("blueprints.unfixed", true)).toBe("Contam")
  expect(show("blueprints.unfixed", false)).toBe("Não contam")
  expect(show("blueprints.unverified", true)).toBe("Impedir")
  expect(show("blueprints.unverified", false)).toBe("Só avisar")
  expect(show("apiTokens.loginDays", 0)).toBe("Não exige")
  expect(show("apiTokens.loginDays", 30)).toBe("A cada 30 dias")
  expect(show("review.maxMinutes", 20)).toBe("20 minutos")
  expect(show("review.maxDiffKB", 256)).toBe("256 KB")
  expect(show("review.maxComments", 5)).toBe("5")
  expect(show("authorship.label", "")).toBe("Nenhuma")
  expect(show("authorship.commit", true)).toBe("Sim")
  expect(show("authorship.commit", false)).toBe("Não")
})

it("uma regra desconhecida aparece pelo nome", () => {
  expect(describeRule("sandbox.gpu").label).toBe("sandbox.gpu")
  expect(describeRule("sandbox.gpu").value({ on: true } as never)).toBe('{"on":true}')
})
