import { get } from './api'

/** Types of the game node's read API (server/internal/results/api.go). */

export interface GameMode {
  id: string
  name: string
}

export interface Leaderboard {
  mode: string
  players: { rank: number; username: string; rating: number; games: number; wins: number }[]
}

/** A player's speed in one game type on one device. Speeds are WPM;
 *  accuracy is per 10,000. */
export interface Speed {
  kind: string // a mode ID or practice-<seconds>
  name: string
  practice: boolean // results are practice runs, not rounds
  touch: boolean
  results: number
  average: number
  accuracy: number
  best?: { wpm: number; accuracy: number; at: string; game?: string }
}

export interface Profile {
  username: string
  ratings: { mode: string; rating: number; provisional: boolean; games: number; wins: number }[]
  stats: Speed[]
  recentGames: {
    id: string
    mode: string
    rated: boolean
    endedAt: string
    placement: number
    players: number
    ratingBefore?: number
    ratingAfter?: number
  }[]
}

export interface SavedGame {
  id: string
  mode: string
  rated: boolean
  rounds: number
  endedAt: string
  players: {
    placement: number
    name: string
    signedIn: boolean // name is a username
    deleted: boolean // the player has since deleted their account; name is empty
    disqualified: boolean
    ratingBefore?: number
    ratingAfter?: number
  }[]
}

let modesOnce: Promise<GameMode[]> | null = null

/** The rated game modes. Asked once; a failure is retried next time. */
export function gameModes(): Promise<GameMode[]> {
  modesOnce ??= get<GameMode[]>('/api/modes').then((r) => {
    if (r.ok) return r.data
    modesOnce = null
    return []
  })
  return modesOnce
}

let practiceOnce: Promise<number[]> | null = null

/** The practice lengths the game offers, in seconds. Asked once; on a
 *  failure the answer is empty, and it is asked again next time. */
export function practiceLengths(): Promise<number[]> {
  practiceOnce ??= get<{ lengths: number[] }>('/api/practice').then((r) => {
    if (r.ok) return r.data.lengths
    practiceOnce = null
    return []
  })
  return practiceOnce
}

export function modeName(modes: GameMode[], id: string) {
  return modes.find((m) => m.id === id)?.name ?? id
}

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

export function formatDate(iso: string) {
  return dateFormat.format(new Date(iso))
}
