import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import './power-button.css'

export type PowerButtonState = 'off' | 'starting' | 'on' | 'stopping' | 'error'

export interface PowerButtonProps {
  /** What the engine is doing right now: drives the capsule colour and the wave. */
  state: PowerButtonState
  /** Clicks are blocked (transitional state or the screen is busy). */
  disabled?: boolean
  onClick: () => void
  /** Accessible name: «Включить обход» / «Остановить обход». */
  label: string
}

/* ── Wave geometry (matches Chumpy) ── */
const WAVE_LENGTH = 28
const WAVE_AMPLITUDE = 5
const LINE_WIDTH = 6
const TRACK_GAP = 4
const CAP = LINE_WIDTH / 2 // round cap reaches half a stroke past the last point
const CANVAS_HEIGHT = LINE_WIDTH + WAVE_AMPLITUDE * 2 + 2 // 20px: stroke plus antialiasing room
const MID = CANVAS_HEIGHT / 2

/* ── Fill spring (Chumpy: damping ratio 0.8, stiffness 380, mass 1) ── */
const SPRING_STIFFNESS = 380
const SPRING_COEFF = 2 * 0.8 * Math.sqrt(SPRING_STIFFNESS)
const SPRING_STEP = 1 / 240 // fixed substep, the integrator stays stable at any frame rate

/* ── Running wave: one wavelength per run ── */
const RUN_DURATION = 1600 // ms

const FILL_TARGET: Record<PowerButtonState, number> = {
  off: 0,
  starting: 1,
  on: 1,
  stopping: 0,
  error: 0,
}

/* The wave leaves to the right (and the track opens from the left) whenever the
   fill drops: stopping, and the idle states in case we land there mid-way. */
const DRAINS: Record<PowerButtonState, boolean> = {
  off: true,
  starting: false,
  on: false,
  stopping: true,
  error: true,
}

interface Frame {
  wave: string
  track: string
}

const r = (value: number) => Math.round(value * 100) / 100
const clamp01 = (value: number) => Math.min(1, Math.max(0, value))
/* Collapses the 4px gap while the wave is shorter than it: without this the
   track would jump a stroke width at the first and last frame of the run. */
const gapRamp = (length: number) => clamp01(length / (TRACK_GAP + LINE_WIDTH))

/**
 * Sine between two x positions, rebuilt every frame. Cubics go in quarter-period
 * steps and use the analytic derivative at both ends, so the curve is smooth and
 * the last point sits exactly on the fill edge — that point is what the round cap
 * turns into the rounded front.
 */
function wavePath(from: number, to: number, phase: number): string {
  const k = (Math.PI * 2) / WAVE_LENGTH
  // +phase, not −phase: the crests travel left, as in Chumpy. With the opposite
  // sign the whole pattern runs right, against the fill direction.
  const y = (x: number) => MID - WAVE_AMPLITUDE * Math.sin(k * x + phase)
  const slope = (x: number) => -WAVE_AMPLITUDE * k * Math.cos(k * x + phase)
  const step = WAVE_LENGTH / 4

  let d = `M${r(from)} ${r(y(from))}`
  let x = from
  while (x < to - 0.01) {
    const next = Math.min(x + step, to)
    const h = next - x
    d += `C${r(x + h / 3)} ${r(y(x) + (slope(x) * h) / 3)}` +
      ` ${r(next - h / 3)} ${r(y(next) - (slope(next) * h) / 3)}` +
      ` ${r(next)} ${r(y(next))}`
    x = next
  }
  return d
}

function buildFrame(width: number, fill: number, phase: number, draining: boolean): Frame {
  const usable = Math.max(CAP, width - CAP)
  const gap = TRACK_GAP + LINE_WIDTH

  let waveFrom: number
  let waveTo: number
  let trackFrom: number
  let trackTo: number

  if (draining) {
    // Wave leaves to the right: its left edge is the front, the track follows.
    waveFrom = Math.min((1 - fill) * width, usable)
    waveTo = usable
    trackFrom = CAP
    trackTo = Math.min(usable, waveFrom - gap * gapRamp(usable - waveFrom))
  } else {
    // Wave pours in from the left: its right edge is the front, the track waits.
    // Start half a stroke inside the canvas: a round cap centred on x=0 would
    // be clipped by the viewBox and read as a flat vertical cut.
    waveTo = Math.min(fill * width, usable)
    waveFrom = Math.min(CAP, waveTo)
    trackFrom = Math.max(CAP, waveTo + gap * gapRamp(waveTo))
    trackTo = usable
  }

  return {
    wave: waveTo - waveFrom > 0.5 ? wavePath(waveFrom, waveTo, phase) : '',
    track: trackTo - trackFrom > 0.5 ? `M${r(trackFrom)} ${MID}L${r(trackTo)} ${MID}` : '',
  }
}

