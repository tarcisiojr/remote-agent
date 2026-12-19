/** Sessão (tmux) dentro de uma sandbox, como o Relay a descreve. */
export interface SessionInfo {
  name: string
  createdAt: string
  lastActivity: string
  /** Quantos terminais estão conectados à sessão agora. */
  attached: number
  /** Últimas linhas não vazias da tela da sessão. */
  preview: string[] | null
}

/** Sandbox com agentd conectado ao Relay. */
export interface SandboxInfo {
  id: string
  version: string
  connectedAt: string
  sessions: SessionInfo[] | null
}

/** Resultado do envio de um anexo: caminho do arquivo dentro da sandbox. */
export interface UploadResult {
  path: string
}

/** Contrato de dados da plataforma usado pela interface. */
export interface PlatformApi {
  listSandboxes(): Promise<SandboxInfo[]>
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
