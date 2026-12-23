import profiles from "../policy-profiles.json"
import { ApiError, type PlatformApi, type PolicyChange, type PolicyComparison, type PolicySource } from "./types"

type Tree = Record<string, unknown>
const isTree = (value: unknown): value is Tree => !!value && typeof value === "object" && !Array.isArray(value)

const flat = (tree: Tree, prefix = ""): Tree =>
  Object.assign(
    {},
    ...Object.entries(tree).map(([name, value]) =>
      isTree(value) ? flat(value, `${prefix}${name}.`) : { [prefix + name]: value }
    )
  )

const nest = (rules: Tree): Tree => {
  const out: Tree = {}
  for (const [path, value] of Object.entries(rules)) {
    const [group, name] = path.split(".")
    if (name) out[group] = { ...(out[group] as Tree), [name]: value }
    else out[group] = value
  }
  return out
}

const STANDARD = flat(profiles.standard)
/** Nestas, ligar fecha. */
const PROHIBITIONS = ["noWebhooks", "blueprints.unfixed", "blueprints.unverified"]
/** Nestas, zero é sem prazo. */
const ZERO_IS_NEVER = ["apiTokens.loginDays", "login.idleSeconds"]
/** Do mais aberto ao mais fechado. */
const SCALES = [
  ["off", "tasks", "all"],
  ["never", "critical", "high", "medium"],
  ["optional", "admins", "everyone"],
]

/** Quanto a regra deixa passar, para comparar dois valores dela. */
function openness(rule: string, value: unknown): number {
  if (typeof value === "boolean") return Number(value !== PROHIBITIONS.includes(rule))
  if (typeof value === "number") return ZERO_IS_NEVER.includes(rule) && value === 0 ? Infinity : value
  const scale = SCALES.find((s) => s.includes(String(value)))
  return scale ? -scale.indexOf(String(value)) : 0
}

/** No control plane, quem decide é `DirectionOf`; aqui, uma versão curta dele. */
function direction(rule: string, from: unknown, to: unknown): PolicyChange["direction"] {
  if (profiles.sideless.includes(rule)) return "changed"
  if (Array.isArray(from) && Array.isArray(to)) return from.every((v) => to.includes(v)) ? "tightened" : "loosened"
  return openness(rule, to) > openness(rule, from) ? "loosened" : "tightened"
}

function read(source: PolicySource): Tree {
  if ("profile" in source) return flat(profiles[source.profile])
  let doc: unknown
  try {
    doc = JSON.parse(source.file)
  } catch {
    throw new ApiError(422, "validation_failed", "entrada inválida: arquivo: não é um JSON válido")
  }
  if (!isTree(doc) || doc.format !== "remote-agents/policy" || !isTree(doc.rules)) {
    throw new ApiError(
      422,
      "validation_failed",
      "entrada inválida: format: este arquivo não é uma política da plataforma"
    )
  }
  const rules = flat(doc.rules)
  const unknown = Object.keys(rules).find((rule) => !(rule in STANDARD))
  if (unknown) throw new ApiError(422, "validation_failed", `entrada inválida: rules.${unknown}: regra desconhecida`)
  return rules
}

/** A política por arquivo da demonstração. load e save são as regras guardadas, com as que ninguém escolheu ausentes. */
export function demoPolicyFile(
  load: () => Promise<Tree>,
  save: (rules: Tree) => Promise<void>
): Pick<PlatformApi, "exportPolicy" | "comparePolicy" | "applyPolicy"> {
  const now = async () => ({ ...STANDARD, ...flat(await load()) })
  const compare = async (source: PolicySource): Promise<PolicyComparison> => {
    const [before, file] = [await now(), read(source)]
    const stricter: PolicyComparison["stricter"] = []
    // Este perfil só fecha: a regra que já é mais fechada fica como está.
    if ("profile" in source && source.profile === "restricted") {
      for (const rule of Object.keys(file)) {
        if (direction(rule, before[rule], file[rule]) !== "loosened" || before[rule] === file[rule]) continue
        stricter.push({ rule, value: before[rule] })
        delete file[rule]
      }
    }
    const same = (rule: string) => JSON.stringify(file[rule]) === JSON.stringify(before[rule])
    const rules = Object.keys(STANDARD)
    const brought = rules.filter((rule) => rule in file)
    return {
      revision: JSON.stringify([before, file]),
      changes: brought
        .filter((rule) => !same(rule))
        .map((rule) => ({
          rule,
          from: before[rule],
          to: file[rule],
          direction: direction(rule, before[rule], file[rule]),
        })),
      kept: rules
        .filter((rule) => !(rule in file) && !stricter.some((s) => s.rule === rule))
        .map((rule) => ({ rule, value: before[rule] })),
      stricter,
      same: brought.filter(same).length,
      // Na demonstração, um blueprint está sem verificação em dia.
      blockedBlueprints: before["blueprints.unverified"] === false && file["blueprints.unverified"] === true ? 1 : 0,
      needsOwnFactor: false, // a pessoa da demonstração entra por SSO
    }
  }
  return {
    exportPolicy: async () => ({
      format: "remote-agents/policy",
      version: 1,
      scope: "organization",
      rules: nest(Object.fromEntries(Object.entries(await now()).filter(([rule]) => rule in STANDARD))),
    }),
    comparePolicy: compare,
    async applyPolicy(source, revision) {
      const out = await compare(source)
      if (out.revision !== revision) {
        throw new ApiError(
          409,
          "conflict",
          "as regras mudaram desde que você as abriu; confira como estão e mude de novo"
        )
      }
      await save(nest({ ...flat(await load()), ...Object.fromEntries(out.changes.map((c) => [c.rule, c.to])) }))
      return out
    },
  }
}