export function PowerButton({ state, disabled = false, onClick, label }: PowerButtonProps) {
  const canvasRef = useRef<HTMLSpanElement | null>(null)
  const waveRef = useRef<SVGPathElement | null>(null)
  const trackRef = useRef<SVGPathElement | null>(null)
  const fillRef = useRef(0)
  const velocityRef = useRef(0)
  const phaseRef = useRef(0)
  const [width, setWidth] = useState(0)
  const [reduced, setReduced] = useState(
    () => typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches,
  )

  const pressed = state === 'on' || state === 'starting'
  const transitional = state === 'starting' || state === 'stopping'

  useLayoutEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const measure = () => setWidth(canvas.getBoundingClientRect().width)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(canvas)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    const query = window.matchMedia('(prefers-reduced-motion: reduce)')
    const update = () => setReduced(query.matches)
    query.addEventListener('change', update)
    return () => query.removeEventListener('change', update)
  }, [])

  useEffect(() => {
    if (width <= 0) return

    const target = FILL_TARGET[state]
    const draining = DRAINS[state]
    const paint = (fill: number, phase: number) => {
      const frame = buildFrame(width, fill, phase, draining)
      waveRef.current?.setAttribute('d', frame.wave)
      trackRef.current?.setAttribute('d', frame.track)
    }

    // Reduced motion: no loop at all — the wave stands still at full width.
    if (reduced) {
      fillRef.current = target
      velocityRef.current = 0
      paint(target, 0)
      return
    }

    let frame = 0
    let last = performance.now()

    const tick = (now: number) => {
      const dt = Math.min(0.05, Math.max(0, (now - last) / 1000))
      last = now

      let value = fillRef.current
      let velocity = velocityRef.current
      let remaining = dt
      while (remaining > 1e-6) {
        const h = Math.min(SPRING_STEP, remaining)
        velocity += (SPRING_STIFFNESS * (target - value) - SPRING_COEFF * velocity) * h
        value += velocity * h
        remaining -= h
      }
      if (Math.abs(target - value) < 0.0005 && Math.abs(velocity) < 0.02) {
        value = target
        velocity = 0
      } else if (value < 0 || value > 1) {
        value = clamp01(value)
        velocity = 0
      }
      fillRef.current = value
      velocityRef.current = velocity

      phaseRef.current = (phaseRef.current + ((dt * 1000) / RUN_DURATION) * Math.PI * 2) % (Math.PI * 2)
      paint(value, phaseRef.current)

      // Keep the loop while the wave runs or the fill is still moving.
      if (target === 1 || value !== target) frame = requestAnimationFrame(tick)
    }

    frame = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(frame)
  }, [state, width, reduced])

  return (
    <button
      type="button"
      className="power-button"
      data-state={state}
      aria-pressed={pressed}
      aria-busy={transitional || undefined}
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
    >
      <span className="power-button__canvas" ref={canvasRef} style={{ height: CANVAS_HEIGHT }} aria-hidden="true">
        <svg
          className="power-button__wave"
          viewBox={`0 0 ${Math.max(1, width)} ${CANVAS_HEIGHT}`}
          preserveAspectRatio="none"
          focusable="false"
          aria-hidden="true"
        >
          <path
            ref={trackRef}
            className="power-button__track"
            fill="none"
            strokeWidth={LINE_WIDTH}
            strokeLinecap="round"
          />
          <path
            ref={waveRef}
            className="power-button__wave-line"
            fill="none"
            strokeWidth={LINE_WIDTH}
            strokeLinecap="round"
          />
        </svg>
      </span>
    </button>
  )
}

export default PowerButton
