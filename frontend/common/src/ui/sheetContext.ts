// The sheet a phone's mui.actions opens: what is in it and opens something
// of its own (the emoji picker) closes it once it is done.

import { createContext, useContext } from 'react'

export const SheetContext = createContext<(() => void) | undefined>(undefined)

export const useSheetClose = () => useContext(SheetContext)
