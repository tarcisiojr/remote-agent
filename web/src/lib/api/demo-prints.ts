import type { BrowserPrint, PrintTargets } from "./types"

/** Os prints de uma sandbox da demonstração: a tela de login, antes e depois do ajuste. */
export function demoPrints(sandboxId: string, now: number): BrowserPrint[] {
  const print = (id: string, minutes: number, title: string, width: number, height: number): BrowserPrint => ({
    id,
    sandboxId,
    session: "principal",
    url: "http://localhost:3000/login",
    title,
    mediaType: "image/svg+xml",
    width,
    height,
    createdAt: new Date(now - minutes * 60_000).toISOString(),
    posts: [],
  })
  return [
    print("prt-3", 6, "Entrar · Acme", 390, 844),
    print("prt-2", 9, "Entrar · Acme", 1280, 720),
    print("prt-1", 14, "Sessão expirada · Acme", 1280, 720),
  ]
}

const repoPath = (url: string) => new URL(url).pathname.slice(1).replace(/\.git$/, "")

/** Os MRs da tarefa da demonstração, num projeto que qualquer pessoa vê. */
export function demoPrintTargets(repoUrl: string): PrintTargets {
  if (repoUrl.includes("github.com")) {
    return {
      change: "PR",
      server: "GitHub",
      project: repoPath(repoUrl),
      targets: [],
      unavailable:
        "o GitHub não tem uma API documentada para enviar imagens a um PR. Baixe o print e anexe na página do PR",
    }
  }
  const project = repoPath(repoUrl)
  const target = (number: number, title: string, branch: string) => ({
    number,
    ref: `!${number}`,
    title,
    url: `https://gitlab.com/${project}/-/merge_requests/${number}`,
    branch,
  })
  return {
    change: "MR",
    server: "GitLab",
    project,
    audience: "public",
    account: "ana.lima",
    targets: [
      target(57, "Corrigir o login com senha expirada", "agent/issue-128"),
      target(42, "Atualizar o texto da tela de entrada", "agent/texto-da-entrada"),
    ],
  }
}

/** Desenha a página que o print mostraria. */
export function demoPrintUrl({ title = "", width, height }: BrowserPrint): string {
  const [x, y] = [width / 2 - 150, height > width ? 60 : height / 2 - 140]
  const expired = title.startsWith("Sessão expirada")
  const text = (dy: number, size: number, content: string, fill = "#1f2937", dx = 0) =>
    `<text x="${x + dx}" y="${y + dy}" font-family="sans-serif" font-size="${size}" fill="${fill}">${content}</text>`
  const field = (dy: number) =>
    `<rect x="${x}" y="${y + dy}" width="300" height="40" rx="6" fill="#ffffff" stroke="#cbd5e1"/>`
  const svg = [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">`,
    `<rect width="100%" height="100%" fill="#f1f5f9"/>`,
    text(0, 26, expired ? "Sua sessão expirou" : "Entrar"),
    text(40, 14, "E-mail"),
    field(50),
    text(120, 14, "Senha"),
    field(130),
    `<rect x="${x}" y="${y + 196}" width="300" height="42" rx="6" fill="#1d4ed8"/>`,
    text(223, 15, "Continuar", "#ffffff", 114),
    "</svg>",
  ]
  return `data:image/svg+xml,${encodeURIComponent(svg.join(""))}`
}
