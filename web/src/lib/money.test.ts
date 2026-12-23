import { describe, expect, it } from "vitest"

import {
  budgetPercent,
  formatAmount,
  formatMoney,
  formatPrice,
  MAX_MONEY,
  moneyInput,
  monthName,
  parseMoney,
} from "./money"

const UNIT = 1_000_000

describe("dinheiro", () => {
  it("escreve com duas casas e a moeda no fim", () => {
    expect(formatMoney(1004.375 * UNIT, "BRL")).toBe("1.004,37 BRL")
    expect(formatMoney(0, "créditos")).toBe("0,00 créditos")
    expect(formatAmount(9_999)).toBe("menos de 0,01")
    expect(formatAmount(10_000)).toBe("0,01")
    // Quase atingido não aparece como atingido.
    expect(formatAmount(999.999 * UNIT)).toBe("999,99")
    expect(budgetPercent(999.999 * UNIT, 1000 * UNIT)).toBe(99)
  })

  it("dá o porcento exato, sem perder um ponto na conta", () => {
    for (let percent = 0; percent <= 200; percent++) {
      expect(budgetPercent(percent * UNIT, 100 * UNIT)).toBe(percent)
    }
    expect(budgetPercent(MAX_MONEY - 1, MAX_MONEY)).toBe(99)
  })

  it("um preço mostra o que vale menos de um centavo", () => {
    expect(formatPrice(25_000)).toBe("0,025")
    expect(formatPrice(0.1 * UNIT)).toBe("0,10")
  })

  it("lê o que se digita com vírgula, com ponto e com milhares", () => {
    for (const [text, value] of [
      ["1500", 1500],
      ["1.500", 1500],
      ["1.500,5", 1500.5],
      ["1.234.567,89", 1234567.89],
      ["0,025", 0.025],
      ["0.025", 0.025],
      ["12.5", 12.5],
      ["99,", 99],
      [" 1 500 ", 1500],
      ["0", 0],
      ["1000000000", 1e9],
    ] as const) {
      expect(parseMoney(text), text).toBe(Math.round(value * UNIT))
    }
    for (const text of ["", "abc", "-1", "1,2,3", "1.50,3", "0,1234567", "1000000000,01", "10000000000"]) {
      expect(parseMoney(text), text).toBeUndefined()
    }
    for (const value of [25_000, 1500 * UNIT, 1234.56 * UNIT, MAX_MONEY]) {
      expect(parseMoney(moneyInput(value))).toBe(value)
    }
  })

  it("dá nome ao mês em qualquer fuso", () => {
    expect(monthName("2026-12")).toBe("dezembro")
    expect(monthName("2027-01")).toBe("janeiro")
  })
})
