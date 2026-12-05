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

export interface Profile {
  username: string
  ratings: { mode: string; rating: number; provisional: boolean; games: number; wins: number }[]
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

export function modeName(modes: GameMode[], id: string) {
  return modes.find((m) => m.id === id)?.name ?? id
}

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

export function formatDate(iso: string) {
  return dateFormat.format(new Date(iso))
}
