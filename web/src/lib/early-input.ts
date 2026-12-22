import { ENTER_DELAY_MS } from "./terminal-protocol"

/** Quanto a tecla mais antiga espera. Depois disso, um Enter poderia confirmar algo que a pessoa não viu. */
export const EARLY_INPUT_MAX_AGE_MS = 5000
/** Quantos caracteres cabem na espera. */
export const EARLY_INPUT_MAX_LENGTH = 64 * 1024

/** O que a pessoa digita antes de o terminal abrir. */
export interface EarlyInput {
  /** Guarda para enviar depois. Devolve false se já não guarda. */
  add(data: string): boolean
  /** O terminal abriu: envia na ordem e, daí em diante, repassa na hora. */
  release(): void
  /** Joga fora o que está guardado e não guarda mais nada. */
  discard(): void
}

const ALT_ENTER = "\x1b\r"

/**
 * Colagem com quebra de linha. Antes de o terminal abrir não dá para marcá-la
 * como colagem, e cada quebra chegaria ao agente como um Enter.
 */
function isMultilinePaste(data: string): boolean {
  return data.length > 1 && data !== ALT_ENTER && /[\r\n]/.test(data)
}

/**
 * Guarda as teclas até o terminal abrir. Passou do prazo ou do limite, joga
 * tudo fora e avisa por `onDiscard`: um comando pela metade é pior que nenhum.
 */
export function createEarlyInput(send: (data: string) => void, onDiscard: () => void): EarlyInput {
  let state: "holding" | "sending" | "live" | "discarded" = "holding"
  let queue: string[] = []
  let length = 0
  let since = 0
  let timer: ReturnType<typeof setTimeout> | undefined

  const discard = () => {
    clearTimeout(timer)
    queue = []
    state = "discarded"
  }
  const giveUp = () => {
    discard()
    onDiscard()
  }
  const sendQueue = () => {
    while (queue.length > 0) {
      const data = queue.shift()!
      send(data)
      // Junto do texto, o Enter seria lido como parte de uma colagem.
      if (queue.length > 0 && (data === "\r") !== (queue[0] === "\r")) {
        timer = setTimeout(sendQueue, ENTER_DELAY_MS)
        return
      }
    }
    state = "live"
  }

  return {
    add(data) {
      if (state === "live") {
        send(data)
        return true
      }
      if (state === "discarded") {
        return false
      }
      if (state === "holding") {
        length += data.length
        if (length > EARLY_INPUT_MAX_LENGTH || isMultilinePaste(data)) {
          giveUp()
          return false
        }
        if (queue.length === 0) {
          since = Date.now()
          timer = setTimeout(giveUp, EARLY_INPUT_MAX_AGE_MS)
        }
      }
      queue.push(data)
      return true
    },
    release() {
      if (state === "discarded") {
        state = "live"
        return
      }
      if (state !== "holding") {
        return
      }
      clearTimeout(timer)
      // Com o computador suspenso, o relógio anda e o temporizador não.
      if (queue.length > 0 && Date.now() - since > EARLY_INPUT_MAX_AGE_MS) {
        queue = []
      }
      state = "sending"
      sendQueue()
    },
    discard,
  }
}
