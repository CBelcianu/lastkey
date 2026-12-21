// Binary wire format. Mirror of server/internal/protocol/protocol.go:
// first byte is the message type, integers are little-endian, strings are
// length-prefixed UTF-8 (str8: u8 length, str16: u16 length).

export const C = { Join: 0x01, Keys: 0x02, Start: 0x03, Ping: 0x04 } as const
export const S = {
  Welcome: 0x81,
  Lobby: 0x82,
  RoundStart: 0x83,
  Progress: 0x84,
  RoundEnd: 0x85,
  GameOver: 0x86,
  Error: 0x87,
  Pong: 0x88,
  Disqualified: 0x89,
  Practice: 0x8a,
  PracticeEnd: 0x8b,
} as const

/** Why the server disqualified you (anticheat.Reason on the server). */
export const DisqualifyReason: Record<number, string> = {
  1: 'your keystroke timing did not match real time',
  2: 'your typing rhythm was too regular to be human',
}
export const Mode = { Quick: 0, Create: 1, Join: 2, Practice: 3 } as const
/** Game mode IDs, as registered on the server. */
export type GameMode = 'royale' | 'duel'
export const BACKSPACE = 0x08
export const MAX_KEYS_PER_BATCH = 64

const enc = new TextEncoder()
const dec = new TextDecoder()

class Writer {
  private buf = new Uint8Array(64)
  private view = new DataView(this.buf.buffer)
  private n = 0

  constructor(type: number) {
    this.u8(type)
  }
  private grow(extra: number) {
    if (this.n + extra <= this.buf.length) return
    const next = new Uint8Array(Math.max(this.buf.length * 2, this.n + extra))
    next.set(this.buf)
    this.buf = next
    this.view = new DataView(next.buffer)
  }
  u8(v: number) {
    this.grow(1)
    this.buf[this.n++] = v
    return this
  }
  u16(v: number) {
    this.grow(2)
    this.view.setUint16(this.n, v, true)
    this.n += 2
    return this
  }
  u32(v: number) {
    this.grow(4)
    this.view.setUint32(this.n, v, true)
    this.n += 4
    return this
  }
  str8(s: string) {
    const b = enc.encode(s).slice(0, 255)
    this.u8(b.length)
    this.grow(b.length)
    this.buf.set(b, this.n)
    this.n += b.length
    return this
  }
  bytes() {
    return this.buf.subarray(0, this.n)
  }
}

class Reader {
  private view: DataView
  private off = 0
  constructor(buf: ArrayBuffer) {
    this.view = new DataView(buf)
  }
  u8() {
    return this.view.getUint8(this.off++)
  }
  u16() {
    const v = this.view.getUint16(this.off, true)
    this.off += 2
    return v
  }
  u32() {
    const v = this.view.getUint32(this.off, true)
    this.off += 4
    return v
  }
  bool() {
    return this.u8() !== 0
  }
  /** 16 bytes, in the standard 8-4-4-4-12 hex form. */
  uuid() {
    const b = new Uint8Array(this.view.buffer, this.off, 16)
    this.off += 16
    const hex = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
  }
  list<T>(item: () => T): T[] {
    const n = this.u8()
    const out: T[] = []
    for (let i = 0; i < n; i++) out.push(item())
    return out
  }
  private str(n: number) {
    const s = dec.decode(new Uint8Array(this.view.buffer, this.off, n))
    this.off += n
    return s
  }
  str8() {
    return this.str(this.u8())
  }
  str16() {
    return this.str(this.u16())
  }
}

/** WebSocket close code for a connection the server ended for a reason the
 *  player should see (the close reason), such as the same account joining a
 *  game in another tab. */
export const CLOSE_KICKED = 4000

/** WebSocket close code when another server is taking over from the one we
 *  were on, e.g. for an update: connect again. */
export const CLOSE_MOVED = 4001

export interface LobbyPlayer {
  id: number
  name: string // a username if signed in, else the name a guest chose
  alive: boolean
  signedIn: boolean
  provisional: boolean // the rating is still settling
  touch: boolean // types on a touch screen's keyboard
  rating: number // in the room's mode; 0 shows none
}

const LOBBY_ALIVE = 1
const LOBBY_SIGNED_IN = 2
const LOBBY_PROVISIONAL = 4
const LOBBY_TOUCH = 8
const JOIN_TOUCH = 1
export interface PlayerProgress {
  id: number
  progress: number
  wpm: number
}
export interface RoundResult extends PlayerProgress {
  eliminated: boolean
  points: number // rounds won so far, in a mode with roundsToWin
}
/** A practice run's score, from the server. */
export interface PracticeEnd {
  wpm: number
  accuracy: number // correct keystrokes per 10,000 typed
  correct: number // length of the correctly typed prefix
  typed: number // characters typed, not counting backspaces
}

