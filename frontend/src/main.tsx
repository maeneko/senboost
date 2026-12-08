import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import SetupScreen from './screens/setup'
import { applyPlatform } from './lib/platform'
import './theme/tokens.css'
import './styles/app.css'

// Before the first frame: the macOS window has a hidden-inset title bar, and the
// reserved space for the traffic lights is chosen in CSS from this attribute.
applyPlatform()

const isSetup = window.location.pathname.endsWith('setup.html')
const root = ReactDOM.createRoot(document.getElementById('root') as HTMLElement)

// setup.html keeps its own window and screen; the main window is the app shell
// with «Главная» and «Настройки».
root.render(<React.StrictMode>{isSetup ? <SetupScreen /> : <App />}</React.StrictMode>)
