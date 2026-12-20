/** Quanto o dedo anda antes de o gesto deixar de ser um toque. */
const SLOP_PX = 6
/** Quanto da velocidade sobra a cada milissegundo depois de soltar. */
const FRICTION = 0.996
const MIN_SPEED = 0.05
const MAX_SPEED = 3
/** Dedo parado por mais tempo que isto antes de soltar não dá embalo. */
const HOLD_MS = 80

export interface TouchScrollTarget {
  /** Altura de uma linha, em pixels. */
  rowHeight(): number
  /** Rola uma quantidade de linhas (negativa = para o começo), a partir do ponto tocado. */
  scroll(lines: number, at: { x: number; y: number }): void
}

/**
 * Rola o terminal arrastando o dedo, com embalo ao soltar. O xterm só entende a
 * roda do mouse, e sem isto o navegador trataria o gesto como "puxar para
 * recarregar". Devolve a função que desliga tudo.
 */
export function attachTouchScroll(element: HTMLElement, target: TouchScrollTarget): () => void {
  let last: { x: number; y: number; time: number } | null = null
  let start = { x: 0, y: 0 }
  let dragging = false
  let pending = 0 // pixels que ainda não completaram uma linha
  let speed = 0 // pixels por milissegundo
  let frame = 0

  const move = (pixels: number) => {
    const height = target.rowHeight()
    if (height <= 0) {
      return
    }
    pending += pixels
    const lines = Math.trunc(pending / height)
    if (lines !== 0) {
      pending -= lines * height
      target.scroll(lines, start)
    }
  }

  const stop = () => {
    cancelAnimationFrame(frame)
    last = null
    dragging = false
    pending = 0
    speed = 0
  }

  const onStart = (e: TouchEvent) => {
    stop()
    if (e.touches.length === 1) {
      const { clientX: x, clientY: y } = e.touches[0]
      start = { x, y }
      last = { x, y, time: e.timeStamp }
    }
  }

  const onMove = (e: TouchEvent) => {
    if (!last || e.touches.length !== 1) {
      last = null // dois dedos: é o zoom do navegador
      return
    }
    e.preventDefault()
    const { clientX: x, clientY: y } = e.touches[0]
    if (!dragging && Math.abs(y - start.y) < SLOP_PX) {
      return
    }
    dragging = true
    const pixels = last.y - y
    const elapsed = Math.max(1, e.timeStamp - last.time)
    speed = 0.6 * (pixels / elapsed) + 0.4 * speed
    last = { x, y, time: e.timeStamp }
    move(pixels)
  }

  const onEnd = (e: TouchEvent) => {
    if (!last || !dragging || e.timeStamp - last.time > HOLD_MS) {
      stop()
      return
    }
    last = null
    dragging = false
    speed = Math.max(-MAX_SPEED, Math.min(MAX_SPEED, speed))
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      return
    }
    let previous = performance.now()
    const glide = (now: number) => {
      const elapsed = Math.max(0, now - previous)
      previous = now
      move(speed * elapsed)
      speed *= FRICTION ** elapsed
      if (Math.abs(speed) > MIN_SPEED) {
        frame = requestAnimationFrame(glide)
      }
    }
    frame = requestAnimationFrame(glide)
  }

  element.addEventListener("touchstart", onStart, { passive: true })
  // Só um ouvinte não passivo consegue impedir o "puxar para recarregar".
  element.addEventListener("touchmove", onMove, { passive: false })
  element.addEventListener("touchend", onEnd)
  element.addEventListener("touchcancel", stop)
  return () => {
    stop()
    element.removeEventListener("touchstart", onStart)
    element.removeEventListener("touchmove", onMove)
    element.removeEventListener("touchend", onEnd)
    element.removeEventListener("touchcancel", stop)
  }
}