/** A message from the server, decoded. Times are in milliseconds. */
export type ServerMessage =
  | { type: typeof S.Welcome; you: number; code: string; maxPlayers: number; game: string; roundsToWin: number }
  | { type: typeof S.Lobby; host: number; players: LobbyPlayer[] }
  | { type: typeof S.RoundStart; round: number; countdown: number; duration: number; text: string }
  | { type: typeof S.Progress; round: number; elapsed: number; players: PlayerProgress[] }
  | { type: typeof S.RoundEnd; round: number; players: RoundResult[] }
  | { type: typeof S.GameOver; gameId: string; mode: string; order: number[] }
  | { type: typeof S.Error; message: string }
  | { type: typeof S.Pong; nonce: number }
  | { type: typeof S.Disqualified; reason: number }
  | { type: typeof S.Practice; seconds: number; text: string }
  | ({ type: typeof S.PracticeEnd } & PracticeEnd)

function lobbyPlayer(r: Reader): LobbyPlayer {
  const id = r.u8()
  const name = r.str8()
  const f = r.u8()
  return {
    id,
    name,
    alive: (f & LOBBY_ALIVE) !== 0,
    signedIn: (f & LOBBY_SIGNED_IN) !== 0,
    provisional: (f & LOBBY_PROVISIONAL) !== 0,
    touch: (f & LOBBY_TOUCH) !== 0,
    rating: r.u16(),
  }
}

/** Decodes one server frame. Returns null for a truncated or unknown frame. */
export function decode(buf: ArrayBuffer): ServerMessage | null {
  const r = new Reader(buf)
  try {
    const type = r.u8()
    switch (type) {
      case S.Welcome:
        return { type, you: r.u8(), code: r.str8(), maxPlayers: r.u8(), game: r.str8(), roundsToWin: r.u8() }
      case S.Lobby:
        return { type, host: r.u8(), players: r.list(() => lobbyPlayer(r)) }
      case S.RoundStart:
        return { type, round: r.u8(), countdown: r.u16(), duration: r.u16(), text: r.str16() }
      case S.Progress:
        return {
          type,
          round: r.u8(),
          elapsed: r.u16(),
          players: r.list(() => ({ id: r.u8(), progress: r.u16(), wpm: r.u16() })),
        }
      case S.RoundEnd: {
        const round = r.u8()
        const rows = r.list(() => ({ id: r.u8(), progress: r.u16(), wpm: r.u16(), eliminated: r.bool() }))
        return { type, round, players: rows.map((row) => ({ ...row, points: r.u8() })) }
      }
      case S.GameOver:
        return { type, gameId: r.uuid(), mode: r.str8(), order: r.list(() => r.u8()) }
      case S.Error:
        return { type, message: r.str8() }
      case S.Pong:
        return { type, nonce: r.u32() }
      case S.Disqualified:
        return { type, reason: r.u8() }
      case S.Practice:
        return { type, seconds: r.u8(), text: r.str16() }
      case S.PracticeEnd:
        return { type, wpm: r.u16(), accuracy: r.u16(), correct: r.u16(), typed: r.u16() }
      default:
        return null
    }
  } catch {
    return null // DataView throws RangeError on a short frame
  }
}

export interface Join {
  mode: number // one of Mode
  name?: string
  code?: string // room code, for Mode.Join
  game?: GameMode // for Mode.Quick and Mode.Create
  seconds?: number // a practice run's length, for Mode.Practice
}

export const encodeJoin = (j: Join, touch: boolean) =>
  new Writer(C.Join)
    .u8(j.mode)
    .str8(j.name ?? '')
    .str8(j.code ?? '')
    .u8(touch ? JOIN_TOUCH : 0)
    .u8(j.seconds ?? 0)
    .str8(j.game ?? '')
    .bytes()

export const encodeStart = () => new Writer(C.Start).bytes()

export const encodePing = (nonce: number) => new Writer(C.Ping).u32(nonce >>> 0).bytes()

/** keys is a flat list of [dtMs, char, dtMs, char, ...]. */
export function encodeKeys(keys: number[]) {
  const w = new Writer(C.Keys).u8(keys.length / 2)
  for (let i = 0; i < keys.length; i += 2) w.u16(Math.min(keys[i], 65535)).u8(keys[i + 1])
  return w.bytes()
}
