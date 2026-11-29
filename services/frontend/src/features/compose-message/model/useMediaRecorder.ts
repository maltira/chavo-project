import { useCallback, useEffect, useRef, useState } from 'react'

import { notify } from '@/shared/lib'

export type RecordMode = 'idle' | 'voice' | 'video_note'

export interface RecordedMedia {
    kind: 'voice' | 'video_note'
    file: File
    durationMs: number
    waveform?: number[]
}

export const MAX_VOICE_DURATION_MS = 15 * 60 * 1000
export const MAX_VIDEO_NOTE_DURATION_MS = 60 * 1000

const LIVE_BARS_COUNT = 32
const FINAL_WAVEFORM_BARS = 48
const VIDEO_NOTE_SIZE = 360

function pickMimeType(candidates: string[]): string {
    if (typeof MediaRecorder === 'undefined' || typeof MediaRecorder.isTypeSupported !== 'function') {
        return ''
    }
    for (const mime of candidates) {
        if (MediaRecorder.isTypeSupported(mime)) {
            return mime
        }
    }
    return ''
}

function extensionForMime(mime: string, fallback: string): string {
    const lower = mime.toLowerCase()
    if (lower.includes('ogg')) {
        return 'ogg'
    }
    if (lower.includes('mp4')) {
        return 'mp4'
    }
    if (lower.includes('webm')) {
        return 'webm'
    }
    return fallback
}

function resampleWaveform(raw: number[], target: number): number[] {
    if (raw.length === 0) {
        return Array.from({ length: target }, () => 14)
    }
    const maxVal = Math.max(12, ...raw)
    const out: number[] = []
    for (let i = 0; i < target; i += 1) {
        const start = Math.floor((i * raw.length) / target)
        const end = Math.max(start + 1, Math.floor(((i + 1) * raw.length) / target))
        let peak = 0
        for (let j = start; j < end && j < raw.length; j += 1) {
            peak = Math.max(peak, raw[j] ?? 0)
        }
        out.push(Math.max(8, Math.min(100, Math.round((peak / maxVal) * 100))))
    }
    return out
}

async function mediaErrorNotice(
    err: unknown,
    isVideo: boolean,
): Promise<{ title: string; description?: string }> {
    const name = err instanceof DOMException ? err.name : ''
    if (name === 'NotAllowedError' || name === 'SecurityError') {
        if (isVideo) {
            // в Firefox при отсутствии камеры или ранее заблокированном разрешении окно запроса не показывается
            let cameraDenied = false
            let hasVideoInput: boolean | null = null
            try {
                const status = await navigator.permissions?.query({
                    name: 'camera' as PermissionName,
                })
                if (status?.state === 'denied') {
                    cameraDenied = true
                }
            } catch {
                // Firefox может не поддерживать query('camera')
            }
            try {
                const devices = await navigator.mediaDevices?.enumerateDevices?.()
                if (devices) {
                    hasVideoInput = devices.some((d) => d.kind === 'videoinput')
                }
            } catch {
                // список устройств недоступен
            }
            if (cameraDenied) {
                return {
                    title: 'Доступ к камере заблокирован',
                    description: 'Включите камеру в настройках сайта в адресной строке браузера',
                }
            }
            if (hasVideoInput === false) {
                return {
                    title: 'Камера не найдена',
                    description: 'Подключите веб-камеру или проверьте доступ к ней в системе',
                }
            }
            return {
                title: 'Нет доступа к камере',
                description: 'Разрешите камеру и микрофон в настройках сайта в браузере',
            }
        }
        return {
            title: 'Нет доступа к микрофону',
            description: 'Разрешите микрофон в настройках сайта в браузере',
        }
    }
    if (name === 'NotFoundError' || name === 'DevicesNotFoundError') {
        return {
            title: isVideo ? 'Камера или микрофон не найдены' : 'Микрофон не найден',
        }
    }
    if (name === 'NotReadableError' || name === 'AbortError') {
        return {
            title: isVideo ? 'Камера занята' : 'Микрофон занят',
            description: isVideo
                ? 'Камера или микрофон уже используются другим приложением'
                : 'Микрофон уже используется другим приложением',
        }
    }
    return {
        title: isVideo
            ? 'Не удалось начать запись видеокружка'
            : 'Не удалось начать запись голосового',
    }
}

