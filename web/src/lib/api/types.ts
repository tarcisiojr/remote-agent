/** Sessão (tmux) dentro de uma sandbox. */
export interface SessionInfo {
  name: string
  createdAt: string
  lastActivity: string
  /** Quantos terminais estão conectados à sessão agora. */
  attached: number
  /** Últimas linhas com conteúdo da tela da sessão. */
  preview: string[] | null
}

/** Estado do ciclo de vida de uma sandbox. */
export type SandboxState =
  | "provisioning"
  | "running"
  | "suspending"
  | "suspended"
  | "resuming"
  | "deleting"
  | "failed"

/** Sandbox como o control plane a descreve: registro + estado ao vivo. */
export interface SandboxInfo {
  id: string
  version?: string
  sessions: SessionInfo[] | null
  state?: SandboxState
  blueprint?: string
  repoUrl?: string
  branch?: string
  connected?: boolean
  ownerName?: string
  lastError?: string
}

/** Modelo de ambiente para criar sandboxes. */
export interface Blueprint {
  id: string
  name: string
  description: string
  sessionInit: string
  memoryMb: number
  source: "builtin" | "snapshot"
}

/** Usuário autenticado. */
export interface Me {
  id: string
  email: string
  name: string
  role: "admin" | "dev"
}

/** Pedido de criação de sandbox. */
export interface CreateSandboxRequest {
  blueprint: string
  repoUrl?: string
  branch?: string
}

/** Resultado do envio de um anexo: caminho do arquivo dentro da sandbox. */
export interface UploadResult {
  path: string
}

/** Contrato de dados da plataforma usado pela interface. */
export interface PlatformApi {
  me(): Promise<Me>
  logout(): Promise<{ logoutUrl: string }>
  listBlueprints(): Promise<Blueprint[]>
  listSandboxes(): Promise<SandboxInfo[]>
  createSandbox(req: CreateSandboxRequest): Promise<SandboxInfo>
  suspendSandbox(id: string): Promise<SandboxInfo>
  resumeSandbox(id: string): Promise<SandboxInfo>
  deleteSandbox(id: string): Promise<void>
  createSession(sandboxId: string, name?: string): Promise<{ name: string }>
  killSession(sandboxId: string, name: string): Promise<void>
  uploadAttachment(sandboxId: string, file: File): Promise<UploadResult>
}

/** Erro devolvido pela API, com código estável para a interface decidir o que mostrar. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = "ApiError"
    this.status = status
    this.code = code
  }
}

/** Indica se o erro significa "precisa fazer login". */
export function isUnauthenticated(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401
}
