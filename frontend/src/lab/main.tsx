import React from 'react'
import ReactDOM from 'react-dom/client'
import LabPanel from './panel'
import './panel.css'

const root = document.getElementById('root')
if (!root) throw new Error('lab: #root is missing')

ReactDOM.createRoot(root).render(
  <React.StrictMode>
    <LabPanel />
  </React.StrictMode>,
)
