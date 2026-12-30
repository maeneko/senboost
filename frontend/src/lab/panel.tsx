import { useCallback, useEffect, useRef, useState } from 'react'
import { STRATEGIES } from './fixtures'
import type { GameFilterSettings } from '../types'
import type {
  LabCommandBody,
  LabEngineCommand,
  LabPage,
  LabPlatform,
  LabProbeCommand,
  LabServiceCommand,
  LabSetupMode,
  LabSize,
  LabSnapshot,
  LabSnapshotMessage,
  LabTheme,
  LabUpdateCommand,
} from './protocol'
import { LAB_CHANNEL } from './protocol'

const SIZE: Record<LabSize, { width: number; height: number }> = {
  '520x520': { width: 520, height: 520 },
  '360x560': { width: 360, height: 560 },
}

const ENGINE_ACTIONS: Array<{ id: LabEngineCommand; label: string }> = [
  { id: 'off', label: 'off' },
  { id: 'on', label: 'on' },
  { id: 'stop', label: 'stop' },
  { id: 'error', label: 'error' },
]

const UPDATE_ACTIONS: Array<{ id: LabUpdateCommand; label: string }> = [
  { id: 'uptodate', label: 'uptodate' },
  { id: 'available', label: 'available' },
  { id: 'downloading', label: 'downloading' },
  { id: 'ready', label: 'ready' },
  { id: 'installing', label: 'installing' },
  { id: 'error', label: 'error' },
  { id: 'nobuild', label: 'no build' },
]

const PROBE_ACTIONS: Array<{ id: LabProbeCommand; label: string }> = [
  { id: 'idle', label: 'idle' },
  { id: 'running', label: 'running' },
  { id: 'running-checks', label: 'running-checks' },
  { id: 'done-all', label: 'done-all' },
  { id: 'done-partial', label: 'done-partial' },
  { id: 'cancelled', label: 'cancelled' },
  { id: 'error', label: 'error' },
  { id: 'long', label: 'long' },
  { id: 'start-fail', label: 'start-fail' },
]

/* Game Filter values the panel can plant in the page without opening the
   dialog: off, both protocols on the defaults, a custom pair of lists and a
   TCP-only setup. */
const GAME_FILTER_PLANTS: Array<{ id: string; label: string; settings: GameFilterSettings }> = [
  { id: 'off', label: 'выкл', settings: { mode: 'off', tcpRange: '1024-65535', udpRange: '1024-65535' } },
  {
    id: 'tcp-udp',
    label: 'TCP и UDP',
    settings: { mode: 'tcp-udp', tcpRange: '1024-65535', udpRange: '1024-65535' },
  },
  {
    id: 'custom',
    label: 'свои порты',
    settings: { mode: 'tcp-udp', tcpRange: '443,1024-65535', udpRange: '50000-65535' },
  },
  {
    id: 'tcp',
    label: 'TCP',
    settings: { mode: 'tcp', tcpRange: '443,1024-65535', udpRange: '1024-65535' },
  },
]

/* Service scenarios the panel can plant: the five states the app derives
   from UninstallInfo (active = running + starts with Windows; disabled =
   installed, stopped, start type disabled — what the Settings switch produces
   when turned off). */
const SERVICE_ACTIONS: Array<{ id: LabServiceCommand; label: string }> = [
  { id: 'active', label: 'Активна' },
  { id: 'manual', label: 'Без автозапуска' },
  { id: 'stopped', label: 'Остановлена' },
  { id: 'disabled', label: 'Выключена' },
  { id: 'missing', label: 'Не установлена' },
]

const SERVICE_SNAPSHOT: Record<LabServiceCommand, string> = {
  active: 'активна (автозапуск)',
  manual: 'без автозапуска',
  stopped: 'остановлена (автозапуск)',
  disabled: 'выключена',
  missing: 'не установлена',
}

