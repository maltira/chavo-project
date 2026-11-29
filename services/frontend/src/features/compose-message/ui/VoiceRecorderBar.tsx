import { formatDuration } from '@/entities/message'
import { cn } from '@/shared/lib'
import { Icon, IconButton } from '@/shared/ui'

import styles from './VoiceRecorderBar.module.scss'

interface Props {
    elapsedMs: number
    paused: boolean
    liveLevels: number[]
    sending: boolean
    onTogglePause: () => void
    onCancel: () => void
    onSend: () => void
}

// панель записи голосового сообщения на месте поля ввода: таймер, живой waveform, пауза и отправка
export function VoiceRecorderBar({
    elapsedMs,
    paused,
    liveLevels,
    sending,
    onTogglePause,
    onCancel,
    onSend,
}: Props) {
    return (
        <div className={styles.bar} role="region" aria-label="Запись голосового сообщения">
            <IconButton
                icon="trash"
                aria-label="Отменить запись"
                title="Отменить запись"
                className={styles.cancelBtn}
                disabled={sending}
                onClick={onCancel}
            />

            <div className={styles.status}>
                <span className={cn(styles.dot, paused && styles.dotPaused)} aria-hidden="true" />
                <span className={styles.timer}>{formatDuration(elapsedMs)}</span>
                <div className={styles.wave} aria-hidden="true">
                    {liveLevels.map((lvl, idx) => (
                        <span
                            key={idx}
                            className={styles.waveBar}
                            style={{ height: `${Math.max(14, lvl)}%` }}
                        />
                    ))}
                </div>
            </div>

            <IconButton
                icon={paused ? 'mic' : 'pause'}
                aria-label={paused ? 'Продолжить запись' : 'Приостановить запись'}
                title={paused ? 'Продолжить' : 'Пауза'}
                disabled={sending}
                onClick={onTogglePause}
            />

            <button
                type="button"
                className={styles.sendBtn}
                aria-label="Отправить голосовое"
                title="Отправить голосовое"
                disabled={sending}
                onClick={onSend}
            >
                <Icon name="send" size={20} color="#fff" />
            </button>
        </div>
    )
}
