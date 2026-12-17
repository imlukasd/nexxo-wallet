// nexxo-fp: 8c8c7836
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App.tsx'
import './styles.css'

const root = document.getElementById('root')
if (!root) throw new Error('Missing app root')
createRoot(root).render(<StrictMode><App /></StrictMode>)