// хук записи голосовых сообщений (Web Audio API waveform) и квадратных 1:1 видеокружков (canvas crop)
export function useMediaRecorder(onRecorded: (recorded: RecordedMedia) => void | Promise<void>) {
    const [mode, setMode] = useState<RecordMode>('idle')
    const [paused, setPaused] = useState(false)
    const [elapsedMs, setElapsedMs] = useState(0)
    const [liveLevels, setLiveLevels] = useState<number[]>(() =>
        Array.from({ length: LIVE_BARS_COUNT }, () => 12),
    )
    const [previewStream, setPreviewStream] = useState<MediaStream | null>(null)
    const [sending, setSending] = useState(false)

    const onRecordedRef = useRef(onRecorded)
    useEffect(() => {
        onRecordedRef.current = onRecorded
    }, [onRecorded])

    const recorderRef = useRef<MediaRecorder | null>(null)
    const chunksRef = useRef<Blob[]>([])
    const streamsRef = useRef<MediaStream[]>([])
    const audioCtxRef = useRef<AudioContext | null>(null)
    const analyserRef = useRef<AnalyserNode | null>(null)
    const samplesRef = useRef<number[]>([])
    const tickTimerRef = useRef<number | null>(null)
    const canvasRafRef = useRef<number>(0)
    const hiddenVideoRef = useRef<HTMLVideoElement | null>(null)
    const accumulatedMsRef = useRef(0)
    const segmentStartRef = useRef(0)
    const pausedRef = useRef(false)
    const modeRef = useRef<RecordMode>('idle')
    const mimeRef = useRef('')
    const discardRef = useRef(false)

    const cleanupHardware = useCallback(() => {
        if (tickTimerRef.current !== null) {
            window.clearInterval(tickTimerRef.current)
            tickTimerRef.current = null
        }
        if (canvasRafRef.current) {
            cancelAnimationFrame(canvasRafRef.current)
            canvasRafRef.current = 0
        }
        if (hiddenVideoRef.current) {
            hiddenVideoRef.current.pause()
            hiddenVideoRef.current.srcObject = null
            hiddenVideoRef.current = null
        }
        for (const stream of streamsRef.current) {
            for (const track of stream.getTracks()) {
                track.stop()
            }
        }
        streamsRef.current = []
        setPreviewStream(null)
        analyserRef.current = null
        if (audioCtxRef.current) {
            void audioCtxRef.current.close().catch(() => {})
            audioCtxRef.current = null
        }
    }, [])

    const resetState = useCallback(() => {
        recorderRef.current = null
        chunksRef.current = []
        samplesRef.current = []
        accumulatedMsRef.current = 0
        segmentStartRef.current = 0
        pausedRef.current = false
        modeRef.current = 'idle'
        setMode('idle')
        setPaused(false)
        setElapsedMs(0)
        setLiveLevels(Array.from({ length: LIVE_BARS_COUNT }, () => 12))
    }, [])

    const stopAndSend = useCallback(() => {
        const rec = recorderRef.current
        if (!rec || rec.state === 'inactive') {
            cleanupHardware()
            resetState()
            return
        }
        discardRef.current = false
        if (!pausedRef.current && segmentStartRef.current > 0) {
            accumulatedMsRef.current += Date.now() - segmentStartRef.current
            segmentStartRef.current = 0
        }
        setSending(true)
        rec.stop()
    }, [cleanupHardware, resetState])

    const cancel = useCallback(() => {
        discardRef.current = true
        const rec = recorderRef.current
        if (rec && rec.state !== 'inactive') {
            try {
                rec.stop()
            } catch {
                // рекордер уже остановлен
            }
        }
        cleanupHardware()
        resetState()
        setSending(false)
    }, [cleanupHardware, resetState])

    const togglePause = useCallback(() => {
        const rec = recorderRef.current
        if (!rec || rec.state === 'inactive') {
            return
        }
        if (rec.state === 'recording' && typeof rec.pause === 'function') {
            rec.pause()
            accumulatedMsRef.current += Date.now() - segmentStartRef.current
            segmentStartRef.current = 0
            pausedRef.current = true
            setPaused(true)
            setElapsedMs(accumulatedMsRef.current)
        } else if (rec.state === 'paused' && typeof rec.resume === 'function') {
            rec.resume()
            segmentStartRef.current = Date.now()
            pausedRef.current = false
            setPaused(false)
        }
    }, [])

    const attachRecorder = useCallback(
        (kind: 'voice' | 'video_note', recordStream: MediaStream, mimeType: string) => {
            const options: MediaRecorderOptions = mimeType ? { mimeType } : {}
            const recorder = new MediaRecorder(recordStream, options)
            recorderRef.current = recorder
            chunksRef.current = []
            samplesRef.current = []
            mimeRef.current = recorder.mimeType || mimeType
            discardRef.current = false
            accumulatedMsRef.current = 0
            segmentStartRef.current = Date.now()
            pausedRef.current = false
            modeRef.current = kind

            recorder.ondataavailable = (event) => {
                if (event.data && event.data.size > 0) {
                    chunksRef.current.push(event.data)
                }
            }

            recorder.onstop = () => {
                const discarded = discardRef.current
                const finalMime =
                    mimeRef.current || (kind === 'voice' ? 'audio/webm' : 'video/webm')
                const blob = new Blob(chunksRef.current, { type: finalMime })
                const durationMs = Math.max(500, Math.round(accumulatedMsRef.current))
                const waveform =
                    kind === 'voice'
                        ? resampleWaveform(samplesRef.current, FINAL_WAVEFORM_BARS)
                        : undefined

                cleanupHardware()
                resetState()

                if (discarded || blob.size === 0) {
                    setSending(false)
                    return
                }
                const ext = extensionForMime(finalMime, 'webm')
                const fileName = kind === 'voice' ? `voice.${ext}` : `video_note.${ext}`
                const file = new File([blob], fileName, { type: finalMime })

                void Promise.resolve(onRecordedRef.current({ kind, file, durationMs, waveform }))
                    .catch(() => {})
                    .finally(() => {
                        setSending(false)
                    })
            }

            recorder.start(250)
            setMode(kind)
            setPaused(false)
            setElapsedMs(0)

            const maxDuration =
                kind === 'voice' ? MAX_VOICE_DURATION_MS : MAX_VIDEO_NOTE_DURATION_MS
            const sampleBuf = new Uint8Array(256)

            tickTimerRef.current = window.setInterval(() => {
                if (pausedRef.current) {
                    return
                }
                const nowMs = accumulatedMsRef.current + (Date.now() - segmentStartRef.current)
                setElapsedMs(nowMs)

                const analyser = analyserRef.current
                if (analyser && kind === 'voice') {
                    analyser.getByteTimeDomainData(sampleBuf)
                    let sumSq = 0
                    for (let i = 0; i < sampleBuf.length; i += 1) {
                        const norm = (sampleBuf[i]! - 128) / 128
                        sumSq += norm * norm
                    }
                    const rms = Math.sqrt(sumSq / sampleBuf.length)
                    const level = Math.max(8, Math.min(100, Math.round(rms * 340)))
                    samplesRef.current.push(level)
                    setLiveLevels((prev) => [...prev.slice(1), level])
                }

                if (nowMs >= maxDuration) {
                    stopAndSend()
                }
            }, 80)
        },
        [cleanupHardware, resetState, stopAndSend],
    )

    const startVoice = useCallback(async () => {
        if (modeRef.current !== 'idle' || sending) {
            return
        }
        if (
            typeof navigator === 'undefined' ||
            !navigator.mediaDevices?.getUserMedia ||
            typeof MediaRecorder === 'undefined'
        ) {
            notify({
                id: 'voice-unsupported',
                icon: 'warn',
                title: 'Запись голоса не поддерживается в этом браузере',
            })
            return
        }
        try {
            const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
            streamsRef.current = [stream]

            const AudioCtx =
                window.AudioContext ||
                (window as unknown as { webkitAudioContext?: typeof AudioContext })
                    .webkitAudioContext
            if (AudioCtx) {
                const audioCtx = new AudioCtx()
                const source = audioCtx.createMediaStreamSource(stream)
                const analyser = audioCtx.createAnalyser()
                analyser.fftSize = 256
                source.connect(analyser)
                audioCtxRef.current = audioCtx
                analyserRef.current = analyser
            }

            const mime = pickMimeType([
                'audio/webm;codecs=opus',
                'audio/ogg;codecs=opus',
                'audio/webm',
                'audio/mp4',
            ])
            attachRecorder('voice', stream, mime)
        } catch (err) {
            cleanupHardware()
            const notice = await mediaErrorNotice(err, false)
            notify({
                id: 'voice-error',
                icon: 'warn',
                title: notice.title,
                description: notice.description,
            })
        }
    }, [attachRecorder, cleanupHardware, sending])

    const startVideoNote = useCallback(async () => {
        if (modeRef.current !== 'idle' || sending) {
            return
        }
        if (
            typeof navigator === 'undefined' ||
            !navigator.mediaDevices?.getUserMedia ||
            typeof MediaRecorder === 'undefined'
        ) {
            notify({
                id: 'video-note-unsupported',
                icon: 'warn',
                title: 'Запись видеокружков не поддерживается в этом браузере',
            })
            return
        }
        try {
            let rawStream: MediaStream
            try {
                rawStream = await navigator.mediaDevices.getUserMedia({
                    video: {
                        width: { ideal: 480 },
                        height: { ideal: 480 },
                    },
                    audio: true,
                })
            } catch (firstErr) {
                if (firstErr instanceof DOMException && firstErr.name === 'OverconstrainedError') {
                    rawStream = await navigator.mediaDevices.getUserMedia({
                        video: true,
                        audio: true,
                    })
                } else {
                    throw firstErr
                }
            }
            streamsRef.current = [rawStream]
            setPreviewStream(rawStream)

            // обрезаем камеру в квадрат 1:1 на offscreen canvas, чтобы кружок всегда был квадратным
            let recordStream = rawStream
            const canvas = document.createElement('canvas')
            canvas.width = VIDEO_NOTE_SIZE
            canvas.height = VIDEO_NOTE_SIZE
            const ctx = canvas.getContext('2d')
            if (ctx && typeof canvas.captureStream === 'function') {
                const video = document.createElement('video')
                video.srcObject = rawStream
                video.muted = true
                video.playsInline = true
                hiddenVideoRef.current = video
                await video.play().catch(() => {})

                const drawSquare = () => {
                    if (video.readyState >= 2 && video.videoWidth > 0 && video.videoHeight > 0) {
                        const side = Math.min(video.videoWidth, video.videoHeight)
                        const sx = (video.videoWidth - side) / 2
                        const sy = (video.videoHeight - side) / 2
                        ctx.save()
                        ctx.translate(VIDEO_NOTE_SIZE, 0)
                        ctx.scale(-1, 1)
                        ctx.drawImage(
                            video,
                            sx,
                            sy,
                            side,
                            side,
                            0,
                            0,
                            VIDEO_NOTE_SIZE,
                            VIDEO_NOTE_SIZE,
                        )
                        ctx.restore()
                    }
                    canvasRafRef.current = requestAnimationFrame(drawSquare)
                }
                canvasRafRef.current = requestAnimationFrame(drawSquare)

                const canvasStream = canvas.captureStream(30)
                const tracks = [
                    ...canvasStream.getVideoTracks(),
                    ...rawStream.getAudioTracks(),
                ]
                recordStream = new MediaStream(tracks)
                streamsRef.current.push(canvasStream)
            }

            const mime = pickMimeType([
                'video/webm;codecs=vp9,opus',
                'video/webm;codecs=vp8,opus',
                'video/webm',
                'video/mp4',
            ])
            attachRecorder('video_note', recordStream, mime)
        } catch (err) {
            cleanupHardware()
            const notice = await mediaErrorNotice(err, true)
            notify({
                id: 'video-note-error',
                icon: 'warn',
                title: notice.title,
                description: notice.description,
            })
        }
    }, [attachRecorder, cleanupHardware, sending])

    useEffect(
        () => () => {
            discardRef.current = true
            const rec = recorderRef.current
            if (rec && rec.state !== 'inactive') {
                try {
                    rec.stop()
                } catch {
                    // уже остановлен
                }
            }
            cleanupHardware()
        },
        [cleanupHardware],
    )

    return {
        mode,
        paused,
        elapsedMs,
        liveLevels,
        previewStream,
        sending,
        startVoice,
        startVideoNote,
        togglePause,
        cancel,
        stopAndSend,
    }
}
