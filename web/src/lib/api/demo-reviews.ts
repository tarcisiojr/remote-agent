import type { CodeReview } from "./types"

/** Revisões de mentira de um repositório: uma publicada, uma em curso e uma que falhou. */
export function demoReviews(repoUrl: string, now: number): CodeReview[] {
  const base = repoUrl.replace(/\.git$/, "")
  const at = (minutes: number) => new Date(now - minutes * 60_000).toISOString()
  const change = (n: number) => `${base}/${base.includes("github") ? "pull" : "-/merge_requests"}/${n}`
  return [
    {
      id: "rev-demo3",
      number: 48,
      title: "Aceitar cupons no carrinho",
      url: change(48),
      state: "running",
      commit: "9f2c41d07b",
      comments: 0,
      updatedAt: at(2),
    },
    {
      id: "rev-demo2",
      number: 45,
      title: "Corrigir o cálculo do frete",
      url: change(45),
      state: "done",
      commit: "4be1a90c33",
      requestedBy: "ana",
      comments: 3,
      updatedAt: at(95),
    },
    {
      id: "rev-demo1",
      number: 41,
      title: "Migrar o catálogo para a versão nova da biblioteca de busca",
      url: change(41),
      state: "failed",
      detail: "a mudança passa do limite de 256 KB de diff. Divida-a em partes menores",
      commit: "77d0e5b1aa",
      comments: 0,
      updatedAt: at(60 * 26),
    },
  ]
}
