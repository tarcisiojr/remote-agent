import { randomUUID } from "node:crypto"

import { docker, logsOf, sandboxResources } from "../support/docker.ts"
import { platform } from "../support/platform.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected } from "../support/ui.ts"

const PORT = 9464
const container = (service: string) => `${platform.run}-${service}-1`

/** O código de saída do curl, dentro do container e sem passar pelo proxy. */
async function curl(from: string, url: string): Promise<number> {
  const script = `curl -s --noproxy '*' -m 5 -o /dev/null '${url}'; echo $?`
  return Number(await docker("exec", from, "sh", "-c", script))
}

test("a sandbox não alcança as métricas do Relay nem do proxy de saída", async ({ app, person }) => {
  const sandbox = await person.createSandbox({ title: "Curiosa" })
  await expectConnected(app, "Curiosa")
  const inside = (await sandboxResources(sandbox.id)).containers[0]

  for (const [service, port] of [["relay", 8080], ["egress", 3128]] as const) {
    // Quem está na rede da plataforma coleta: a recusa seguinte não é porta desligada.
    const metrics = await docker("exec", container("scm"), "curl", "-sf", "--noproxy", "*", `http://${service}-metrics:${PORT}/metrics`)
    expect(metrics).toContain(`remote_agents_build_info{component="${service}"`)

    const networks = "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}"
    const ips = (await docker("inspect", "-f", networks, container(service))).trim().split(/\s+/)
    expect(ips).toHaveLength(2)
    expect(await curl(inside, `http://${service}:${port}/healthz`)).toBe(0)
    for (const host of [service, `${service}-metrics`, ...ips]) {
      // 6: nome desconhecido; 7: recusada ou sem rota; 28: sem resposta.
      expect([6, 7, 28], host).toContain(await curl(inside, `http://${host}:${PORT}/metrics`))
    }
  }
})

test("as métricas e os registros mostram o que a pessoa fez, sem dizer quem", async ({ app, person }) => {
  const sandbox = await person.createSandbox({ title: "Medida" })
  await expectConnected(app, "Medida")
  const id = randomUUID()
  const response = await person.api.http.post(`/api/v1/sandboxes/${sandbox.id}/sessions`, {
    headers: { "X-Request-Id": id },
    data: { name: "medida" },
  })
  expect(response.ok()).toBe(true)
  expect(response.headers()["x-request-id"]).toBe(id)

  // O mesmo número liga o pedido no control plane ao que ele causou no Relay.
  for (const service of ["controlplane", "relay"]) {
    const lines = (await logsOf(container(service))).split("\n").filter((line) => line.includes(id)).map((line) => JSON.parse(line) as Record<string, unknown>)
    expect(lines.map((line) => line.pedido), service).toContain(id)
  }

  const metrics = await docker("exec", container("scm"), "curl", "-sf", "--noproxy", "*", `http://controlplane-metrics:${PORT}/metrics`)
  expect(metrics).toMatch(/remote_agents_sandbox_operation_duration_seconds_count\{component="controlplane",operation="create"\} [1-9]/)
  expect(metrics).toContain('remote_agents_dependency_up{component="controlplane",dependency="database"} 1')
  expect(metrics).toContain('route="/api/v1/sandboxes/{id}/sessions"')
  expect(metrics).not.toContain(sandbox.id)
  expect(metrics).not.toContain("@")

  const ready = await person.api.fetch("GET", "/api/readyz")
  expect(await ready.json()).toEqual({ status: "ok", checks: { database: "ok", vault: "ok", relay: "ok" } })
})
