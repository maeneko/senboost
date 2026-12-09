/*
 * Dev-only demo data. `?demo=errors` shows the engine error (a notice plus the
 * card in the error state), `?demo=link` the lost helper link, `?demo=setup`
 * the install failure — one realistic state at a time, never all at once.
 *
 * Vite folds `import.meta.env.DEV` to `false` in a production build, so the URL
 * is not even read there and every flag below is a constant `false`.
 */
const demo = import.meta.env.DEV ? new URLSearchParams(window.location.search).get('demo') : null

export const demoLink = demo === 'link'
export const demoEngine = demo === 'errors' || demo === 'engine'
export const demoSetup = demo === 'setup'

/* Human phrase for the demo setup notice; a real failure brings its own text. */
export const DEMO_SETUP_ERROR = 'Установка не началась: права не подтверждены.'
