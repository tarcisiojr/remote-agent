import { expect, it } from "vitest"

import { describeRule, POLICY_RULES } from "./policy-rules"
import profiles from "./policy-profiles.json"

const names = (tree: object, prefix = ""): string[] =>
  Object.entries(tree).flatMap(([name, value]) =>
    value && typeof value === "object" && !Array.isArray(value) ? names(value, `${prefix}${name}.`) : [prefix + name]
  )

// O control plane confere que o Padrão tem todas as regras e que este arquivo é igual ao dele.
it("toda regra do perfil Padrão tem nome na tela, e diz o que acontece ao fechar", () => {
  expect(Object.keys(POLICY_RULES).sort()).toEqual(names(profiles.standard).sort())
  const silent = Object.keys(POLICY_RULES).filter((rule) => !POLICY_RULES[rule].closing)
  expect(silent.every((rule) => rule.startsWith("authorship."))).toBe(true)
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
