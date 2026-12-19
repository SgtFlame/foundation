import { useState } from 'react'
import { useNavigate } from 'react-router'
import { Avatar, Divider, ListItemIcon, ListItemText, ListSubheader, Menu, MenuItem } from '@mui/material'
import CheckIcon from '@mui/icons-material/Check'
import LogoutIcon from '@mui/icons-material/Logout'
import ManageAccountsIcon from '@mui/icons-material/ManageAccounts'
import PersonIcon from '@mui/icons-material/Person'
import { session, useSession } from './session.ts'
import { AccountObject } from '../editors/account/AccountObject.ts'
import type { EditorRegistry } from '../pages/workbench/EditorRegistry.ts'
import { log } from '../logging/Logger.ts'
import { MenuButton } from '../workbench/MenuButton.tsx'
import { useStatusMenu } from '../people/StatusMenu.tsx'
import { WithStatus } from '../people/StatusDot.tsx'
import { EntityProfile, useAvailability, useMyProfile, usePeopleSync } from '../people/usePeople.ts'
import { fileUrl } from '../services/Records.ts'

const menuLog = log.In('identity').Tags('menu')

function initials(name: string): string {
  const parts = name.trim().split(/\s+/)
  return ((parts[0]?.[0] ?? '') + (parts.length > 1 ? parts[parts.length - 1][0] : '')).toUpperCase() || '?'
}

// The account button at the bottom of the main menu: who is signed in, the
// tenant switcher, the account page and signing out. In single-user mode it
// offers setting up accounts. With the People app (forge 26l-3a) it shows
// the person's status dot and picture and sets their status.
function AccountMenu({ registry, collapsed }: { registry: EditorRegistry; collapsed?: boolean }) {
  const s = useSession()
  const navigate = useNavigate()
  const [anchor, setAnchor] = useState<HTMLElement | null>(null)
  const close = () => setAnchor(null)
  const account = s.account
  const tenant = account?.tenants.find((t) => t.id === account.tenantId)
  const me = account?.user.id ?? ''
  usePeopleSync()
  const { profile } = useMyProfile()
  const mine = useAvailability(me ? [me] : [])[me]
  const status = useStatusMenu(close)
  const title = account ? `${account.user.displayName} · ${tenant?.name ?? 'no tenant'}${mine ? ` · ${mine.label}` : ''}` : 'Single-user mode'
  const picture = profile?.avatar?.id ? fileUrl(EntityProfile, me, 'avatar', profile.avatar.id) : undefined

  const switchTo = async (tenantId: string) => {
    close()
    if (tenantId === account?.tenantId) return
    try {
      await session.switchTenant(tenantId)
    } catch (err) {
      menuLog.fromError(err).error('cannot switch tenants')
    }
  }

  return (
    <>
      <MenuButton guide="account-menu" name={`Account: ${title}`} label={account?.user.displayName ?? 'Single-user mode'} tooltip={title} popup="menu" collapsed={collapsed} onClick={(e) => setAnchor(e.currentTarget)}>
        {account ? (
          <WithStatus state={mine?.state} label={mine?.label}>
            <Avatar src={picture} sx={{ width: 26, height: 26, fontSize: 12 }}>{initials(account.user.displayName)}</Avatar>
          </WithStatus>
        ) : (
          <PersonIcon />
        )}
      </MenuButton>
      <Menu anchorEl={anchor} open={!!anchor} onClose={close} anchorOrigin={{ vertical: 'top', horizontal: 'right' }} transformOrigin={{ vertical: 'bottom', horizontal: 'left' }}>
        {account ? (
          [
            <ListSubheader key="who" sx={{ lineHeight: 2.5 }}>
              {account.user.displayName} ({account.user.username})
            </ListSubheader>,
            ...status.items,
            <ListSubheader key="tenants" sx={{ lineHeight: 2, fontSize: 11 }}>
              Tenants
            </ListSubheader>,
            ...account.tenants.map((t) => (
              <MenuItem key={t.id} onClick={() => void switchTo(t.id)} selected={t.id === account.tenantId}>
                <ListItemIcon>{t.id === account.tenantId && <CheckIcon fontSize="small" />}</ListItemIcon>
                <ListItemText>{t.name}</ListItemText>
              </MenuItem>
            )),
            <Divider key="d" />,
            <MenuItem key="account" onClick={() => { close(); registry.edit(new AccountObject()) }}>
              <ListItemIcon><ManageAccountsIcon fontSize="small" /></ListItemIcon>
              <ListItemText>Account…</ListItemText>
            </MenuItem>,
            <MenuItem key="out" onClick={() => { close(); void session.logout() }}>
              <ListItemIcon><LogoutIcon fontSize="small" /></ListItemIcon>
              <ListItemText>Sign out</ListItemText>
            </MenuItem>,
          ]
        ) : (
          [
            <ListSubheader key="who" sx={{ lineHeight: 2.5 }}>
              Single-user mode: no sign-in
            </ListSubheader>,
            <MenuItem key="setup" onClick={() => { close(); navigate('/setup?next=/workbench') }}>
              <ListItemIcon><ManageAccountsIcon fontSize="small" /></ListItemIcon>
              <ListItemText>Set up accounts…</ListItemText>
            </MenuItem>,
          ]
        )}
      </Menu>
      {status.dialogs}
    </>
  )
}

export default AccountMenu
