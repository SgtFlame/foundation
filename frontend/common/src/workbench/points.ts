// Extension points owned by the workbench

import type { ComponentType } from 'react'
import type { EditorRegistry } from '../pages/workbench/EditorRegistry.ts'
import { defineExtensionPoint, type Contribution } from './extensions/index.ts'

export type BorderLocation = 'left' | 'right' | 'top' | 'bottom'

// A tab in one of the workbench's borders, collapsed until clicked
export interface BorderTabContribution extends Contribution {
  name: string
  helpText?: string
  location: BorderLocation
  size?: number // the border's size when open, in pixels; the largest of its tabs wins
  component: ComponentType // usually lazy(() => import(...)), so discovery stays light
}

export const borderTabs = defineExtensionPoint<BorderTabContribution>(
  'workbench.borderTab',
  'Tabs in the workbench borders, such as DevTools and Settings',
)

// What an editor tab edits: the object EditorRegistry.edit was given. An
// object may set its own tab text (name) and tab hover text (helpText).
export interface EditableObject {
  readonly kind: string // the workbench.editor contribution that edits it
  readonly id: string
  readonly name?: string
  readonly helpText?: string
}

export interface EditorProps<T extends EditableObject = EditableObject> {
  object: T
  registry: EditorRegistry // for editors that open other editors
  tabId: string // `<kind>:<id>`, e.g. for useWorkbenchSubject
}

// The editor for one kind of object; the contribution's id is the kind
export interface EditorContribution extends Contribution {
  name: string // e.g. 'Markdown'; a tab whose object has no name is '<name> <id>'
  // Usually lazy(() => import(...)). Typed for any object; the host passes
  // the tab's object, of the contribution's kind.
  component: ComponentType<EditorProps<never>>
  // Its tabs reopen after a reload, from the object saved in the tab; set it
  // only when the object is plain data (app tabs are)
  restorable?: boolean
}

export const editors = defineExtensionPoint<EditorContribution>(
  'workbench.editor',
  'Editors for the kinds of object a workbench tab can edit, such as Markdown and Chat',
)

// What a side view or a command gets: the registry, to open editors
export interface WorkbenchContext {
  registry: EditorRegistry
}

// What a side view gets: collapsed is true while a collapsible view is
// narrowed to its icons
export interface SideViewProps extends WorkbenchContext {
  collapsed?: boolean
}

// A view in the workbench's left side bar, chosen from its vertical tabs
// (an activity bar); clicking the open view's tab hides the side bar
export interface SideViewContribution extends Contribution {
  title: string
  icon: ComponentType<{ fontSize?: 'small' | 'medium' }>
  width?: number // the side bar's width when this view is open, in pixels
  collapsible?: boolean // a chevron narrows the view to its own width, with collapsed set
  component: ComponentType<SideViewProps> // usually lazy(() => import(...))
}

export const sideViews = defineExtensionPoint<SideViewContribution>(
  'workbench.sideView',
  'Views in the left side bar, such as Editors and Chronicles',
)

// A small item at the foot of the side bar, above the notification bell
// (forge 47c-4: Time tracking's running timer). It draws nothing when it
// has nothing to show, and stays narrow: the side bar is 48 px wide.
export interface SideBarItemContribution extends Contribution {
  component: ComponentType<{ registry: EditorRegistry }> // usually lazy(() => import(...))
}

export const sideBarItems = defineExtensionPoint<SideBarItemContribution>(
  'workbench.sideBarItem',
  'Small items at the foot of the side bar, such as a running timer',
)

// A command, such as opening an editor. A command with a section is listed
// in the Editors side view under that section.
export interface CommandContribution extends Contribution {
  title: string
  icon?: ComponentType<{ fontSize?: 'small' | 'medium' }>
  section?: string // e.g. 'AgentOS', 'Knowledge'
  run: (ctx: WorkbenchContext) => void
}

export const commands = defineExtensionPoint<CommandContribution>(
  'workbench.command',
  'Commands, such as opening an editor; those with a section are listed in the Editors side view',
)

// Opens a subject of one type in its editor, at a place inside it (forge
// 06g): the id is the subject type ('app', 'prefab', 'graph', 'entity'),
// at the link's query, such as { node: 'root/save' }. workbench: links
// (links.ts) and the workbench.open tool use it.
export interface SubjectOpenerContribution extends Contribution {
  open: (registry: EditorRegistry, id: string, at: Record<string, string>) => void | Promise<void>
}

export const subjectOpeners = defineExtensionPoint<SubjectOpenerContribution>(
  'workbench.subjectOpener',
  'Opens a subject type, such as a Forge app or prefab, in its editor from a workbench: link',
)
