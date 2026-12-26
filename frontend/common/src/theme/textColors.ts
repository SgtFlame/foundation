// What the theme's typography needs for a colour named by its palette path,
// such as color="text.secondary". MUI 9 takes only names of its own there
// (textSecondary) and leaves out any other without a word, so secondary text
// was as bright as the rest; every app's theme spreads this in (forge
// 099-067). Quieter text is a share of the colour around it, not the
// palette's, so it is read on any background.
import type { Components, Theme } from '@mui/material'

const palettes = ['primary', 'secondary', 'error', 'warning', 'info', 'success'] as const
const shades = ['main', 'light', 'dark'] as const
const share = (percent: number) => ({ color: `color-mix(in srgb, currentColor ${percent}%, transparent)` })

export const textColors: Components<Theme> = {
  MuiTypography: {
    variants: [
      { props: { color: 'text.secondary' }, style: share(70) },
      { props: { color: 'text.disabled' }, style: share(50) },
      ...palettes.flatMap((name) =>
        shades.map((shade) => ({
          props: { color: `${name}.${shade}` },
          style: ({ theme }: { theme: Theme }) => ({ color: (theme.vars ?? theme).palette[name][shade] }),
        })),
      ),
    ],
  },
}
