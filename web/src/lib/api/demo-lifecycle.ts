import type {
  Lifecycle,
  LimitedTime,
  Limits,
  LimitsEffect,
  LimitsUsage,
  Policy,
  SandboxState,
  TeamPolicy,
} from "./types"
import { effectiveRules } from "../security"

const DAY = 86_400

/** Os da instalação, como numa plataforma recém-instalada. */
export const DEMO_DEFAULT_LIMITS: Limits = {
  idleSuspend: 4 * 3600,
  doneSuspend: 5 * 60,
  doneKeep: 7 * DAY,
  keepSuspended: 0,
  keepOnMax: 8 * 3600,
  sandboxesPerUser: 5,
  runningPerUser: 0,
  pinnedPerUser: 3,
  sizes: [],
  notesPerHour: 30,
  eventsPerHour: 10,
  agentTokenTTL: 3600,
  printKeep: 7 * DAY,
}

/** Os que a administração da demonstração já ajustou. */
export const DEMO_LIMITS: Limits = {
  ...DEMO_DEFAULT_LIMITS,
  keepSuspended: 30 * DAY,
  runningPerUser: 3,
  sizes: [
    { name: "Pequeno", cpus: 1, memoryMb: 2048 },
    { name: "Médio", cpus: 2, memoryMb: 4096 },
    { name: "Grande", cpus: 4, memoryMb: 8192 },
  ],
}

/** O que a simulação guarda da vida de uma sandbox. */
export interface DemoKeeping {
  state: SandboxState
  size?: string
  pinned?: boolean
  /** Quando foi suspensa. */
  suspendedAt?: number
  keepOnUntil?: number
  /** Há trabalho que não foi enviado ao repositório. */
  unsent?: boolean
  teamId?: string
  owner?: { id: string }
  sessions: { lastActivity: string }[]
}

/** O que vale num time: ele encurta os tempos e reduz os tamanhos. */
export function demoPolicy(limits: Limits, organization: Partial<TeamPolicy> = {}, own?: Partial<TeamPolicy>): Policy {
  const team = own?.limits ?? {}
  const of = <T>(value: T) => ({ value, origin: "organization" as const })
  const time = (key: LimitedTime) => {
    const [org, own] = [limits[key], team[key]]
    const tighter = own !== undefined && (key === "keepOnMax" ? own < org : own !== 0 && (org === 0 || own < org))
    return tighter ? { value: own, origin: "team" as const } : of(org)
  }
  const sizes = limits.sizes.filter((s) => team.sizes?.includes(s.name))
  return {
    idleSuspend: time("idleSuspend"),
    doneSuspend: time("doneSuspend"),
    doneKeep: time("doneKeep"),
    keepSuspended: time("keepSuspended"),
    keepOnMax: time("keepOnMax"),
    agentTokenTTL: time("agentTokenTTL"),
    printKeep: time("printKeep"),
    sandboxesPerUser: of(limits.sandboxesPerUser),
    runningPerUser: of(limits.runningPerUser),
    pinnedPerUser: of(limits.pinnedPerUser),
    sizes: sizes.length > 0 ? { value: sizes, origin: "team" } : of(limits.sizes),
    ...effectiveRules(organization, own),
  }
}

const iso = (ms: number) => new Date(ms).toISOString()

/** O próximo passo automático de uma sandbox. */
export function demoLifecycle(sbx: DemoKeeping, policy: Policy, now: number): Lifecycle {
  if (sbx.state === "suspended") {
    if (sbx.pinned) {
      return { hold: "pinned" }
    }
    const keep = policy.keepSuspended
    if (keep.value === 0) {
      return {}
    }
    if (sbx.unsent) {
      return { hold: "unsent", origin: keep.origin }
    }
    const due = (sbx.suspendedAt ?? now) + keep.value * 1000
    const soonest = now + 7 * DAY * 1000
    return { deleteAt: iso(Math.max(due, soonest)), deleteNoticed: due <= soonest, origin: keep.origin }
  }
  const idle = policy.idleSuspend
  if (sbx.state !== "running" || idle.value === 0) {
    return {}
  }
  const last = Math.max(now - 60_000, ...sbx.sessions.map((s) => Date.parse(s.lastActivity)))
  const due = last + idle.value * 1000
  return sbx.keepOnUntil && sbx.keepOnUntil > due
    ? { suspendAt: iso(sbx.keepOnUntil), awake: "kept", origin: idle.origin }
    : { suspendAt: iso(due), origin: idle.origin }
}

/** Ocupa uma vaga entre as ligadas; a que está suspendendo já a cedeu. */
export const demoIsOn = (s: DemoKeeping) => ["provisioning", "running", "resuming"].includes(s.state)

const count = <T>(list: T[], when: (item: T) => boolean) => list.filter(when).length

export function demoUsage(list: DemoKeeping[], policyOf: (s: DemoKeeping) => Policy, now: number): LimitsUsage {
  const next = list.map((s) => demoLifecycle(s, policyOf(s), now))
  return {
    running: count(list, demoIsOn),
    suspended: count(list, (s) => s.state === "suspended"),
    scheduled: count(next, (l) => !!l.deleteNoticed),
    held: count(next, (l) => l.hold === "unsent"),
  }
}

/** O que salvar `next` faria com as sandboxes de hoje. */
export function demoEffect(list: DemoKeeping[], current: Limits, next: Limits, now: number): LimitsEffect {
  const due = (s: DemoKeeping) =>
    s.state === "suspended" &&
    !s.pinned &&
    next.keepSuspended > 0 &&
    (s.suspendedAt ?? now) + next.keepSuspended * 1000 <= now + 7 * DAY * 1000
  const resources = (l: Limits, s: DemoKeeping) => JSON.stringify(l.sizes.find((size) => size.name === s.size))
  const on = new Map<string | undefined, number>()
  for (const s of list.filter(demoIsOn)) {
    on.set(s.owner?.id, (on.get(s.owner?.id) ?? 0) + 1)
  }
  return {
    suspended: 0,
    deleted: count(list, (s) => due(s) && !s.unsent),
    silent: 0,
    held: count(list, (s) => due(s) && !!s.unsent),
    overRunning: next.runningPerUser ? count([...on.values()], (n) => n > next.runningPerUser) : 0,
    resized: count(list, (s) => resources(current, s) !== resources(next, s)),
  }
}