const PAGE_SRC: Record<LabPage, string> = {
  index: '/index.html?lab=1',
  setup: '/setup.html?lab=1',
}

const SETUP_SRC: Record<LabSetupMode, string> = {
  setup: '/setup.html?lab=1',
  home: '/setup.html?lab=1&mode=home',
}

/* Host platform the preview pretends to run on: «авто» uses the browser's own
   user agent (macOS here), «linux» draws the frameless window bar, «windows»
   keeps the native frame and the Windows client sizes. */
const PLATFORM_ACTIONS: Array<{ id: LabPlatform; label: string }> = [
  { id: 'auto', label: 'авто' },
  { id: 'mac', label: 'mac' },
  { id: 'windows', label: 'windows' },
  { id: 'linux', label: 'linux' },
]

/* `lab.html?platform=linux` seeds the platform of the whole panel. */
function initialPlatform(): LabPlatform {
  const value = new URLSearchParams(window.location.search).get('platform')
  return value === 'mac' || value === 'windows' || value === 'linux' ? value : 'auto'
}

/* The iframe URL with the forced platform appended (`applyPlatform` reads it
   only with lab=1); «авто» leaves the URL as it was. */
function platformSrc(src: string, platform: LabPlatform): string {
  return platform === 'auto' ? src : `${src}&platform=${platform}`
}

