// A settings section, or one item of a list in it, in a tab of its own
// (forge 89f, documentation/Configuration.md)

import { useState } from 'react'
import { Box, CircularProgress, Typography } from '@mui/material'
import { useChangeable } from '../../settings/access.ts'
import { configuration } from '../../settings/points.ts'
import { getAt, type Schema } from '../../settings/schema.ts'
import SectionPanel from '../../tabs/settings/SectionPanel.tsx'
import { useWorkbenchSubject } from '../../workbench/context/WorkbenchContext.ts'
import { useContributions } from '../../workbench/extensions/index.ts'
import type { EditorProps } from '../../workbench/points.ts'
import { ItemEditor } from './ItemEditor.tsx'
import { scopeNames, type SettingsObject } from './SettingsObject.ts'

function SettingsEditor({ object, registry, tabId }: EditorProps<SettingsObject>) {
  const sections = useContributions(configuration)
  const section = sections.find((s) => s.id === object.section)
  const { loaded, schemaOf } = useChangeable()
  const [dirty, setDirty] = useState(false)
  useWorkbenchSubject(tabId, { type: 'settings', id: object.id, label: object.name, summary: `${object.helpText}, the ${scopeNames[object.scope]} level` }, { dirty })

  // a tab reopened after a reload is there before the server's sections
  // and before what the user may do
  if (!loaded || !section) {
    const missing = loaded && sections.some((s) => s.server)
    return <Box sx={{ p: 3 }}>{missing ? <Typography color="text.secondary">These settings are not available.</Typography> : <CircularProgress size={24} />}</Box>
  }
  const schema = schemaOf(section, object.scope)
  const allowed = schema && (object.list === undefined || schemaHas(schema, object.list))
  return (
    <Box sx={{ height: '100%', overflow: 'auto', bgcolor: 'background.default' }}>
      <Box sx={{ maxWidth: 960, mx: 'auto', px: { xs: 1.5, sm: 3 }, pt: 1, pb: 3 }}>
        {!allowed ? (
          <Typography color="text.secondary">You may not change these settings at the {scopeNames[object.scope]} level.</Typography>
        ) : object.list === undefined ? (
          <SectionPanel section={section} shown={schema} scope={object.scope} open={(o) => registry.edit(o)} page onDirty={setDirty} />
        ) : (
          <ItemEditor section={section} object={object} list={object.list} registry={registry} tabId={tabId} onDirty={setDirty} />
        )}
      </Box>
    </Box>
  )
}

// Whether the schema still has the list at path
function schemaHas(schema: Schema, path: string): boolean {
  return getAt(schema, `properties.${path.split('.').join('.properties.')}`) !== undefined
}

export default SettingsEditor
