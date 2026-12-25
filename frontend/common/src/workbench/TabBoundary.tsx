import { Alert, Button } from '@mui/material'
import { Component, type ErrorInfo, type ReactNode } from 'react'
import { log } from '../logging/index.ts'
import { notLoaded } from '../maintenance/staleBuild.ts'

// Keeps a tab that fails to itself, says why, and logs it, which flexlayout's
// own boundary does not (forge 099-054). A file that did not load, mostly
// because the server has a newer build, comes with a reload: React keeps a
// failed lazy() for good, so trying again without one cannot help.
class TabBoundary extends Component<{ name: string; children: ReactNode }, { error?: Error }> {
  state: { error?: Error } = {}

  static getDerivedStateFromError(error: unknown) {
    return { error: error instanceof Error ? error : new Error(String(error)) }
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    log.In('workbench').Tags('tab').fromError(error).With('tab', this.props.name, 'components', info.componentStack?.slice(0, 1000)).error('%s failed', this.props.name)
  }

  render() {
    const { error } = this.state
    if (!error) return this.props.children
    const missing = notLoaded(error.message)
    return (
      <Alert
        severity="error"
        sx={{ m: 2 }}
        action={
          <Button color="inherit" size="small" onClick={() => (missing ? window.location.reload() : this.setState({ error: undefined }))}>
            {missing ? 'Reload' : 'Try again'}
          </Button>
        }
      >
        {missing ? `${this.props.name} could not be loaded. There may be a newer version than the one this page was opened with. Copy anything unsaved, then reload.` : `${this.props.name} failed: ${error.message}`}
      </Alert>
    )
  }
}

export default TabBoundary
