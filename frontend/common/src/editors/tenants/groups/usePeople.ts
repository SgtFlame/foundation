import { useEffect, useState } from 'react'
import { agentsFor, peopleFor, type Person } from '../../../components/share/grants.ts'

// The tenant's members, and its agents where they can be read (the tenant
// signed in to), read again whenever changed is another value: a live
// query's data, which is sent again on every change of membership or roles
export function usePeople(tenant: string, changed: unknown): Person[] {
  const [people, setPeople] = useState<Person[]>([])
  useEffect(() => {
    let current = true
    void Promise.allSettled([peopleFor(`tenant:${tenant}`, tenant), agentsFor(`tenant:${tenant}`)]).then(([p, a]) => {
      if (current) setPeople([...(p.status === 'fulfilled' ? p.value : []), ...(a.status === 'fulfilled' ? a.value : [])])
    })
    return () => {
      current = false
    }
  }, [tenant, changed])
  return people
}
