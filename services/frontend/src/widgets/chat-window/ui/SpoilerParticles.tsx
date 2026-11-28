import { useEffect, useRef } from 'react'

import styles from './SpoilerParticles.module.scss'

interface Particle {
    x: number
    y: number
    vx: number
    vy: number
    r: number
    age: number
    ttl: number
    maxAlpha: number
}

function spawnParticle(w: number, h: number, randomAge: boolean): Particle {
    const angle = Math.random() * Math.PI * 2
    const speed = 5 + Math.random() * 12
    const ttl = 1.2 + Math.random() * 2.2
    return {
        x: Math.random() * w,
        y: Math.random() * h,
        vx: Math.cos(angle) * speed,
        vy: Math.sin(angle) * speed,
        r: 0.7 + Math.random() * 1.1,
        age: randomAge ? Math.random() * ttl : 0,
        ttl,
        maxAlpha: 0.45 + Math.random() * 0.5,
    }
}

// живые мерцающие частицы спойлера на canvas (как в Telegram): независимый дрейф и плавное затухание каждой точки
export function SpoilerParticles() {
    const canvasRef = useRef<HTMLCanvasElement>(null)

    useEffect(() => {
        const canvas = canvasRef.current
        if (!canvas) {
            return
        }
        const ctx = canvas.getContext('2d')
        if (!ctx) {
            return
        }

        const reducedMotion =
            typeof window.matchMedia === 'function' &&
            window.matchMedia('(prefers-reduced-motion: reduce)').matches

        let width = 0
        let height = 0
        let dpr = 1
        let particles: Particle[] = []
        let rafId = 0
        let lastTime = performance.now()

        const resize = () => {
            const rect = canvas.getBoundingClientRect()
            width = Math.max(1, Math.round(rect.width))
            height = Math.max(1, Math.round(rect.height))
            dpr = Math.min(window.devicePixelRatio || 1, 2)
            canvas.width = Math.round(width * dpr)
            canvas.height = Math.round(height * dpr)
            ctx.setTransform(dpr, 0, 0, dpr, 0, 0)

            const count = Math.min(260, Math.max(45, Math.round((width * height) / 420)))
            particles = Array.from({ length: count }, () => spawnParticle(width, height, true))
        }

        const drawFrame = (dt: number) => {
            ctx.clearRect(0, 0, width, height)
            for (let i = 0; i < particles.length; i += 1) {
                let p = particles[i]!
                p.age += dt
                if (p.age >= p.ttl) {
                    p = spawnParticle(width, height, false)
                    particles[i] = p
                } else {
                    p.x += p.vx * dt
                    p.y += p.vy * dt
                    if (p.x < -4 || p.x > width + 4 || p.y < -4 || p.y > height + 4) {
                        p = spawnParticle(width, height, false)
                        particles[i] = p
                    }
                }
                const progress = p.age / p.ttl
                const alpha = Math.sin(progress * Math.PI) * p.maxAlpha
                if (alpha <= 0.01) {
                    continue
                }
                ctx.fillStyle = `rgba(255, 255, 255, ${alpha.toFixed(3)})`
                ctx.beginPath()
                ctx.arc(p.x, p.y, p.r, 0, Math.PI * 2)
                ctx.fill()
            }
        }

        resize()
        drawFrame(0)

        let observer: ResizeObserver | null = null
        if (typeof ResizeObserver !== 'undefined') {
            observer = new ResizeObserver(() => {
                resize()
                if (reducedMotion) {
                    drawFrame(0)
                }
            })
            observer.observe(canvas)
        }

        if (!reducedMotion) {
            const tick = (now: number) => {
                const dt = Math.min(0.06, Math.max(0, (now - lastTime) / 1000))
                lastTime = now
                drawFrame(dt)
                rafId = requestAnimationFrame(tick)
            }
            rafId = requestAnimationFrame(tick)
        }

        return () => {
            if (rafId) {
                cancelAnimationFrame(rafId)
            }
            observer?.disconnect()
        }
    }, [])

    return <canvas ref={canvasRef} className={styles.canvas} aria-hidden="true" />
}
