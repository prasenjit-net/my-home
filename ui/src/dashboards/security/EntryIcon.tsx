import { DoorClosed, DoorOpen, Lock, LockOpen, Radio, Warehouse, type LucideProps } from 'lucide-react'
import type { EntryState } from './securityState'

/** An entry's icon: a lock, the garage, its remotes, or a door, open or
 * shut. */
export default function EntryIcon({ entry, ...props }: { entry: EntryState } & LucideProps) {
  switch (entry.def.kind) {
    case 'gate':
      return entry.open ? <LockOpen {...props} /> : <Lock {...props} />
    case 'garage':
      return <Warehouse {...props} />
    case 'remotes':
      return <Radio {...props} />
    default:
      return entry.open ? <DoorOpen {...props} /> : <DoorClosed {...props} />
  }
}
