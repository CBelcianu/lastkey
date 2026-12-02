import * as P from './protocol'

export type Phase =
  | 'menu'
  | 'practice'
  | 'joining'
  | 'lobby'
  | 'countdown'
  | 'running'
  | 'intermission'
  | 'over'

export interface Player {
  id: number
  name: string
  alive: boolean
  progress: number
  wpm: number
}

export interface RoundRow {
  id: number
  progress: number
  wpm: number
  eliminated: boolean
}

const NO_HOST = 255
const FLUSH_MS = 50 // how often typed keys are sent
const PING_MS = 2000

/** Client-side match state. The server is authoritative for scores; the
 *  client only renders your own input immediately for responsiveness. */
export class Game {
  phase = $state<Phase>('menu')
  error = $state('')
  you = $state(-1)
  host = $state(NO_HOST)
  code = $state('')
  maxPlayers = $state(16)
  players = $state<Player[]>([])
  round = $state(0)
  text = $state('')
  input = $state('')
  startAt = $state(0) // performance.now() timestamps
  endAt = $state(0)
  now = $state(performance.now())
  lastRound = $state<RoundRow[]>([])
  placements = $state<number[]>([])
  placementNames = $state<string[]>([]) // snapshot: players may leave after the game
  rtt = $state<number | null>(null)
  disqualified = $state('') // reason, if the server disqualified you this game

  me = $derived(this.players.find((p) => p.id === this.you))
  isHost = $derived(this.host === this.you)
  isQuick = $derived(this.host === NO_HOST)

  private ws: WebSocket | null = null
  private lastJoin: [number, string, string] = [P.Mode.Quick, '', '']
  private keys: number[] = []
  private lastKeyAt = 0
  private timers: number[] = []

