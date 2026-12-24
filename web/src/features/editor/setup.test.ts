import { expect, it } from "vitest"

import { accessText, installCommand, likelyDownload, systemName } from "./setup"

const downloads = ["darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"].map((s) => ({
  name: `ra-editor-${s}`,
  sha256: "ab".repeat(32),
}))

it("só deixa o programa rodar depois de conferir a soma", () => {
  const mac = installCommand(downloads[1], "https://agentes.example.com")
  expect(mac).toMatch(/curl .*\/downloads\/ra-editor-darwin-arm64 && [^]*shasum -a 256 -c && [^]*chmod \+x/)
  // Numa atualização, o arquivo errado não toma o lugar do que já rodava.
  expect(mac).not.toMatch(/curl -fsSo \S*ra-editor /)
  expect(mac.trimEnd()).toMatch(/chmod \+x \S*\.new && \\\n {2}mv -f \S*ra-editor\.new \S*ra-editor$/)
  expect(mac).toContain("ab".repeat(32))
  expect(installCommand(downloads[2], "https://agentes.example.com")).toContain("| sha256sum -c &&")
})

it("sugere o arquivo do sistema de quem abre a página", () => {
  expect(likelyDownload(downloads, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")).toBe("ra-editor-darwin-arm64")
  expect(likelyDownload(downloads, "Mozilla/5.0 (X11; Linux x86_64)")).toBe("ra-editor-linux-amd64")
  expect(likelyDownload(downloads, "Mozilla/5.0 (X11; Linux aarch64)")).toBe("ra-editor-linux-arm64")
  expect(likelyDownload([], "Linux")).toBe("")
  expect([systemName("darwin/arm64"), systemName("plan9/386"), systemName()]).toEqual([
    "macOS, Apple Silicon",
    "Outro sistema",
    "Outro sistema",
  ])
})

it("diz se a máquina está conectada e até quando", () => {
  const now = new Date("2026-12-20T12:00:00Z")
  const access = { id: "e", startedAt: "", expiresAt: "2026-12-20T14:00:00Z", connections: 0 }
  expect(accessText({ ...access, connections: 2 }, now)).toBe("Conectado agora. Acaba em 2 horas.")
  expect(accessText(access, now)).toBe("Ainda não se conectou. Acaba em 2 horas.")
  expect(accessText({ ...access, lastUsedAt: "2026-12-20T11:50:00Z" }, now)).toMatch(/^Sem conexão, usado .*10 min/)
})
