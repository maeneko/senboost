import type { CSSProperties } from 'react'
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

/* ── Wave geometry (M3 Expressive wavy indicator) ──
   Wavelength, amplitude and stroke match Chumpy. The same numbers go into CSS
   custom properties below, so the SVG and the shift distance cannot drift. */
const WAVE_LENGTH = 28
const WAVE_AMPLITUDE = 5
const LINE_WIDTH = 6
const TRACK_GAP = 4
const CANVAS_HEIGHT = LINE_WIDTH + WAVE_AMPLITUDE * 2 + 2 // 20: stroke plus antialiasing room
const WAVE_SPAN = 3000 // longer than any sane window width

/**
 * One continuous sine in pixel coordinates (1 unit = 1px), so the wave never
 * stretches with the window. Cubic segments per quarter period follow the
 * derivative of the sine, which keeps the curve smooth and makes a shift by
 * exactly one wavelength loop seamlessly.
 */
function buildWavePath(span: number, height: number): string {
  const mid = height / 2
  const quarter = WAVE_LENGTH / 4
  const k = (2 * Math.PI) / WAVE_LENGTH
  const y = (x: number) => mid - WAVE_AMPLITUDE * Math.sin(k * x)
  const slope = (x: number) => -WAVE_AMPLITUDE * k * Math.cos(k * x)
  const n = (value: number) => Number(value.toFixed(2))

  const segments = Math.ceil(span / quarter)
  let path = `M0 ${n(y(0))}`
  for (let index = 0; index < segments; index += 1) {
    const x0 = index * quarter
    const x1 = x0 + quarter
    const c1x = x0 + quarter / 3
    const c1y = y(x0) + (slope(x0) * quarter) / 3
    const c2x = x1 - quarter / 3
    const c2y = y(x1) - (slope(x1) * quarter) / 3
    path += `C${n(c1x)} ${n(c1y)} ${n(c2x)} ${n(c2y)} ${n(x1)} ${n(y(x1))}`
  }
  return path
}

const WAVE_PATH = buildWavePath(WAVE_SPAN, CANVAS_HEIGHT)

const GEOMETRY = {
  '--pb-length': `${WAVE_LENGTH}px`,
  '--pb-gap': `${TRACK_GAP}px`,
  '--pb-line': `${LINE_WIDTH}px`,
  '--pb-canvas': `${CANVAS_HEIGHT}px`,
} as CSSProperties

export function PowerButton({ state, disabled = false, onClick, label }: PowerButtonProps) {
  const pressed = state === 'on' || state === 'starting'
  const transitional = state === 'starting' || state === 'stopping'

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
      style={GEOMETRY}
    >
      <span className="power-button__canvas" aria-hidden="true">
        <span className="power-button__track" />
        <span className="power-button__fill">
          <svg
            className="power-button__wave"
            width={WAVE_SPAN}
            height={CANVAS_HEIGHT}
            viewBox={`0 0 ${WAVE_SPAN} ${CANVAS_HEIGHT}`}
            focusable="false"
            aria-hidden="true"
          >
            <path d={WAVE_PATH} fill="none" strokeWidth={LINE_WIDTH} strokeLinecap="round" />
          </svg>
        </span>
      </span>
    </button>
  )
}

export default PowerButton
