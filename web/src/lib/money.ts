// Os valores chegam em milionésimos da moeda, que é texto livre: BRL, créditos.
const UNIT = 1_000_000
const CENT = UNIT / 100
/** O maior preço e o maior orçamento: um bilhão. */
export const MAX_MONEY = 1_000_000_000 * UNIT

const AMOUNT = new Intl.NumberFormat("pt-BR", { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const EXACT = new Intl.NumberFormat("pt-BR", { minimumFractionDigits: 2, maximumFractionDigits: 6 })
const TYPED = new Intl.NumberFormat("pt-BR", { maximumFractionDigits: 6, useGrouping: false })

/** O valor sem a moeda, com duas casas; os centavos incompletos ficam de fora, para nada parecer atingido antes da hora. */
export function formatAmount(value: number): string {
  return value > 0 && value < CENT ? "menos de 0,01" : AMOUNT.format(Math.floor(value / CENT) / 100)
}

/** "1.004,37 BRL". */
export const formatMoney = (value: number, currency: string) => `${formatAmount(value)} ${currency}`

/** Um preço, que pode valer menos de um centavo: "0,025". */
export const formatPrice = (value: number) => EXACT.format(value / UNIT)

/** O valor como se digita, sem separar os milhares. */
export const moneyInput = (value: number) => TYPED.format(value / UNIT)

/**
 * O que a pessoa digitou, em milionésimos; undefined se não é um valor de zero a um
 * bilhão com até seis casas. O ponto separa milhares, como em 1.500, mas vale como
 * vírgula onde não poderia separá-los, como em 0.025 e 12.5.
 */
export function parseMoney(text: string): number | undefined {
  let typed = text.replace(/\s/g, "")
  if (/^[1-9]\d{0,2}(\.\d{3})+(,\d*)?$/.test(typed)) {
    typed = typed.replaceAll(".", "")
  }
  const match = /^(\d{1,10})(?:[.,](\d{0,6}))?$/.exec(typed)
  if (!match) {
    return undefined
  }
  const value = Number(match[1]) * UNIT + Number((match[2] ?? "").padEnd(6, "0"))
  return value <= MAX_MONEY ? value : undefined
}

/** Quanto do orçamento já foi, em porcento inteiro: só chega a 100 quando o gasto chega. */
export const budgetPercent = (spent: number, amount: number) => Math.floor((spent * 100) / amount)

const MONTH = new Intl.DateTimeFormat("pt-BR", { month: "long", timeZone: "UTC" })

/** "dezembro", de "2026-12". */
export const monthName = (month: string) => MONTH.format(new Date(`${month}-01T00:00:00Z`))

/** "1º de janeiro", o dia em que a verba de "2026-12" volta. */
export const budgetReturns = (month: string) =>
  `1º de ${MONTH.format(new Date(Date.UTC(Number(month.slice(0, 4)), Number(month.slice(5, 7)), 1)))}`
