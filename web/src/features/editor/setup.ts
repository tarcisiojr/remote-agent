import type { EditorAccess, EditorDownload } from "@/lib/api"
import { formatUntil } from "@/lib/duration"
import { formatRelative } from "@/lib/session-status"

const SYSTEMS: Record<string, string> = {
  "darwin-arm64": "macOS, Apple Silicon",
  "darwin-amd64": "macOS, Intel",
  "linux-amd64": "Linux, x86-64",
  "linux-arm64": "Linux, ARM64",
}

export const WORKSPACE = "/home/dev/workspace"
const PROGRAM = "~/.local/bin/ra-editor"

/** O nome do sistema, do arquivo ("ra-editor-darwin-arm64") ou do programa ("darwin/arm64"). */
export function systemName(name = ""): string {
  const system = name.replace("ra-editor-", "").replace("/", "-")
  return SYSTEMS[system] ?? "Outro sistema"
}

/** O arquivo mais provável para este navegador. Ele não diz qual é o processador do Mac. */
export function likelyDownload(downloads: EditorDownload[], agent: string): string {
  const system = /Mac/.test(agent) ? "darwin-arm64" : /aarch64|arm64/i.test(agent) ? "linux-arm64" : "linux-amd64"
  return (downloads.find((d) => d.name.endsWith(system)) ?? downloads[0])?.name ?? ""
}

/**
 * Baixa com outro nome, confere a soma e só então deixa rodar, no lugar do anterior: numa
 * atualização, o arquivo errado não toma o lugar do que já rodava. O curl não marca o arquivo
 * para o macOS o barrar.
 */
export function installCommand({ name, sha256 }: EditorDownload, origin: string): string {
  const check = name.includes("darwin") ? "shasum -a 256 -c" : "sha256sum -c"
  return [
    "mkdir -p ~/.local/bin",
    `curl -fsSo ${PROGRAM}.new ${origin}/downloads/${name}`,
    `echo "${sha256}  $HOME/.local/bin/ra-editor.new" | ${check}`,
    `chmod +x ${PROGRAM}.new`,
    `mv -f ${PROGRAM}.new ${PROGRAM}`,
  ].join(" && \\\n  ")
}

export const connectCommand = (origin: string) => `${PROGRAM} connect ${origin}`

/** Como abrir a sandbox em cada editor, depois de ligada. */
export function editorCommands(sandboxId: string) {
  const host = `ra-${sandboxId}`
  return [
    { name: "VS Code", command: `code --remote ssh-remote+${host} ${WORKSPACE}` },
    { name: "Zed", command: `zed ssh://${host}${WORKSPACE}` },
    { name: "Terminal", command: `ssh ${host}` },
  ]
}

/** O que um acesso está fazendo, e até quando vale. */
export function accessText({ connections, lastUsedAt, expiresAt }: EditorAccess, now: Date): string {
  const use =
    connections > 0
      ? "Conectado agora"
      : lastUsedAt
        ? `Sem conexão, usado ${formatRelative(new Date(lastUsedAt), now)}`
        : "Ainda não se conectou"
  return `${use}. Acaba ${formatUntil(new Date(expiresAt), now)}.`
}
