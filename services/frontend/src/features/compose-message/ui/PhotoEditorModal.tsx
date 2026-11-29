import { useEffect, useRef, useState } from 'react'
import type { PointerEvent as ReactPointerEvent } from 'react'

import { cn, loadImage, notify } from '@/shared/lib'
import type { LoadedImage } from '@/shared/lib'
import { Button, Icon, Loader, Modal, Switch } from '@/shared/ui'

import styles from './PhotoEditorModal.module.scss'

type AspectPreset = 'free' | 'original' | '1:1' | '4:3' | '3:4' | '16:9' | '9:16'
type HandleKind = 'move' | 'nw' | 'ne' | 'sw' | 'se' | 'n' | 's' | 'w' | 'e'

interface CropRect {
    // нормализованные координаты рамки обрезки относительно повёрнутого фото (0..1)
    x: number
    y: number
    w: number
    h: number
}

interface Props {
    file: File | null
    initialSpoiler: boolean
    onClose: () => void
    // editedFile === null, если меняли только флаг спойлера без правок самого изображения
    onSave: (result: { file: File | null; isSpoiler: boolean }) => void
}

const PRESETS: { id: AspectPreset; label: string; ratio?: number }[] = [
    { id: 'free', label: 'Свободно' },
    { id: 'original', label: 'Оригинал' },
    { id: '1:1', label: '1:1', ratio: 1 },
    { id: '4:3', label: '4:3', ratio: 4 / 3 },
    { id: '3:4', label: '3:4', ratio: 3 / 4 },
    { id: '16:9', label: '16:9', ratio: 16 / 9 },
    { id: '9:16', label: '9:16', ratio: 9 / 16 },
]

const FULL_CROP: CropRect = { x: 0, y: 0, w: 1, h: 1 }
const MIN_CROP = 0.12
const MAX_OUTPUT_SIDE = 2048

function clamp(v: number, min: number, max: number): number {
    return Math.min(max, Math.max(min, v))
}

// максимальная центрированная рамка заданного соотношения сторон targetRatio (в пикселях) внутри width × height
function centeredCropForRatio(imgW: number, imgH: number, targetRatio: number): CropRect {
    const imgRatio = imgW / imgH
    if (Math.abs(imgRatio - targetRatio) < 0.005) {
        return FULL_CROP
    }
    if (imgRatio > targetRatio) {
        const w = clamp(targetRatio / imgRatio, MIN_CROP, 1)
        return { x: (1 - w) / 2, y: 0, w, h: 1 }
    }
    const h = clamp(imgRatio / targetRatio, MIN_CROP, 1)
    return { x: 0, y: (1 - h) / 2, w: 1, h }
}

function isFullCrop(c: CropRect): boolean {
    return c.x < 0.002 && c.y < 0.002 && c.w > 0.996 && c.h > 0.996
}

// редактор фото перед отправкой (как в Telegram): обрезка, пресеты пропорций, поворот, отражение и спойлер
export function PhotoEditorModal({ file, initialSpoiler, onClose, onSave }: Props) {
    const [shown, setShown] = useState<{ file: File; spoiler: boolean } | null>(
        file ? { file, spoiler: initialSpoiler } : null,
    )
    if (file && shown?.file !== file) {
        setShown({ file, spoiler: initialSpoiler })
    }

    return (
        <Modal open={file !== null} onClose={onClose} title="Редактировать фото">
            {shown && (
                <EditorBody
                    key={`${shown.file.name}:${shown.file.size}:${shown.file.lastModified}`}
                    file={shown.file}
                    initialSpoiler={shown.spoiler}
                    onClose={onClose}
                    onSave={onSave}
                />
            )}
        </Modal>
    )
}

interface BodyProps {
    file: File
    initialSpoiler: boolean
    onClose: () => void
    onSave: (result: { file: File | null; isSpoiler: boolean }) => void
}

