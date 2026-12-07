import React from 'react'
import ReactDOM from 'react-dom/client'
import HomeScreen from './screens/home'
import SetupScreen from './screens/setup'
import './theme/tokens.css'
import './styles/app.css'

const isSetup = window.location.pathname.endsWith('setup.html')
const root = ReactDOM.createRoot(document.getElementById('root') as HTMLElement)

root.render(<React.StrictMode>{isSetup ? <SetupScreen /> : <HomeScreen />}</React.StrictMode>)
