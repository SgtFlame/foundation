import { Box, CircularProgress, Typography } from '@mui/material'
import { lazy, Suspense, type ComponentType } from 'react'
import Drawn from '../../logging/Drawn.tsx'
import { parseKind, type AppEditorObject } from '../../ui/AppEditorObject.ts'
import { useInstalledApps } from '../../ui/editorKinds.ts'
import { pageElsewhere } from '../../ui/pageElsewhere.ts'
import TabBoundary from '../../workbench/TabBoundary.tsx'
import { useContributions } from '../../workbench/extensions/index.ts'
import { editors, type EditableObject, type EditorProps } from '../../workbench/points.ts'
import type { EditorRegistry } from './EditorRegistry.ts'

const AppHost = lazy(() => import('../../ui/AppHost.tsx'))

// Renders the workbench.editor contribution for a tab's object
function EditorHost({ object, registry, tabId }: { object: EditableObject; registry: EditorRegistry; tabId: string }) {
  const editor = useContributions(editors).find((c) => c.id === object.kind)
  const { apps, loaded } = useInstalledApps()
  // A page of another tenant's app needs no editor of the person's own
  const page = pageElsewhere(object as AppEditorObject)
  if (!editor && !page) {
    const app = object.kind.startsWith('app:') ? parseKind(object.kind).app : ''
    return (
      <Box sx={{ p: 2 }}>
        <Typography color="text.secondary">
          {app && loaded && !apps.some((a) => a.id === app) ? `The app ${app} is not installed in this tenant.` : `No editor is available for ${object.kind}.`}
        </Typography>
      </Box>
    )
  }
  const Component = (page ? AppHost : editor!.component) as ComponentType<EditorProps<EditableObject> & { page?: string }>
  return (
    <TabBoundary name={editor?.name ?? object.name ?? object.kind}>
      <Suspense
        fallback={
          <Box sx={{ display: 'flex', justifyContent: 'center', p: 2 }}>
            <CircularProgress size={24} />
          </Box>
        }
      >
        <Component object={object} registry={registry} tabId={tabId} {...(page ? { page } : {})} />
        {/* an app's page says itself when it is drawn */}
        {!object.kind.startsWith('app:') && <Drawn id={tabId} />}
      </Suspense>
    </TabBoundary>
  )
}

export default EditorHost
