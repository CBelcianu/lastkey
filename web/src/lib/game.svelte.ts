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

export interface Player extends P.LobbyPlayer {
  progress: number
  wpm: number
}

export type RoundRow = P.RoundResult

const NO_HOST = 255
const FLUSH_MS = 50 // how often typed keys are sent
const PING_MS = 2000
const ROOM_CLOSED = 'The game was just updated, which closed your room. Please create a new one.'

/** Client-side match state. The server is authoritative for scores; the
 *  client only renders your own input immediately for responsiveness. */
export class Game {
  phase = $state<Phase>('menu')
  error = $state('')
  you = $state(-1)
  host = $state(NO_HOST)
  code = $state('')
  maxPlayers = $state(16)
  mode = $state<P.GameMode>('royale') // what this room plays
  roundsToWin = $state(0) // first to win this many rounds; 0: elimination
  players = $state<Player[]>([])
  round = $state(0)
  text = $state('')
  input = $state('')
  startAt = $state(0) // performance.now() timestamps
  endAt = $state(0)
  now = $state(performance.now())
  lastRound = $state<RoundRow[]>([])
  /** Rounds won this game by each player ID, in a mode with roundsToWin. */
  points = $state<Record<number, number>>({})
  /** Who won the last round, or -1; in a mode with roundsToWin. */
  roundWinner = $state(-1)
  placements = $state<number[]>([])
  /** Who finished where, winner first; a snapshot, as players may leave
   *  after the game. */
  standings = $state<{ name: string; signedIn: boolean; touch: boolean }[]>([])
  gameId = $state('') // the finished game, for looking up its saved result
  rtt = $state<number | null>(null)
  disqualified = $state('') // reason, if the server disqualified you this game or practice run

  /** A practice run the server scores, for signed-in players: its text,
   *  empty until it arrives, and its score once it ends. */
  practiceText = $state('')
  practiceEnd = $state<P.PracticeEnd | null>(null)

  me = $derived(this.players.find((p) => p.id === this.you))
  isHost = $derived(this.host === this.you)
  isQuick = $derived(this.host === NO_HOST)

  private ws: WebSocket | null = null
  /** 1v1: rounds are won instead of survived. */
  isDuel = $derived(this.roundsToWin > 0)

  private lastJoin: P.Join = { mode: P.Mode.Quick }
  private roomClosed = false // the private room we played in is gone
  private keys: number[] = []
  private lastKeyAt = 0
  private timers: number[] = []

