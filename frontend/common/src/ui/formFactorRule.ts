// The rule deciding a window's form factor (forge 87a-1), kept apart from
// the browser so `yarn test` runs it.

export type FormFactor = 'phone' | 'tablet' | 'desktop'

// The widths below which a window is a phone, and a touch window a tablet
export const PHONE_MAX_WIDTH = 600
export const TABLET_MAX_WIDTH = 1024

// formFactorOf decides the form factor of a window width wide whose
// pointer is coarse or not.
export function formFactorOf(width: number, coarse: boolean): FormFactor {
  if (width < PHONE_MAX_WIDTH) return 'phone'
  if (coarse && width < TABLET_MAX_WIDTH) return 'tablet'
  return 'desktop'
}
