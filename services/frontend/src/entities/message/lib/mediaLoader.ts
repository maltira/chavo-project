import { formatFileSize } from './attachments'

const MAX_CACHE_ENTRIES = 250
const objectUrlCache = new Map<string, string>()

function stripQuerySignature(url: string): string {
    const q = url.indexOf('?')
    if (q < 0) {
        return url
    }
    const base = url.slice(0, q)
    const params = new URLSearchParams(url.slice(q + 1))
    const variant = params.get('variant')
    return variant ? `${base}?variant=${variant}` : base
}

export function getCachedMediaUrl(url: string, cacheKey?: string): string | undefined {
    const key = cacheKey ?? stripQuerySignature(url)
    const hit = objectUrlCache.get(key)
    if (hit) {
        // обновляем порядок LRU
        objectUrlCache.delete(key)
        objectUrlCache.set(key, hit)
    }
    return hit
}

function putCachedMediaUrl(key: string, objectUrl: string) {
    if (objectUrlCache.has(key)) {
        const prev = objectUrlCache.get(key)!
        if (prev !== objectUrl && typeof URL.revokeObjectURL === 'function') {
            URL.revokeObjectURL(prev)
        }
        objectUrlCache.delete(key)
    }
    objectUrlCache.set(key, objectUrl)
    while (objectUrlCache.size > MAX_CACHE_ENTRIES) {
        const oldestKey = objectUrlCache.keys().next().value
        if (!oldestKey) {
            break
        }
        const oldestUrl = objectUrlCache.get(oldestKey)
        objectUrlCache.delete(oldestKey)
        if (oldestUrl && typeof URL.revokeObjectURL === 'function') {
            URL.revokeObjectURL(oldestUrl)
        }
    }
}

// формат счётчика скачивания «M / N» в единых единицах (42 / 180 КБ, 0.6 / 2.4 МБ)
export function formatTransferProgress(loaded: number, total: number): string {
    const safeLoaded = Math.max(0, Number.isFinite(loaded) ? loaded : 0)
    const safeTotal = Math.max(0, Number.isFinite(total) ? total : 0)
    if (safeTotal <= 0) {
        return safeLoaded > 0 ? formatFileSize(safeLoaded) : ''
    }
    const clamped = Math.min(safeLoaded, safeTotal)
    if (safeTotal >= 1024 * 1024) {
        const l = (clamped / (1024 * 1024)).toFixed(1)
        const t = (safeTotal / (1024 * 1024)).toFixed(1)
        return `${l} / ${t} МБ`
    }
    if (safeTotal >= 1024) {
        const l = Math.round(clamped / 1024)
        const t = Math.max(1, Math.round(safeTotal / 1024))
        return `${l} / ${t} КБ`
    }
    return `${Math.round(clamped)} / ${Math.round(safeTotal)} Б`
}

export interface LoadMediaOptions {
    cacheKey?: string
    fallbackTotal?: number
    onProgress?: (loaded: number, total: number) => void
    signal?: AbortSignal
}

// потоковая загрузка изображения с прогрессом в байтах и LRU-кешированием Object URL
export async function loadMediaWithProgress(
    url: string,
    options: LoadMediaOptions = {},
): Promise<string> {
    const key = options.cacheKey ?? stripQuerySignature(url)
    const cached = getCachedMediaUrl(url, key)
    if (cached) {
        return cached
    }
    if (typeof fetch !== 'function' || typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') {
        return url
    }

    const res = await fetch(url, {
        signal: options.signal,
        credentials: 'same-origin',
    })
    if (!res.ok) {
        throw new Error(`HTTP ${res.status}`)
    }

    const headerLen = Number(res.headers.get('content-length') ?? 0)
    const total = headerLen > 0 ? headerLen : (options.fallbackTotal ?? 0)
    const mime = res.headers.get('content-type') || 'image/jpeg'

    if (res.body && typeof res.body.getReader === 'function') {
        const reader = res.body.getReader()
        const chunks: BlobPart[] = []
        let loaded = 0
        if (total > 0) {
            options.onProgress?.(0, total)
        }
        while (true) {
            const { done, value } = await reader.read()
            if (done) {
                break
            }
            if (value) {
                chunks.push(value)
                loaded += value.byteLength
                options.onProgress?.(loaded, total || loaded)
            }
        }
        const blob = new Blob(chunks, { type: mime })
        const objectUrl = URL.createObjectURL(blob)
        putCachedMediaUrl(key, objectUrl)
        return objectUrl
    }

    const blob = await res.blob()
    options.onProgress?.(blob.size, total || blob.size)
    const objectUrl = URL.createObjectURL(blob)
    putCachedMediaUrl(key, objectUrl)
    return objectUrl
}
