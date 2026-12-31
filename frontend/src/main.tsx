import '@fontsource/be-vietnam-pro/400.css'
import '@fontsource/be-vietnam-pro/600.css'
import '@fontsource/be-vietnam-pro/700.css'
import '@fontsource/playfair-display/700.css'
import './styles.css'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Component, StrictMode, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'
import { ApiError, getGrant, subscribe } from './api'
import { App } from './App'
import { ToastProvider } from './ui'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (count, error) => count < 1 && error instanceof ApiError && error.unknownOutcome,
      staleTime: 5_000,
    },
  },
})
// Never show one account's cached data to the next person on this device.
let userId = getGrant()?.user.id
subscribe(() => {
  const next = getGrant()?.user.id
  if (next !== userId) {
    userId = next
    queryClient.clear()
  }
})

class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  override state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  override render() {
    if (!this.state.failed) return this.props.children
    return (
      <main className="center-page">
        <div className="card">
          <h1>This page hit an error</h1>
          <p>Reload to continue. Everything already sent to the server is safe.</p>
          <button type="button" className="btn btn-primary" onClick={() => location.reload()}>Reload page</button>
        </div>
      </main>
    )
  }
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Boundary>
      <QueryClientProvider client={queryClient}>
        <ToastProvider>
          <BrowserRouter>
            <App />
          </BrowserRouter>
        </ToastProvider>
      </QueryClientProvider>
    </Boundary>
  </StrictMode>,
)