  join(join: P.Join) {
    this.lastJoin = join
    this.error = ''
    this.phase = 'joining'
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.sendJoin()
      return
    }
    this.connect()
  }

  playAgain() {
    const { name } = this.lastJoin
    if (this.isQuick) {
      this.join({ mode: P.Mode.Quick, name, game: this.mode })
    } else if (this.roomClosed) {
      this.toMenu(ROOM_CLOSED)
    } else if (this.ws?.readyState === WebSocket.OPEN) {
      // The server already put this private room back in its lobby.
      this.phase = 'lobby'
    } else {
      this.join({ mode: P.Mode.Join, name, code: this.code })
    }
  }

  practice() {
    this.error = ''
    this.phase = 'practice'
  }

  /** Starts a practice run of seconds that the server scores, or starts a
   *  new one in place of the last: the server picks new text. */
  startPractice(seconds: number) {
    this.error = ''
    this.disqualified = ''
    this.practiceText = ''
    this.practiceEnd = null
    this.keys = []
    this.lastKeyAt = 0
    this.lastJoin = { mode: P.Mode.Practice, seconds }
    if (this.ws?.readyState === WebSocket.OPEN) this.sendJoin()
    else if (!this.ws) this.connect() // else it's connecting, and joins once open
  }

  /** Sends a key typed in a server practice run: a character code or
   *  P.BACKSPACE. */
  practiceKey(code: number) {
    if (this.practiceText && !this.practiceEnd) this.queueKey(code)
  }

  /** Sends a practice run's last keys at once when its time is up, so they
   *  reach the server before the run ends there. */
  endPractice() {
    this.flushKeys()
  }

  start() {
    this.send(P.encodeStart())
  }

  leave() {
    // The close handler ignores a socket that is no longer this.ws, so
    // stop the key, ping and clock timers here.
    this.stopTimers()
    this.ws?.close()
    this.ws = null
    this.phase = 'menu'
  }

  /** Closes the connection when not in a match, so the next game opens a
   *  new one: the server identifies the player when a connection opens. */
  dropConnection() {
    if (this.phase !== 'menu' && this.phase !== 'practice' && this.phase !== 'over') return
    const ws = this.ws
    this.stopTimers()
    this.ws = null
    ws?.close()
  }

  /** In a lobby or a match, where leaving the page would cost the game. */
  get inMatch() {
    return this.phase !== 'menu' && this.phase !== 'practice' && this.phase !== 'over' && this.phase !== 'joining'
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
      this.sendJoin()
      this.startTimers()
    }
    ws.onmessage = (e) => this.onMessage(e.data as ArrayBuffer)
    ws.onclose = (e) => {
      if (this.ws !== ws) return
      this.stopTimers()
      this.ws = null
      if (e.code === P.CLOSE_KICKED) {
        this.toMenu(e.reason)
      } else if (e.code === P.CLOSE_MOVED) {
        this.move()
      } else {
        this.disconnected()
      }
    }
  }

  private toMenu(error: string) {
    this.error = error
    this.phase = 'menu'
  }

  private disconnected() {
    if (this.phase !== 'menu' && this.phase !== 'over') this.toMenu('Disconnected from the server.')
  }

  /** Carries on with the server that took over from the one we were on. It
   *  let us finish any match or practice run first. */
  private move() {
    switch (this.phase) {
      case 'joining':
        this.connect()
        break
      case 'lobby':
        if (this.isQuick) this.join({ mode: P.Mode.Quick, name: this.lastJoin.name, game: this.mode })
        else this.toMenu(ROOM_CLOSED)
        break
      case 'over':
        this.roomClosed = !this.isQuick
        break
      case 'practice':
        if (this.practiceEnd || this.disqualified) break // the next run connects again
        if (this.lastKeyAt === 0) this.startPractice(this.lastJoin.seconds ?? 0)
        else this.disconnected()
        break
      default:
        this.disconnected()
    }
  }

  /** Joins as lastJoin. Players on a touch screen (a phone or tablet,
   *  whose main pointer is a finger) are marked so for everyone. */
  private sendJoin() {
    this.send(P.encodeJoin(this.lastJoin, matchMedia('(pointer: coarse)').matches))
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
    const m = P.decode(buf)
    if (!m) return
    switch (m.type) {
      case P.S.Welcome:
        this.you = m.you
        this.code = m.code
        this.maxPlayers = m.maxPlayers
        this.mode = m.game as P.GameMode
        this.roundsToWin = m.roundsToWin
        this.players = []
        this.placements = []
        this.lastRound = []
        this.round = 0
        this.disqualified = ''
        this.roomClosed = false
        this.phase = 'lobby'
        break

      case P.S.Lobby: {
        this.host = m.host
        const old = new Map(this.players.map((p) => [p.id, p]))
        this.players = m.players.map((p) => {
          const prev = old.get(p.id)
          return { ...p, progress: prev?.progress ?? 0, wpm: prev?.wpm ?? 0 }
        })
        break
      }

      case P.S.RoundStart: {
        this.round = m.round
        if (this.round === 1) {
          // Maybe a new game in the same room.
          this.disqualified = ''
          this.points = {}
        }
        this.text = m.text
        this.input = ''
        this.keys = []
        this.lastKeyAt = 0
        const t = performance.now()
        this.startAt = t + m.countdown
        this.endAt = this.startAt + m.duration
        this.now = t
        for (const p of this.players) {
          p.progress = 0
          p.wpm = 0
        }
        this.phase = 'countdown'
        break
      }

      case P.S.Progress:
        if (this.phase === 'countdown') this.phase = 'running'
        this.applyProgress(m.players)
        break

      case P.S.RoundEnd:
        this.flushKeys()
        this.applyProgress(m.players)
        this.lastRound = m.players
        this.roundWinner = m.players.find((p) => p.points > (this.points[p.id] ?? 0))?.id ?? -1
        for (const p of m.players) this.points[p.id] = p.points
        this.phase = 'intermission'
        break

      case P.S.GameOver:
        this.placements = m.order
        this.standings = m.order.map((id) => {
          const p = this.players.find((q) => q.id === id)
          return { name: p?.name ?? '?', signedIn: p?.signedIn ?? false, touch: p?.touch ?? false }
        })
        this.gameId = m.gameId
        this.phase = 'over'
        break

      case P.S.Error:
        this.error = m.message
        if (this.phase === 'joining') this.phase = 'menu'
        break

      case P.S.Disqualified:
        this.disqualified = P.DisqualifyReason[m.reason] ?? 'suspected cheating'
        this.keys = []
        break

      case P.S.Practice:
        this.practiceText = m.text
        break

      case P.S.PracticeEnd:
        this.practiceEnd = { wpm: m.wpm, accuracy: m.accuracy, correct: m.correct, typed: m.typed }
        break

      case P.S.Pong:
        this.rtt = Math.max(0, Math.round(performance.now() - m.nonce))
        break
    }
  }

  private applyProgress(rows: P.PlayerProgress[]) {
    for (const row of rows) {
      const p = this.players.find((q) => q.id === row.id)
      if (p) {
        p.progress = row.progress
        p.wpm = row.wpm
      }
    }
  }

  nameOf(id: number) {
    return this.players.find((p) => p.id === id)?.name ?? '?'
  }
}

export const game = new Game()
