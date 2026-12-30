import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import { ServiceStatus } from './service-status'
import './styles.css'

const storedTheme = (() => {
  try {
    return window.localStorage.getItem('ai-service-status-theme')
  } catch {
    return null
  }
})()

const initialTheme =
  storedTheme === 'dark' || storedTheme === 'light'
    ? storedTheme
    : window.matchMedia('(prefers-color-scheme: dark)').matches
      ? 'dark'
      : 'light'

document.documentElement.setAttribute('data-theme', initialTheme)
document.documentElement.classList.toggle('dark', initialTheme === 'dark')

const queryClient = new QueryClient()
const rootElement = document.getElementById('root')

if (!rootElement) throw new Error('Missing #root element')

createRoot(rootElement).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ServiceStatus initialTheme={initialTheme} />
    </QueryClientProvider>
  </StrictMode>
)
