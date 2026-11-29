import { useSyncExternalStore } from 'react'

export const PLAYBACK_RATES = [1, 1.5, 2] as const
export type PlaybackRate = (typeof PLAYBACK_RATES)[number]

// глобальный координатор воспроизведения голосовых и видеокружков:
// запуск нового медиа автоматически ставит на паузу предыдущее
let activeId: string | null = null
let activePause: (() => void) | null = null

export function claimPlayback(id: string, pause: () => void) {
    if (activeId && activeId !== id) {
        const prevPause = activePause
        activeId = null
        activePause = null
        prevPause?.()
    }
    activeId = id
    activePause = pause
}

export function releasePlayback(id: string) {
    if (activeId === id) {
        activeId = null
        activePause = null
    }
}

let currentRate: PlaybackRate = 1
const rateListeners = new Set<() => void>()

export function cyclePlaybackRate(): PlaybackRate {
    const idx = PLAYBACK_RATES.indexOf(currentRate)
    currentRate = PLAYBACK_RATES[(idx + 1) % PLAYBACK_RATES.length]!
    for (const listener of rateListeners) {
        listener()
    }
    return currentRate
}

function subscribeRate(listener: () => void) {
    rateListeners.add(listener)
    return () => {
        rateListeners.delete(listener)
    }
}

function getRateSnapshot(): PlaybackRate {
    return currentRate
}

export function usePlaybackRate(): PlaybackRate {
    return useSyncExternalStore(subscribeRate, getRateSnapshot, getRateSnapshot)
}
