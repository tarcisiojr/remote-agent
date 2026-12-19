/**
 * Regras de anexos enviados para a sandbox (colar, arrastar ou escolher arquivo).
 */

const GENERIC_CLIPBOARD_NAMES = new Set(["image.png", "image.jpg", "image.jpeg", "image.gif", "image.webp", ""])

/**
 * Dá um nome útil ao anexo. Prints colados chegam como "image.png"; nesse caso
 * o nome vira "print-AAAAMMDD-HHMMSS.ext" para não sobrescrever nem confundir.
 */
export function attachmentName(file: Pick<File, "name" | "type">, now: Date): string {
  if (!GENERIC_CLIPBOARD_NAMES.has(file.name)) {
    return file.name
  }
  const ext = extensionFor(file)
  const pad = (n: number) => String(n).padStart(2, "0")
  const stamp =
    `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-` +
    `${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`
  return `print-${stamp}.${ext}`
}

function extensionFor(file: Pick<File, "name" | "type">): string {
  const fromName = /\.([a-z0-9]+)$/i.exec(file.name)?.[1]
  if (fromName) {
    return fromName.toLowerCase()
  }
  const fromType = /^image\/([a-z0-9+]+)$/i.exec(file.type)?.[1]
  return fromType ? fromType.replace("jpeg", "jpg").replace("svg+xml", "svg") : "bin"
}

/** Extrai os arquivos de um DataTransfer (colar ou soltar), ignorando texto. */
export function filesFrom(data: { files: FileList | null } | null): File[] {
  return data?.files ? Array.from(data.files) : []
}

/** Formata bytes em KB/MB para mensagens. */
export function formatBytes(bytes: number): string {
  if (bytes < 1024) {
    return `${bytes} B`
  }
  if (bytes < 1024 * 1024) {
    return `${Math.round(bytes / 1024)} KB`
  }
  return `${(bytes / (1024 * 1024)).toFixed(1).replace(".", ",")} MB`
}
