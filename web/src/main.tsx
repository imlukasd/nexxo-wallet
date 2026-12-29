// nexxo-fp: 8c8c7836
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App.tsx'
import './styles/base.css'
import './styles/shell.css'
import './styles/hero.css'
import './styles/board.css'
import './styles/activity.css'
import './styles/dialog.css'
import './styles/transfer.css'
import './styles/receipt.css'
import './styles/access.css'

const root = document.getElementById('root')
if (!root) throw new Error('Missing app root')
createRoot(root).render(<StrictMode><App /></StrictMode>)
