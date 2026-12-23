import { createHmac } from "node:crypto"

import type { Api } from "./api.ts"

const STEP = 30_000
const ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

function keyOf(secret: string): Buffer {
  const bits = [...secret].map((c) => ALPHABET.indexOf(c).toString(2).padStart(5, "0")).join("")
  return Buffer.from((bits.match(/.{8}/g) ?? []).map((byte) => parseInt(byte, 2)))
}

/**
 * O aplicativo de códigos da pessoa. A plataforma não aceita o mesmo passo duas vezes, e
 * aceita um de diferença: `next` é o código seguinte, para usar logo depois de outro.
 */
export function codeOf(secret: string, when: "now" | "next" = "now"): string {
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / STEP) + (when === "next" ? 1 : 0)))
  const sum = createHmac("sha1", keyOf(secret)).update(counter).digest()
  const at = sum[19] & 15
  return String((sum.readUInt32BE(at) & 0x7fffffff) % 1_000_000).padStart(6, "0")
}

/** Liga o segundo fator pela API. O login que o ligou continua, e os outros da pessoa caem. */
export async function turnOnFactor(api: Api, password: string) {
  const path = "/api/v1/me/second-factor"
  const { secret } = await api.send<{ secret: string }>("POST", path, { password, code: "" })
  const { recoveryCodes } = await api.send<{ recoveryCodes: string[] }>("POST", `${path}/confirm`, {
    code: codeOf(secret),
    revokeTokens: false,
  })
  return {
    secret,
    recoveryCodes,
    /** Desliga com um código de recuperação, que não depende do relógio. */
    turnOff: () => api.send("POST", `${path}/disable`, { password, code: recoveryCodes[0] }),
  }
}
