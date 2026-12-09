import { useEffect, useRef } from 'react'
import { CheckIcon, ZapIcon } from '../components/icons'
import { strategyCount } from '../lib/engine-text'
import type { StrategyInfo } from '../types'

interface StrategiesScreenProps {
  strategies: StrategyInfo[]
  strategy: string
  running: boolean
  onChoose: (id: string) => void
}

/**
 * Strategy picker: one rounded card holding every Flowseal strategy as a large
 * row — icon, name, profile count, check on the chosen one. The card scrolls on
 * its own, so the caption above and the restart hint below stay in place; the
 * count in the caption is what tells the list is longer than the card.
 */
export default function StrategiesScreen({
  strategies,
  strategy,
  running,
  onChoose,
}: StrategiesScreenProps) {
  const selectedRef = useRef<HTMLButtonElement | null>(null)

  /* Strategies arrive after the first paint: scroll once they are there. */
  useEffect(() => {
    selectedRef.current?.scrollIntoView({ block: 'center' })
  }, [strategies, strategy])

  return (
    <main className="screen">
      <p className="list-caption">
        <span>набор</span>
        <strong>Flowseal · {strategyCount(strategies.length)}</strong>
      </p>

      <section className="card card-list" aria-label="Стратегии">
        {strategies.length === 0 ? (
          <p className="empty list-empty">Стратегии не загрузились. Перезапустите приложение.</p>
        ) : (
          <div className="strategy-list">
            {strategies.map((item) => {
              const selected = item.id === strategy
              return (
                <button
                  type="button"
                  key={item.id}
                  ref={selected ? selectedRef : undefined}
                  className="strategy-row"
                  aria-pressed={selected}
                  onClick={() => onChoose(item.id)}
                >
                  <span className="strategy-icon" aria-hidden="true">
                    <ZapIcon />
                  </span>
                  <span className="strategy-name">{item.name}</span>
                  <span className="strategy-mark" aria-hidden="true">
                    {selected ? <CheckIcon /> : null}
                  </span>
                </button>
              )
            })}
          </div>
        )}
      </section>

      {running ? <p className="list-hint">Смена стратегии перезапустит обход</p> : null}
    </main>
  )
}