function now(): string {
  return new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

export default function LabPanel() {
  const frameRef = useRef<HTMLIFrameElement | null>(null)
  const pageRef = useRef<LabPage>('index')
  const [page, setPage] = useState<LabPage>('index')
  const [setupMode, setSetupMode] = useState<LabSetupMode>('setup')
  const [theme, setTheme] = useState<LabTheme>('light')
  const [size, setSize] = useState<LabSize>('520x520')
  const [platform, setPlatform] = useState<LabPlatform>(initialPlatform)
  const [snapshot, setSnapshot] = useState<LabSnapshot | null>(null)
  const [ready, setReady] = useState(false)
  const [action, setAction] = useState('панель готова')
  /* The iframe source is changed only by the panel itself. When setup hands
     over to the app in place, the frame swaps its own screen without a
     reload, so a snapshot reporting `index` must not touch these. */
  const frameSeq = useRef(0)
  const [frame, setFrame] = useState<{ key: number; src: string }>(() => ({
    key: frameSeq.current,
    src: platformSrc(PAGE_SRC.index, platform),
  }))

  const send = useCallback((body: LabCommandBody) => {
    const target = frameRef.current?.contentWindow
    if (!target) return
    target.postMessage({ channel: LAB_CHANNEL, ...body }, window.location.origin)
  }, [])

  const run = useCallback(
    (label: string, body: LabCommandBody) => {
      send(body)
      setAction(`${label} · ${now()}`)
    },
    [send],
  )

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (event.origin !== window.location.origin) return
      if (!frameRef.current || event.source !== frameRef.current.contentWindow) return
      const data = event.data as Partial<LabSnapshotMessage> | null
      if (!data || data.channel !== LAB_CHANNEL || data.type !== 'lab:snapshot' || !data.snapshot) return
      const nextPage = data.snapshot.page
      if (pageRef.current === 'setup' && nextPage === 'index') {
        setSize('520x520')
        setAction(`setup вернул в приложение · ${now()}`)
      }
      pageRef.current = nextPage
      if (nextPage === 'setup' && data.snapshot.setupMode) setSetupMode(data.snapshot.setupMode)
      setSnapshot(data.snapshot)
      setPage(nextPage)
      setReady(true)
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [])

  useEffect(() => {
    const doc = frameRef.current?.contentDocument
    if (doc) {
      doc.documentElement.dataset.theme = theme
      doc.documentElement.style.colorScheme = theme
    }
    send({ type: 'lab:set-theme', theme })
  }, [send, theme])

  const onFrameLoad = useCallback(() => {
    const doc = frameRef.current?.contentDocument
    if (doc) {
      doc.documentElement.dataset.theme = theme
      doc.documentElement.style.colorScheme = theme
    }
    setReady(true)
    setAction(`iframe загружен · ${now()}`)
    send({ type: 'lab:set-theme', theme })
    send({ type: 'lab:snapshot-request' })
  }, [send, theme])

  const status = snapshot?.status
  const engineState = status?.state ?? 'off'
  const strategyID = status?.strategyId ?? STRATEGIES[0]?.id ?? ''
  const gameFilter = status?.gameFilter
  const gameFilterPlanted = (item: GameFilterSettings) =>
    gameFilter?.mode === item.mode &&
    gameFilter?.tcpRange === item.tcpRange &&
    gameFilter?.udpRange === item.udpRange
  const connected = snapshot?.link.connected ?? true
  const setupFail = snapshot?.setupFail ?? false
  const uninstallFail = snapshot?.uninstallFail ?? false
  const installed = snapshot?.installed ?? true
  const service = snapshot?.service ?? 'active'
  const serviceSupported = snapshot?.serviceSupported ?? true
  const serviceFail = snapshot?.serviceFail ?? false
  const senawgRunning = snapshot?.senawgRunning ?? false
  const update = snapshot?.update
  const updateStatus = update?.status ?? 'idle'
  const updateNoBuild = update?.status === 'available' && !update.canInstall
  const probe = snapshot?.probe
  const probeStatus = probe?.status ?? 'idle'
  /* Both planted running scenarios report status «running»; the check
     counters tell the 3-of-24 / 5-of-6 one from the 9-of-24 / 2-of-6 one. */
  const probeRunningChecks =
    probeStatus === 'running' && probe?.completed === 3 && probe?.checkCompleted === 5
  /* The «длинный текст» plant is a finished run holding the long-name /
     long-error strategy, so it can be told apart from done-partial. */
  const probeLong =
    probeStatus === 'done' && (probe?.results ?? []).some((item) => item.strategyId === 'long-text')
  const dimensions = SIZE[size]
  const source = platformSrc(page === 'setup' ? SETUP_SRC[setupMode] : PAGE_SRC[page], platform)

  const loadFrame = useCallback((src: string) => {
    frameSeq.current += 1
    setFrame({ key: frameSeq.current, src })
  }, [])

  const showPage = (next: LabPage) => {
    setReady(false)
    setSnapshot(null)
    pageRef.current = next
    setPage(next)
    /* Every window is 520×520 now, the standalone setup window included. */
    setSize('520x520')
    loadFrame(platformSrc(next === 'setup' ? SETUP_SRC[setupMode] : PAGE_SRC[next], platform))
    setAction(next === 'setup' ? 'открыт setup-экран' : 'возврат в приложение')
  }

  const chooseSetupMode = (next: LabSetupMode) => {
    setReady(false)
    setSnapshot(null)
    setSetupMode(next)
    /* The standalone installer and the setup page in the app are the same
       520×520 window. */
    setSize('520x520')
    loadFrame(platformSrc(SETUP_SRC[next], platform))
    setAction(next === 'home' ? 'setup из настроек' : 'setup отдельным окном')
  }

  /* The platform is read once at page load (applyPlatform), so changing it
     reloads the preview on the same screen. */
  const choosePlatform = (next: LabPlatform) => {
    if (next === platform) return
    setPlatform(next)
    setReady(false)
    setSnapshot(null)
    const base = page === 'setup' ? SETUP_SRC[setupMode] : PAGE_SRC[page]
    loadFrame(platformSrc(base, next))
    setAction(`платформа: ${next}`)
  }

  return (
    <div className="lab">
      <aside className="lab-panel" aria-label="Панель управления lab">
        <header className="lab-brand">
          <h1>SenBoost Lab</h1>
          <p>React UI на mock-биндингах · без Wails</p>
        </header>

        <section className="lab-group">
          <h2>Связь с helper</h2>
          <div className="seg" role="group" aria-label="Связь с helper">
            <button
              type="button"
              data-active={connected}
              disabled={!ready}
              onClick={() => run('helper: connected', { type: 'lab:set-link', connected: true })}
            >
              connected
            </button>
            <button
              type="button"
              data-active={!connected}
              disabled={!ready}
              onClick={() => run('helper: lost', { type: 'lab:set-link', connected: false })}
            >
              lost
            </button>
          </div>
        </section>

        <section className="lab-group">
          <h2>Состояние движка</h2>
          <div className="engine-grid" role="group" aria-label="Состояние движка">
            {ENGINE_ACTIONS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={engineState === item.id}
                disabled={!ready}
                onClick={() => run(`engine: ${item.label}`, { type: 'lab:set-engine', state: item.id })}
              >
                {item.label}
              </button>
            ))}
          </div>
        </section>

        <section className="lab-group">
          <h2>Стратегия</h2>
          <select
            className="lab-select"
            value={strategyID}
            disabled={!ready}
            onChange={(event) => run(`strategy: ${event.target.value}`, { type: 'lab:set-strategy', id: event.target.value })}
          >
            {STRATEGIES.map((item) => (
              <option key={item.id} value={item.id}>
                {item.name} · {item.profiles}
              </option>
            ))}
          </select>
          <p className="lab-hint">24 стратегии из internal/strategies/strategies.json</p>
        </section>

        <section className="lab-group">
          <h2>Game Filter</h2>
          <div className="engine-grid gf-grid" role="group" aria-label="Настройки Game Filter">
            {GAME_FILTER_PLANTS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={gameFilterPlanted(item.settings)}
                disabled={!ready}
                onClick={() =>
                  run(`game filter: ${item.label}`, { type: 'lab:set-game-filter', settings: item.settings })
                }
              >
                {item.label}
              </button>
            ))}
          </div>
          <p className="lab-hint">Подставляет режим и диапазоны в обход диалога — для скриншотов строки и окна</p>
        </section>

        <section className="lab-group">
          <h2>Подбор стратегии</h2>
          <div className="engine-grid" role="group" aria-label="Сценарий подбора стратегии">
            {PROBE_ACTIONS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={
                  item.id === 'done-all'
                    ? probeStatus === 'done' && probe?.applied === true
                    : item.id === 'done-partial'
                      ? probeStatus === 'done' && probe?.applied !== true && !probeLong
                      : item.id === 'long'
                        ? probeLong
                        : item.id === 'running-checks'
                          ? probeRunningChecks
                          : item.id === 'running'
                            ? probeStatus === 'running' && !probeRunningChecks
                            : probeStatus === item.id
                }
                disabled={!ready}
                onClick={() => run(`probe: ${item.label}`, { type: 'lab:set-probe', state: item.id })}
              >
                {item.label}
              </button>
            ))}
          </div>
          <p className="lab-hint">
            Start / Cancel в iframe проигрывают прогон по 24 стратегиям: проверки стратегии идут по одной
          </p>
        </section>

        <section className="lab-group">
          <h2>Экран</h2>
          <div className="lab-actions">
            <button type="button" className="lab-button" onClick={() => showPage(page === 'setup' ? 'index' : 'setup')}>
              {page === 'setup' ? '← Вернуться в приложение' : 'Показать setup-экран'}
            </button>
            <button
              type="button"
              className="lab-button"
              disabled={!ready || page !== 'index'}
              title="Запуск установщика при уже открытом приложении: окно остаётся одно"
              onClick={() => {
                setSetupMode('home')
                run('установщик запущен из приложения', { type: 'lab:open-setup' })
              }}
            >
              Запустить установщик
            </button>
            <button
              type="button"
              className="lab-button"
              disabled={!ready}
              onClick={() => run('engine: log', { type: 'lab:add-log' })}
            >
              Добавить строку лога
            </button>
          </div>
          {page === 'setup' ? (
            <div className="seg" role="group" aria-label="Режим запуска setup">
              <button
                type="button"
                data-active={setupMode === 'setup'}
                disabled={!ready}
                onClick={() => chooseSetupMode('setup')}
              >
                Окно установки
              </button>
              <button
                type="button"
                data-active={setupMode === 'home'}
                disabled={!ready}
                onClick={() => chooseSetupMode('home')}
              >
                Из настроек
              </button>
            </div>
          ) : null}
        </section>

        <section className="lab-group">
          <h2>Симуляция</h2>
          <label className="lab-check">
            <input
              type="checkbox"
              checked={senawgRunning}
              disabled={!ready}
              onChange={(event) =>
                run(event.target.checked ? 'SenAWG запущен' : 'SenAWG закрыт', {
                  type: 'lab:set-senawg',
                  enabled: event.target.checked,
                })
              }
            />
            Запущен SenAWG
          </label>
          <label className="lab-check">
            <input
              type="checkbox"
              checked={installed}
              disabled={!ready}
              onChange={(event) =>
                run(event.target.checked ? 'SenBoost отмечен установленным' : 'SenBoost отмечен неустановленным', {
                  type: 'lab:set-installed',
                  installed: event.target.checked,
                })
              }
            />
            SenBoost установлен
          </label>
          <label className="lab-check">
            <input
              type="checkbox"
              checked={setupFail}
              disabled={!ready}
              onChange={(event) =>
                run(`setup error: ${event.target.checked}`, {
                  type: 'lab:set-setup-fail',
                  enabled: event.target.checked,
                })
              }
            />
            Установка завершится ошибкой
          </label>
          <label className="lab-check">
            <input
              type="checkbox"
              checked={uninstallFail}
              disabled={!ready}
              onChange={(event) =>
                run(`uninstall error: ${event.target.checked}`, {
                  type: 'lab:set-uninstall-fail',
                  enabled: event.target.checked,
                })
              }
            />
            Удаление завершится ошибкой
          </label>
        </section>

        <section className="lab-group">
          <h2>Служба</h2>
          <div className="engine-grid gf-grid" role="group" aria-label="Состояние службы SenBoost">
            {SERVICE_ACTIONS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={serviceSupported && service === item.id}
                disabled={!ready}
                onClick={() => run(`служба: ${item.label.toLowerCase()}`, { type: 'lab:set-service', state: item.id })}
              >
                {item.label}
              </button>
            ))}
          </div>
          <label className="lab-check">
            <input
              type="checkbox"
              checked={serviceFail}
              disabled={!ready}
              onChange={(event) =>
                run(`service error: ${event.target.checked}`, {
                  type: 'lab:set-service-fail',
                  enabled: event.target.checked,
                })
              }
            />
            Действие со службой завершится ошибкой
          </label>
          <p className="lab-hint">
            Пять состояний индикатора на «Главной» и строки «Служба» в «Настройках»; переключатель,
            «Удалить службу»/«Установить службу» идут ~300ms, ошибка — как отмена UAC.
            <code>?service=off</code> — как вне Windows (ни значка, ни строки)
          </p>
        </section>

        <section className="lab-group">
          <h2>Обновление</h2>
          <div className="engine-grid" role="group" aria-label="Состояние обновления">
            {UPDATE_ACTIONS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={
                  item.id === 'nobuild' ? updateNoBuild : !updateNoBuild && updateStatus === item.id
                }
                disabled={!ready}
                onClick={() => run(`update: ${item.label}`, { type: 'lab:set-update', state: item.id })}
              >
                {item.label}
              </button>
            ))}
          </div>
        </section>

        <section className="lab-group">
          <h2>Оформление</h2>
          <div className="seg" role="group" aria-label="Тема">
            <button type="button" data-active={theme === 'light'} onClick={() => setTheme('light')}>
              light
            </button>
            <button type="button" data-active={theme === 'dark'} onClick={() => setTheme('dark')}>
              dark
            </button>
          </div>
          <div className="seg" role="group" aria-label="Размер окна">
            <button type="button" data-active={size === '520x520'} onClick={() => setSize('520x520')}>
              520×520
            </button>
            <button type="button" data-active={size === '360x560'} onClick={() => setSize('360x560')}>
              360×560
            </button>
          </div>
          <div className="seg" role="group" aria-label="Платформа">
            {PLATFORM_ACTIONS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={platform === item.id}
                onClick={() => choosePlatform(item.id)}
              >
                {item.label}
              </button>
            ))}
          </div>
          <p className="lab-hint">
            linux — окно без системной шапки: заголовок рисует страница, кнопки пишут вызовы Window в
            window.__senboostLabWindow; размеры окна — клиентские, без внешней рамки
          </p>
        </section>

        <section className="lab-group lab-snapshot" aria-label="Снимок состояния iframe">
          <h2>Снимок iframe</h2>
          <dl>
            <div>
              <dt>экран</dt>
              <dd>{page}</dd>
            </div>
            <div>
              <dt>установлено</dt>
              <dd>{installed ? 'да' : 'нет'}</dd>
            </div>
            <div>
              <dt>служба</dt>
              <dd>{serviceSupported ? SERVICE_SNAPSHOT[service] : 'нет (не Windows)'}</dd>
            </div>
            <div>
              <dt>SenAWG</dt>
              <dd>{senawgRunning ? 'запущен' : 'нет'}</dd>
            </div>
            <div>
              <dt>движок</dt>
              <dd className="lab-state" data-state={engineState}>
                {engineState}
              </dd>
            </div>
            <div>
              <dt>helper</dt>
              <dd>{connected ? 'connected' : 'lost'}</dd>
            </div>
            <div>
              <dt>game filter</dt>
              <dd>
                {gameFilter
                  ? `${gameFilter.mode} · TCP ${gameFilter.tcpRange} · UDP ${gameFilter.udpRange}`
                  : '—'}
              </dd>
            </div>
            <div>
              <dt>стратегия</dt>
              <dd className="mono">{strategyID}</dd>
            </div>
            <div>
              <dt>подбор</dt>
              <dd>
                {probeStatus}
                {probe && probe.total > 0 && probeStatus !== 'idle'
                  ? ` · ${probe.completed} из ${probe.total}`
                  : ''}
                {probeStatus === 'running' && probe && probe.checkTotal > 0
                  ? ` · проверки ${probe.checkCompleted} из ${probe.checkTotal}`
                  : ''}
                {probeStatus === 'done' ? (probe?.applied ? ' · применена' : ' · не применена') : ''}
              </dd>
            </div>
            <div>
              <dt>обновление</dt>
              <dd>
                {updateNoBuild ? 'no build' : updateStatus}
                {update?.latest ? ` · ${update.latest}` : ''}
              </dd>
            </div>
          </dl>
          {status?.error ? <p className="lab-error">{status.error}</p> : null}
          <p className="lab-hint">{action}</p>
          <pre className="lab-logs">{(snapshot?.logs ?? []).slice(-5).join('\n') || 'лог пуст'}</pre>
        </section>
      </aside>

      <main className="lab-preview">
        <div className="lab-stage" style={{ width: dimensions.width, height: dimensions.height }}>
          <iframe
            key={frame.key}
            ref={frameRef}
            title="SenBoost preview"
            src={frame.src}
            width={dimensions.width}
            height={dimensions.height}
            onLoad={onFrameLoad}
          />
        </div>
        <p className="lab-caption">
          {source} · {dimensions.width}×{dimensions.height}
        </p>
      </main>
    </div>
  )
}