  join(mode: number, name: string, code = '') {
    this.lastJoin = [mode, name, code]
    this.error = ''
    this.phase = 'joining'
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.send(P.encodeJoin(mode, name, code))
      return
    }
    this.connect()
  }

  playAgain() {
    const name = this.lastJoin[1]
    if (this.isQuick) {
      this.join(P.Mode.Quick, name)
    } else if (this.ws?.readyState === WebSocket.OPEN) {
      // The server already put this private room back in its lobby.
      this.phase = 'lobby'
    } else {
      this.join(P.Mode.Join, name, this.code)
    }
  }

  practice() {
    this.error = ''
    this.phase = 'practice'
  }

  start() {
    this.send(P.encodeStart())
  }

  leave() {
    this.ws?.close()
    this.ws = null
    this.phase = 'menu'
  }

  // --- typing ---

  get canType() {
    return this.phase === 'running' && !!this.me?.alive && this.input.length < this.text.length
  }

  typeChar(ch: string) {
    if (!this.canType) return
    this.input += ch
    this.queueKey(ch.charCodeAt(0))
  }

  backspace() {
    if (this.phase !== 'running' || !this.me?.alive || this.input.length === 0) return
    this.input = this.input.slice(0, -1)
    this.queueKey(P.BACKSPACE)
  }

  private queueKey(code: number) {
    // Gaps between rounded timestamps add up exactly to the real elapsed time.
    // Rounding each gap instead would drift, and the server checks that
    // claimed time never runs ahead of real time.
    const t = Math.round(performance.now())
    this.keys.push(this.lastKeyAt ? t - this.lastKeyAt : 0, code)
    this.lastKeyAt = t
    if (this.keys.length / 2 >= P.MAX_KEYS_PER_BATCH) this.flushKeys()
  }

  private flushKeys() {
    if (this.keys.length === 0) return
    this.send(P.encodeKeys(this.keys))
    this.keys = []
  }

  // --- connection ---

  private connect() {
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/ws`)
    ws.binaryType = 'arraybuffer'
    this.ws = ws
    ws.onopen = () => {
      const [mode, name, code] = this.lastJoin
      this.send(P.encodeJoin(mode, name, code))
      this.startTimers()
    }
    ws.onmessage = (e) => this.onMessage(e.data as ArrayBuffer)
    ws.onclose = () => {
      if (this.ws !== ws) return
      this.stopTimers()
      this.ws = null
      if (this.phase !== 'menu' && this.phase !== 'over') {
        this.error = 'Disconnected from the server.'
        this.phase = 'menu'
      }
    }
  }

  private send(b: Uint8Array) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(b)
  }

  private startTimers() {
    this.stopTimers()
    this.timers.push(window.setInterval(() => this.flushKeys(), FLUSH_MS))
    this.timers.push(window.setInterval(() => this.send(P.encodePing(Math.floor(performance.now()))), PING_MS))
    this.timers.push(
      window.setInterval(() => {
        this.now = performance.now()
        if (this.phase === 'countdown' && this.now >= this.startAt) this.phase = 'running'
      }, 50),
    )
  }

  private stopTimers() {
    this.timers.forEach(clearInterval)
    this.timers = []
  }

  private onMessage(buf: ArrayBuffer) {
    const r = new P.Reader(buf)
    switch (r.u8()) {
      case P.S.Welcome:
        this.you = r.u8()
        this.code = r.str8()
        this.maxPlayers = r.u8()
        this.players = []
        this.placements = []
        this.lastRound = []
        this.round = 0
        this.disqualified = ''
        this.phase = 'lobby'
        break

      case P.S.Lobby: {
        this.host = r.u8()
        const n = r.u8()
        const old = new Map(this.players.map((p) => [p.id, p]))
        const next: Player[] = []
        for (let i = 0; i < n; i++) {
          const id = r.u8()
          const name = r.str8()
          const alive = r.u8() === 1
          const prev = old.get(id)
          next.push({ id, name, alive, progress: prev?.progress ?? 0, wpm: prev?.wpm ?? 0 })
        }
        this.players = next
        break
      }

      case P.S.RoundStart: {
        this.round = r.u8()
        if (this.round === 1) this.disqualified = '' // a new game in the same room
        const countdown = r.u16()
        const duration = r.u16()
        this.text = r.str16()
        this.input = ''
        this.keys = []
        this.lastKeyAt = 0
        const t = performance.now()
        this.startAt = t + countdown
        this.endAt = this.startAt + duration
        this.now = t
        for (const p of this.players) {
          p.progress = 0
          p.wpm = 0
        }
        this.phase = 'countdown'
        break
      }

      case P.S.Progress: {
        r.u8()
        r.u16()
        if (this.phase === 'countdown') this.phase = 'running'
        const n = r.u8()
        for (let i = 0; i < n; i++) {
          const id = r.u8()
          const progress = r.u16()
          const wpm = r.u16()
          const p = this.players.find((q) => q.id === id)
          if (p) {
            p.progress = progress
            p.wpm = wpm
          }
        }
        break
      }

      case P.S.RoundEnd: {
        this.flushKeys()
        r.u8()
        const n = r.u8()
        const rows: RoundRow[] = []
        for (let i = 0; i < n; i++) {
          const row = { id: r.u8(), progress: r.u16(), wpm: r.u16(), eliminated: r.u8() === 1 }
          rows.push(row)
          const p = this.players.find((q) => q.id === row.id)
          if (p) {
            p.progress = row.progress
            p.wpm = row.wpm
          }
        }
        this.lastRound = rows
        this.phase = 'intermission'
        break
      }

      case P.S.GameOver: {
        const n = r.u8()
        const order: number[] = []
        for (let i = 0; i < n; i++) order.push(r.u8())
        this.placements = order
        this.placementNames = order.map((id) => this.nameOf(id))
        this.phase = 'over'
        break
      }

      case P.S.Error:
        this.error = r.str8()
        if (this.phase === 'joining') this.phase = 'menu'
        break

      case P.S.Disqualified:
        this.disqualified = P.DisqualifyReason[r.u8()] ?? 'suspected cheating'
        this.keys = []
        break

      case P.S.Pong:
        this.rtt = Math.max(0, Math.round(performance.now() - r.u32()))
        break
    }
  }

  nameOf(id: number) {
    return this.players.find((p) => p.id === id)?.name ?? '?'
  }
}

export const game = new Game()
