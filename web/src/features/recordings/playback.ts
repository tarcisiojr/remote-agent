import { eventsUntil, timeline, type Cast } from "@/lib/cast"

/** O que o reprodutor usa do xterm. */
export interface Screen {
  reset(): void
  resize(cols: number, rows: number): void
  write(data: string, done: () => void): void
}

export interface PlaybackState {
  playing: boolean
  /** Segundos tocados e o total, com o tempo parado já descontado. */
  position: number
  duration: number
  /** Há tela por desenhar: um salto longo leva um instante. */
  seeking: boolean
}

/** Quanto se escreve de uma vez: o xterm recusa o que passa muito do que ele já desenhou. */
const BATCH = 512 * 1024

/** Toca uma gravação numa tela. O relógio vem de fora: `tick` recebe a hora, em milissegundos. */
export class Playback {
  speed = 1
  private playing = false
  private position = 0
  private shown = 0
  private times: number[]
  private skipIdle = true
  private before: number | undefined
  private drawing = false
  private closed = false

  private readonly cast: Cast
  private readonly screen: Screen
  private readonly onChange: (state: PlaybackState) => void

  constructor(cast: Cast, screen: Screen, onChange: (state: PlaybackState) => void) {
    this.cast = cast
    this.screen = screen
    this.onChange = onChange
    this.times = timeline(cast.events, true)
    screen.resize(cast.cols, cast.rows)
    void this.draw()
  }

  get duration() {
    return this.times.at(-1) ?? 0
  }

  play() {
    if (this.position >= this.duration) {
      this.position = 0
    }
    this.playing = true
    this.before = undefined
    void this.draw()
  }

  pause() {
    this.playing = false
    this.report()
  }

  seek(position: number) {
    this.position = Math.min(this.duration, Math.max(0, position))
    this.before = undefined
    void this.draw()
  }

  /** Pula, ou não, o tempo em que nada acontece, sem sair do ponto em que está. */
  setSkipIdle(on: boolean) {
    if (on === this.skipIdle) return
    const at = eventsUntil(this.times, this.position) - 1
    this.skipIdle = on
    this.times = timeline(this.cast.events, on)
    this.position = this.times[at] ?? 0
    this.report()
  }

  tick(now: number) {
    if (!this.playing) return
    // Enquanto um salto é desenhado, o tempo não anda.
    if (this.before !== undefined && !this.drawing) {
      this.position = Math.min(this.duration, this.position + ((now - this.before) / 1000) * this.speed)
    }
    this.before = now
    if (this.position >= this.duration) {
      this.playing = false
    }
    void this.draw()
  }

  close() {
    this.closed = true
    this.playing = false
  }

  /** Leva a tela até a posição. Voltar recomeça do início: a tela é a soma do que veio antes. */
  private async draw() {
    const already = this.drawing
    this.drawing = true
    this.report()
    if (already) return
    for (;;) {
      const target = eventsUntil(this.times, this.position)
      if (this.closed || target === this.shown) break
      if (target < this.shown) {
        this.screen.reset()
        this.screen.resize(this.cast.cols, this.cast.rows)
        this.shown = 0
      }
      await this.advance(target)
    }
    this.drawing = false
    if (!this.closed) this.report()
  }

  private async advance(target: number) {
    let text = ""
    while (this.shown < target && text.length < BATCH) {
      const event = this.cast.events[this.shown]
      if ("size" in event) {
        if (text) break // o que veio antes é do tamanho de antes
        this.screen.resize(event.size.cols, event.size.rows)
      } else {
        text += event.output
      }
      this.shown += 1
    }
    if (text) {
      await new Promise<void>((done) => this.screen.write(text, done))
    }
  }

  private report() {
    const { playing, position, duration, drawing } = this
    this.onChange({ playing, position, duration, seeking: drawing })
  }
}
