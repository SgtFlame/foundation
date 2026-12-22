import { createContext, useContext } from 'react'

// Whether a node is drawn in a list row that a press opens or selects: one-line
// text is only cut there, since its own press would take the row's (forge 60b)
export const PressedRow = createContext(false)
export const useInPressedRow = () => useContext(PressedRow)
