import type { PrintAudience } from "@/lib/api"

const AUDIENCE: Record<PrintAudience, (server: string) => string> = {
  project: () => "Vê a imagem quem tem acesso ao repositório.",
  internal: (server) => `Vê a imagem quem tem conta no ${server}, mesmo sem acesso ao repositório.`,
  link: () => "Vê a imagem qualquer pessoa que tiver o endereço dela, mesmo sem conta.",
  public: () => "O repositório é público: qualquer pessoa na internet vê a imagem.",
}

/** Quem vê uma imagem publicada no projeto, dito a quem vai publicá-la. */
export const audienceText = (audience: PrintAudience, server: string) => AUDIENCE[audience](server)

/** Diz se gente de fora do servidor consegue vê-la. */
export const isOpenAudience = (audience: PrintAudience) => audience === "public" || audience === "link"