function EditorBody({ file, initialSpoiler, onClose, onSave }: BodyProps) {
    const [image, setImage] = useState<LoadedImage | null>(null)
    const [rotation, setRotation] = useState<0 | 90 | 180 | 270>(0)
    const [flipH, setFlipH] = useState(false)
    const [preset, setPreset] = useState<AspectPreset>('free')
    const [crop, setCrop] = useState<CropRect>(FULL_CROP)
    const [isSpoiler, setIsSpoiler] = useState(initialSpoiler)
    const [saving, setSaving] = useState(false)

    const previewCanvasRef = useRef<HTMLCanvasElement>(null)
    const stageRef = useRef<HTMLDivElement>(null)
    const dragRef = useRef<{
        handle: HandleKind
        startX: number
        startY: number
        startCrop: CropRect
        stageW: number
        stageH: number
        lockRatio: number | null
    } | null>(null)

    useEffect(() => {
        let alive = true
        let loaded: LoadedImage | null = null
        loadImage(file).then(
            (img) => {
                loaded = img
                if (alive) {
                    setImage(img)
                } else if ('close' in img.source) {
                    img.source.close()
                }
            },
            () => {
                if (alive) {
                    notify({
                        icon: 'warn',
                        title: 'Не удалось открыть фото для редактирования',
                    })
                    onClose()
                }
            },
        )
        return () => {
            alive = false
            const source = loaded?.source
            if (source && 'close' in source) {
                source.close()
            }
        }
    }, [file, onClose])

    // размеры фото после поворота
    const rotatedW = image ? (rotation % 180 === 0 ? image.width : image.height) : 1
    const rotatedH = image ? (rotation % 180 === 0 ? image.height : image.width) : 1
    const rotatedRatio = rotatedW / rotatedH

    // отрисовка повёрнутого/отражённого превью на canvas
    useEffect(() => {
        const canvas = previewCanvasRef.current
        if (!canvas || !image) {
            return
        }
        const maxPreview = 720
        const scale = Math.min(1, maxPreview / Math.max(rotatedW, rotatedH))
        const cw = Math.max(1, Math.round(rotatedW * scale))
        const ch = Math.max(1, Math.round(rotatedH * scale))
        canvas.width = cw
        canvas.height = ch
        const ctx = canvas.getContext('2d')
        if (!ctx) {
            return
        }
        ctx.save()
        ctx.clearRect(0, 0, cw, ch)
        ctx.translate(cw / 2, ch / 2)
        if (flipH) {
            ctx.scale(-1, 1)
        }
        ctx.rotate((rotation * Math.PI) / 180)
        const drawW = rotation % 180 === 0 ? cw : ch
        const drawH = rotation % 180 === 0 ? ch : cw
        ctx.drawImage(image.source, -drawW / 2, -drawH / 2, drawW, drawH)
        ctx.restore()
    }, [image, rotation, flipH, rotatedW, rotatedH])

    function lockedRatioFor(p: AspectPreset): number | null {
        if (p === 'free') {
            return null
        }
        if (p === 'original') {
            return rotatedRatio
        }
        return PRESETS.find((item) => item.id === p)?.ratio ?? null
    }

    function applyPreset(next: AspectPreset) {
        setPreset(next)
        const ratio = lockedRatioFor(next)
        if (ratio === null) {
            return
        }
        setCrop(centeredCropForRatio(rotatedW, rotatedH, ratio))
    }

    function rotateBy(delta: 90 | 270) {
        const nextRot = (((rotation + delta) % 360) as 0 | 90 | 180 | 270)
        setRotation(nextRot)
        setCrop(FULL_CROP)
        setPreset('free')
    }

    function toggleFlip() {
        setFlipH((v) => !v)
        setCrop((c) => ({ ...c, x: clamp(1 - c.x - c.w, 0, 1 - c.w) }))
    }

    function resetAll() {
        setRotation(0)
        setFlipH(false)
        setPreset('free')
        setCrop(FULL_CROP)
    }

    function onHandlePointerDown(handle: HandleKind, event: ReactPointerEvent<HTMLElement>) {
        event.preventDefault()
        event.stopPropagation()
        const stage = stageRef.current
        if (!stage) {
            return
        }
        const rect = stage.getBoundingClientRect()
        if (rect.width <= 0 || rect.height <= 0) {
            return
        }
        event.currentTarget.setPointerCapture?.(event.pointerId)
        dragRef.current = {
            handle,
            startX: event.clientX,
            startY: event.clientY,
            startCrop: crop,
            stageW: rect.width,
            stageH: rect.height,
            lockRatio: lockedRatioFor(preset),
        }
    }

    function onHandlePointerMove(event: ReactPointerEvent<HTMLElement>) {
        const drag = dragRef.current
        if (!drag) {
            return
        }
        const dx = (event.clientX - drag.startX) / drag.stageW
        const dy = (event.clientY - drag.startY) / drag.stageH
        const s = drag.startCrop

        if (drag.handle === 'move') {
            setCrop({
                ...s,
                x: clamp(s.x + dx, 0, 1 - s.w),
                y: clamp(s.y + dy, 0, 1 - s.h),
            })
            return
        }

        let left = s.x
        let right = s.x + s.w
        let top = s.y
        let bottom = s.y + s.h

        if (drag.handle.includes('w')) {
            left = clamp(s.x + dx, 0, right - MIN_CROP)
        }
        if (drag.handle.includes('e')) {
            right = clamp(s.x + s.w + dx, left + MIN_CROP, 1)
        }
        if (drag.handle.includes('n')) {
            top = clamp(s.y + dy, 0, bottom - MIN_CROP)
        }
        if (drag.handle.includes('s')) {
            bottom = clamp(s.y + s.h + dy, top + MIN_CROP, 1)
        }

        let w = right - left
        let h = bottom - top

        if (drag.lockRatio) {
            // в нормализованных координатах: (w * stageW) / (h * stageH) = lockRatio
            const normRatio = drag.lockRatio / (drag.stageW / drag.stageH)
            if (drag.handle === 'n' || drag.handle === 's') {
                w = h * normRatio
                if (w > 1) {
                    w = 1
                    h = w / normRatio
                }
                left = clamp(s.x + (s.w - w) / 2, 0, 1 - w)
                if (drag.handle === 'n') {
                    top = bottom - h
                }
            } else {
                h = w / normRatio
                if (drag.handle.includes('n')) {
                    if (bottom - h < 0) {
                        h = bottom
                        w = h * normRatio
                    }
                    top = bottom - h
                } else {
                    if (top + h > 1) {
                        h = 1 - top
                        w = h * normRatio
                    }
                }
                if (drag.handle.includes('w')) {
                    left = clamp(right - w, 0, 1 - w)
                }
            }
        }

        setCrop({
            x: clamp(left, 0, 1 - MIN_CROP),
            y: clamp(top, 0, 1 - MIN_CROP),
            w: clamp(w, MIN_CROP, 1 - left),
            h: clamp(h, MIN_CROP, 1 - top),
        })
    }

    function onHandlePointerUp() {
        dragRef.current = null
    }

    const imageChanged = rotation !== 0 || flipH || !isFullCrop(crop)

    async function handleSave() {
        if (!image) {
            return
        }
        if (!imageChanged) {
            onSave({ file: null, isSpoiler })
            onClose()
            return
        }
        setSaving(true)
        try {
            // сначала рисуем повёрнутое/отражённое фото в полном разрешении (до MAX_OUTPUT_SIDE)
            const fullScale = Math.min(1, MAX_OUTPUT_SIDE / Math.max(rotatedW, rotatedH))
            const tmpW = Math.max(1, Math.round(rotatedW * fullScale))
            const tmpH = Math.max(1, Math.round(rotatedH * fullScale))
            const tmp = document.createElement('canvas')
            tmp.width = tmpW
            tmp.height = tmpH
            const tctx = tmp.getContext('2d')
            if (!tctx) {
                throw new Error('canvas unavailable')
            }
            tctx.translate(tmpW / 2, tmpH / 2)
            if (flipH) {
                tctx.scale(-1, 1)
            }
            tctx.rotate((rotation * Math.PI) / 180)
            const drawW = rotation % 180 === 0 ? tmpW : tmpH
            const drawH = rotation % 180 === 0 ? tmpH : tmpW
            tctx.drawImage(image.source, -drawW / 2, -drawH / 2, drawW, drawH)

            const sx = Math.round(crop.x * tmpW)
            const sy = Math.round(crop.y * tmpH)
            const sw = Math.max(1, Math.round(crop.w * tmpW))
            const sh = Math.max(1, Math.round(crop.h * tmpH))

            const out = document.createElement('canvas')
            out.width = sw
            out.height = sh
            const octx = out.getContext('2d')
            if (!octx) {
                throw new Error('canvas unavailable')
            }
            octx.drawImage(tmp, sx, sy, sw, sh, 0, 0, sw, sh)

            const blob = await new Promise<Blob>((resolve, reject) => {
                out.toBlob(
                    (b) => (b ? resolve(b) : reject(new Error('encode failed'))),
                    'image/jpeg',
                    0.92,
                )
            })
            const baseName = file.name.replace(/\.[^.]+$/, '') || 'photo'
            const nextFile = new File([blob], `${baseName}.jpg`, {
                type: 'image/jpeg',
                lastModified: Date.now(),
            })
            onSave({ file: nextFile, isSpoiler })
            onClose()
        } catch {
            notify({
                icon: 'warn',
                title: 'Не удалось сохранить изменения фото',
            })
        } finally {
            setSaving(false)
        }
    }

    if (!image) {
        return (
            <div className={styles.loading}>
                <Loader />
            </div>
        )
    }

    return (
        <div className={styles.root}>
            <div className={styles.stageWrap}>
                <div
                    ref={stageRef}
                    className={styles.stage}
                    style={{ aspectRatio: String(rotatedRatio) }}
                >
                    <canvas ref={previewCanvasRef} className={styles.canvas} />
                    <div
                        className={styles.cropBox}
                        style={{
                            left: `${crop.x * 100}%`,
                            top: `${crop.y * 100}%`,
                            width: `${crop.w * 100}%`,
                            height: `${crop.h * 100}%`,
                        }}
                        onPointerDown={(e) => onHandlePointerDown('move', e)}
                        onPointerMove={onHandlePointerMove}
                        onPointerUp={onHandlePointerUp}
                        onPointerCancel={onHandlePointerUp}
                    >
                        <span className={styles.gridH} aria-hidden="true" />
                        <span className={styles.gridV} aria-hidden="true" />
                        {(['nw', 'ne', 'sw', 'se', 'n', 's', 'w', 'e'] as const).map((h) => (
                            <span
                                key={h}
                                className={cn(styles.handle, styles[`h_${h}`])}
                                onPointerDown={(e) => onHandlePointerDown(h, e)}
                                onPointerMove={onHandlePointerMove}
                                onPointerUp={onHandlePointerUp}
                                onPointerCancel={onHandlePointerUp}
                            />
                        ))}
                    </div>
                </div>
            </div>

            <div className={styles.presets} role="radiogroup" aria-label="Пропорции обрезки">
                {PRESETS.map((item) => (
                    <button
                        key={item.id}
                        type="button"
                        role="radio"
                        aria-checked={preset === item.id}
                        className={cn(styles.presetBtn, preset === item.id && styles.presetActive)}
                        onClick={() => applyPreset(item.id)}
                    >
                        {item.label}
                    </button>
                ))}
            </div>

            <div className={styles.toolsRow}>
                <button
                    type="button"
                    className={styles.toolBtn}
                    onClick={() => rotateBy(270)}
                    aria-label="Повернуть влево на 90°"
                >
                    <Icon name="reload" size={16} color="currentColor" className={styles.flipIcon} />
                    <span>-90°</span>
                </button>
                <button
                    type="button"
                    className={styles.toolBtn}
                    onClick={() => rotateBy(90)}
                    aria-label="Повернуть вправо на 90°"
                >
                    <Icon name="reload" size={16} color="currentColor" />
                    <span>+90°</span>
                </button>
                <button
                    type="button"
                    className={cn(styles.toolBtn, flipH && styles.toolActive)}
                    onClick={toggleFlip}
                    aria-pressed={flipH}
                >
                    <span>Отразить</span>
                </button>
                {imageChanged && (
                    <button type="button" className={styles.toolBtn} onClick={resetAll}>
                        Сбросить
                    </button>
                )}
            </div>

            <label className={styles.spoilerRow}>
                <span className={styles.spoilerLabel}>
                    <Icon name="eye-closed" size={18} color="currentColor" />
                    <span>Скрыть под спойлером</span>
                </span>
                <Switch
                    aria-label="Скрыть под спойлером"
                    checked={isSpoiler}
                    onChange={(event) => setIsSpoiler(event.target.checked)}
                />
            </label>

            <div className={styles.footer}>
                <Button variant="secondary" onClick={onClose} disabled={saving}>
                    Отмена
                </Button>
                <Button onClick={() => void handleSave()} disabled={saving}>
                    {saving ? 'Сохраняем…' : 'Применить'}
                </Button>
            </div>
        </div>
    )
}
