import { render, screen } from "@testing-library/react"
import { expect, it, vi } from "vitest"

import { QRCode } from "./qr-code"
import { RecoveryCodes } from "./recovery-codes"

const leaving = () => {
  const e = new Event("beforeunload", { cancelable: true })
  window.dispatchEvent(e)
  return e.defaultPrevented
}

it("pergunta antes de a página fechar com os códigos na tela, e só enquanto estão", () => {
  expect(leaving()).toBe(false)
  const view = render(<RecoveryCodes codes={["aaaa-1111"]} done="Já guardei" onDone={vi.fn()} />)
  expect(leaving()).toBe(true)
  view.unmount()
  expect(leaving()).toBe(false)
})

it("leva o foco ao título uma vez, e não o tira de onde a pessoa está", () => {
  const view = render(<RecoveryCodes codes={["aaaa-1111"]} done="Já guardei" onDone={vi.fn()} />)
  expect(screen.getByRole("heading")).toHaveFocus()
  screen.getByRole("button", { name: "Copiar" }).focus()
  view.rerender(<RecoveryCodes codes={["aaaa-1111"]} done="Já guardei" onDone={vi.fn()} />)
  expect(screen.getByRole("button", { name: "Copiar" })).toHaveFocus()
})

it("um QR code denso cresce, para a câmera separar os quadradinhos", () => {
  const width = (value: string) => {
    const view = render(<QRCode value={value} label="QR" />)
    const svg = view.getByRole("img")
    const modules = Number(svg.getAttribute("viewBox")!.split(" ")[2])
    view.unmount()
    return { modules, px: parseFloat(svg.style.width), className: svg.getAttribute("class") }
  }
  const small = width("curto")
  expect(small.px).toBe(192)
  const dense = width(`otpauth://totp/${"organização muito comprida ".repeat(4)}?secret=${"A".repeat(32)}`)
  expect(dense.modules).toBeGreaterThan(48)
  expect(dense.px / dense.modules).toBeGreaterThanOrEqual(4)
  expect(dense.className).toContain("max-w-full")
})
