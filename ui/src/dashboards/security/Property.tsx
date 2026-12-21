import { memo, useMemo, type KeyboardEvent } from 'react'
import EntryIcon from './EntryIcon'
import { mix, rgb, seeded, type RGB, type SkyColours } from '../scene/sky'
import { pine, pineSnow } from '../scene/trees'
import { toneColour, type EntryState, type Mode } from './securityState'
import { cameras, FENCE, FRONT_DOOR, GARAGE, GATE, GROUND, HOUSE, PORCH, VIEW, type CameraDef } from './site'

export interface PropertyProps {
  entries: EntryState[]
  /** What the dome shows: the alarm's mode, offline, or nothing while
   * disarmed. */
  dome: Exclude<Mode, 'disarmed'> | 'offline' | undefined
  sky: SkyColours
  /** 0 by day to 1 at night. */
  night: number
  snowCover: boolean
  /** Whether anyone is in, to light the windows. */
  occupied: boolean
  /** Cameras that saw something in the last minutes. */
  active: Set<string>
  selected: string | undefined
  labels: boolean
  still: boolean
  onEntry: (id: string) => void
  onCamera: (id: string) => void
}

/** The dome's colour for each mode. */
const domeColour: Record<NonNullable<PropertyProps['dome']>, RGB> = {
  home: [120, 205, 255],
  night: [150, 150, 255],
  away: [110, 170, 255],
  arming: [150, 180, 255],
  pending: [255, 184, 84],
  triggered: [255, 78, 78],
  offline: [150, 156, 170],
}

const press = (run: () => void) => ({
  role: 'button',
  tabIndex: 0,
  onClick: run,
  onKeyDown: (event: KeyboardEvent) => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      run()
    }
  },
})

/**
 * The property from the street: the gate and driveway, the garage, the house
 * and its porch, and the backyard, under the sky. Each camera's view is a
 * faint cone that brightens when it sees something; each lock, door and
 * window carries a marker in its tone. When the alarm is set, a dome stands
 * over it all, in the alarm's colour.
 */
function Property({ entries, dome: shown, sky, night, snowCover, occupied, active, selected, labels, still, onEntry, onCamera }: PropertyProps) {
  const day = sky.light
  const palette = useMemo(() => {
    const tint = (colour: RGB, amount = 0.18) => mix(colour, sky.horizon, amount * day)
    return {
      frame: tint(mix([22, 26, 42], [70, 68, 70], day)),
      siding: tint(mix([30, 34, 52], [146, 134, 118], day)),
      trim: tint(mix([40, 46, 66], [196, 190, 178], day)),
      roof: tint(mix([18, 20, 32], [64, 62, 72], day)),
      glass: mix([16, 22, 40], [120, 150, 180], day),
      ground: snowCover ? mix([44, 52, 82], [220, 228, 240], day) : mix([12, 18, 22], [74, 98, 60], day),
      drive: snowCover ? mix([56, 62, 90], [210, 214, 224], day) : mix([22, 24, 30], [120, 116, 108], day),
      far: mix(mix([10, 14, 28], [96, 116, 104], day), sky.horizon, 0.3),
      tree: snowCover ? mix([12, 20, 30], [40, 66, 58], day) : mix([8, 14, 18], [34, 62, 44], day),
      snow: mix([150, 166, 206], [244, 248, 255], day),
      metal: mix([30, 34, 46], [84, 88, 96], day),
    }
  }, [sky.horizon, day, snowCover])
  const far = useMemo(() => {
    const random = seeded(41)
    const trees: [number, number][] = []
    for (let x = -600; x < 2200; x += 24 + random() * 30) trees.push([x, 40 + random() * 56])
    return trees
  }, [])
  const byId = new Map(entries.map((entry) => [entry.def.id, entry]))
  const dome = shown ? domeColour[shown] : undefined
  // Windows glow when someone is in after dark; away, the house is dark.
  const lit = occupied && shown !== 'away' ? night : 0
  const warm: RGB = [255, 196, 120]

  return (
    <svg className="security-property" viewBox={`${VIEW.x} ${VIEW.y} ${VIEW.w} ${VIEW.h}`} preserveAspectRatio="xMidYMax meet" role="group" aria-label="The property">
      <defs>
        <linearGradient id="security-ground" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={rgb(palette.ground)} />
          <stop offset="0.35" stopColor={rgb(mix(palette.ground, [0, 0, 0], 0.35))} />
          <stop offset="1" stopColor={rgb(mix(palette.ground, [0, 0, 0], 0.7))} />
        </linearGradient>
        <linearGradient id="security-cone" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="white" stopOpacity="0.9" />
          <stop offset="1" stopColor="white" stopOpacity="0" />
        </linearGradient>
        <mask id="security-cone-mask" maskContentUnits="objectBoundingBox">
          <rect width="1" height="1" fill="url(#security-cone)" />
        </mask>
        <radialGradient id="security-window">
          <stop offset="0" stopColor={rgb(warm)} stopOpacity="1" />
          <stop offset="1" stopColor={rgb(mix(warm, [255, 140, 60], 0.4))} stopOpacity="0.75" />
        </radialGradient>
        {dome && (
          <radialGradient id="security-dome-fill" cx="0.5" cy="1" r="1" fx="0.5" fy="1">
            <stop offset="0" stopColor={rgb(dome)} stopOpacity="0" />
            <stop offset="0.75" stopColor={rgb(dome)} stopOpacity="0.05" />
            <stop offset="1" stopColor={rgb(dome)} stopOpacity="0.22" />
          </radialGradient>
        )}
      </defs>

      {/* Far hills and woods, then the ground and the driveway. */}
      <path
        d={`M -600 ${GROUND - 50} C -100 ${GROUND - 130} 300 ${GROUND - 80} 700 ${GROUND - 110} S 1400 ${GROUND - 150} 2200 ${GROUND - 90} L 2200 ${GROUND} L -600 ${GROUND} Z`}
        fill={rgb(palette.far)}
      />
      <path d={far.map(([x, h]) => pine(x, GROUND - 26, h, h * 0.5)).join('')} fill={rgb(mix(palette.far, [0, 0, 0], 0.35))} />
      <rect x={-2000} y={GROUND - 4} width={5600} height={2000} fill="url(#security-ground)" />
      <path d={`M ${GATE.left} ${GROUND} L ${GARAGE.door.right + 20} ${GROUND} L ${GARAGE.door.right + 120} 900 L ${GATE.left - 120} 900 Z`} fill={rgb(palette.drive)} opacity={0.75} />
      <path d={`M ${FRONT_DOOR.left - 6} ${GROUND} L ${FRONT_DOOR.right + 6} ${GROUND} L ${FRONT_DOOR.right + 40} 900 L ${FRONT_DOOR.left - 40} 900 Z`} fill={rgb(palette.drive)} opacity={0.55} />

      {/* Camera views, behind the buildings' fronts. */}
      {cameras.map((camera) => (
        <Cone key={camera.id} camera={camera} night={night} active={active.has(camera.id)} still={still} />
      ))}

      <Gate palette={palette} snowCover={snowCover} />
      <Garage palette={palette} snowCover={snowCover} entry={byId.get('garage')} />
      <HouseBody palette={palette} snowCover={snowCover} lit={lit} entries={byId} />
      <Porch palette={palette} snowCover={snowCover} lit={lit} entry={byId.get('backdoor')} />
      <Fence palette={palette} />

      {/* Trees at either end, in front. */}
      <path d={pine(10, GROUND + 18, 360, 170) + pine(1590, GROUND + 22, 330, 160)} fill={rgb(mix(palette.tree, [0, 0, 0], 0.3))} />
      {snowCover && <path d={pineSnow(10, GROUND + 18, 360, 170) + pineSnow(1590, GROUND + 22, 330, 160)} fill={rgb(palette.snow)} opacity={0.85} />}

      {/* The cameras themselves, pressable. */}
      {cameras.map((camera) => (
        <g key={camera.id} className="security-camera" data-active={active.has(camera.id)} {...press(() => onCamera(camera.id))} aria-label={`Watch ${camera.name}`}>
          <circle cx={camera.mount[0]} cy={camera.mount[1]} r={26} className="security-hit" />
          <rect x={camera.mount[0] - 11} y={camera.mount[1] - 8} width={22} height={16} rx={5} fill={rgb(mix(palette.metal, [255, 255, 255], 0.25))} />
          <circle cx={camera.mount[0]} cy={camera.mount[1]} r={4} className="security-camera-eye" />
        </g>
      ))}

      {shown && dome && <Dome colour={dome} level={shown} still={still} />}

      {entries.map((entry) => (
        <Marker key={entry.def.id} entry={entry} selected={selected === entry.def.id} labels={labels} onPress={() => onEntry(entry.def.id)} />
      ))}
    </svg>
  )
}

export default memo(Property)

type Palette = Record<'frame' | 'siding' | 'trim' | 'roof' | 'glass' | 'ground' | 'drive' | 'far' | 'tree' | 'snow' | 'metal', RGB>

function Cone({ camera, night, active, still }: { camera: CameraDef; night: number; active: boolean; still: boolean }) {
  const [[x1, y1], [x2, y2]] = camera.cone
  const [mx, my] = camera.mount
  // Infrared green after dark, faint white by day, amber while it sees
  // something.
  let colour = 'rgb(255 255 255)'
  if (active) colour = 'rgb(255 196 110)'
  else if (night > 0.5) colour = 'rgb(170 255 200)'
  const strength = active ? 1 : 0.35 + night * 0.4
  return (
    <g className="security-cone" data-active={active} data-still={still} style={{ opacity: strength }}>
      <path d={`M ${mx} ${my} L ${x1} ${y1} L ${x2} ${y2} Z`} fill={colour} opacity={active ? 0.55 : 0.32} mask="url(#security-cone-mask)" />
      <path d={`M ${x1} ${y1} L ${mx} ${my} L ${x2} ${y2}`} fill="none" stroke={colour} strokeOpacity={0.35} strokeWidth={1.5} strokeDasharray="6 8" />
    </g>
  )
}

function Dome({ colour, level, still }: { colour: RGB; level: NonNullable<PropertyProps['dome']>; still: boolean }) {
  const d = `M 20 ${GROUND} A 780 640 0 0 1 1580 ${GROUND}`
  return (
    <g className="security-dome" data-level={level} data-still={still} aria-hidden>
      <path d={`${d} Z`} fill="url(#security-dome-fill)" stroke="none" />
      <path d={d} fill="none" stroke={rgb(colour, 0.22)} strokeWidth={16} strokeDasharray={level === 'offline' ? '18 22' : undefined} />
      <path className="security-dome-edge" d={d} pathLength={1000} fill="none" stroke={rgb(colour, 0.9)} strokeWidth={3} strokeDasharray={level === 'offline' ? '18 22' : undefined} />
      {(level === 'away' || level === 'night' || level === 'home') && !still && (
        <path className="security-dome-sweep" d={d} pathLength={1000} fill="none" stroke={rgb(mix(colour, [255, 255, 255], 0.6))} strokeWidth={5} strokeLinecap="round" />
      )}
    </g>
  )
}

function Marker({ entry, selected, labels, onPress }: { entry: EntryState; selected: boolean; labels: boolean; onPress: () => void }) {
  const [x, y] = entry.def.at
  const colour = rgb(toneColour[entry.tone])
  // A closed window is a quiet dot; anything else, a full marker.
  const quiet = entry.def.kind === 'window' && !entry.open && entry.tone !== 'off' && !selected
  const showLabel = selected || (labels && (entry.def.kind !== 'window' || entry.open))
  const label = entry.def.kind === 'remotes' ? entry.text : `${entry.def.short} · ${entry.text}`
  const width = label.length * 8.6 + 26
  return (
    <g className="security-marker" data-tone={entry.tone} data-selected={selected} {...press(onPress)} aria-label={`${entry.def.name}: ${entry.text}`}>
      <circle cx={x} cy={y} r={28} className="security-hit" />
      {quiet ? (
        <circle cx={x} cy={y} r={7} fill={colour} stroke="rgb(0 0 0 / 0.4)" strokeWidth={2} />
      ) : (
        <>
          {(entry.tone === 'warn' || entry.tone === 'alert') && <circle cx={x} cy={y} r={20} className="security-marker-ring" stroke={colour} />}
          <circle cx={x} cy={y} r={19} fill="rgb(8 12 28 / 0.78)" stroke={colour} strokeWidth={2.5} />
          <EntryIcon entry={entry} x={x - 10} y={y - 10} width={20} height={20} color={colour} strokeWidth={2.2} aria-hidden />
        </>
      )}
      {showLabel && (
        <g className="security-label">
          <rect x={x - width / 2} y={y + 26} width={width} height={28} rx={14} />
          <text x={x} y={y + 45} textAnchor="middle">
            {label}
          </text>
        </g>
      )}
    </g>
  )
}

function Gate({ palette, snowCover }: { palette: Palette; snowCover: boolean }) {
  const { left, right, top } = GATE
  const bars = []
  for (let x = left + 14; x < right - 6; x += 16) bars.push(x)
  const metal = rgb(palette.metal)
  return (
    <g>
      <rect x={left - 14} y={top - 26} width={18} height={GROUND - top + 26} fill={rgb(palette.frame)} />
      <rect x={right - 4} y={top - 26} width={18} height={GROUND - top + 26} fill={rgb(palette.frame)} />
      {snowCover && <rect x={left - 16} y={top - 32} width={22} height={7} rx={3} fill={rgb(palette.snow)} />}
      {snowCover && <rect x={right - 6} y={top - 32} width={22} height={7} rx={3} fill={rgb(palette.snow)} />}
      <rect x={left + 4} y={top} width={right - left - 8} height={6} fill={metal} />
      <rect x={left + 4} y={GROUND - 14} width={right - left - 8} height={6} fill={metal} />
      {bars.map((x) => (
        <rect key={x} x={x} y={top} width={4} height={GROUND - top - 8} fill={metal} />
      ))}
    </g>
  )
}

function Garage({ palette, snowCover, entry }: { palette: Palette; snowCover: boolean; entry: EntryState | undefined }) {
  const { left, right, top, door } = GARAGE
  const state = entry?.entity?.state
  // How much of the door is rolled up.
  const raised = state === 'open' ? 0.82 : state === 'opening' || state === 'closing' ? 0.45 : 0
  const height = GROUND - door.top
  const panels = []
  for (let y = door.top + raised * height; y < GROUND - 4; y += 24) panels.push(y)
  return (
    <g>
      <rect x={left} y={top} width={right - left} height={GROUND - top} fill={rgb(palette.siding)} />
      <path d={`M ${left - 22} ${top + 4} L ${left + 40} ${top - 34} L ${right} ${top - 34} L ${right} ${top + 4} Z`} fill={rgb(palette.roof)} />
      {snowCover && <path d={`M ${left - 24} ${top} L ${left + 38} ${top - 38} L ${right} ${top - 38} L ${right} ${top - 30} L ${left + 42} ${top - 30} Z`} fill={rgb(palette.snow)} />}
      <rect x={door.left - 8} y={door.top - 8} width={door.right - door.left + 16} height={GROUND - door.top + 8} fill={rgb(palette.trim)} />
      <rect x={door.left} y={door.top} width={door.right - door.left} height={height} fill="rgb(4 6 14)" />
      <rect x={door.left} y={door.top + raised * height} width={door.right - door.left} height={height * (1 - raised)} fill={rgb(mix(palette.trim, palette.frame, 0.35))} />
      {panels.map((y) => (
        <rect key={y} x={door.left} y={y} width={door.right - door.left} height={2} fill={rgb(palette.frame)} opacity={0.6} />
      ))}
    </g>
  )
}

function Window({ x, y, w, h, palette, lit, open }: { x: number; y: number; w: number; h: number; palette: Palette; lit: number; open?: boolean }) {
  return (
    <g>
      <rect x={x - 5} y={y - 5} width={w + 10} height={h + 10} fill={rgb(palette.trim)} />
      <rect x={x} y={y} width={w} height={h} fill={rgb(palette.glass)} />
      {lit > 0.02 && <rect x={x} y={y} width={w} height={h} fill="url(#security-window)" opacity={lit * 0.85} />}
      {open ? (
        // The lower sash raised: a dark gap below it.
        <>
          <rect x={x} y={y + h * 0.55} width={w} height={h * 0.45} fill="rgb(2 4 10)" />
          <rect x={x - 2} y={y + h * 0.08} width={w + 4} height={h * 0.47} fill="none" stroke={rgb(palette.trim)} strokeWidth={4} />
        </>
      ) : (
        <rect x={x} y={y + h / 2 - 2} width={w} height={4} fill={rgb(palette.trim)} />
      )}
    </g>
  )
}

function HouseBody({ palette, snowCover, lit, entries }: { palette: Palette; snowCover: boolean; lit: number; entries: Map<string, EntryState> }) {
  const { left, right, eaves, peak, floor } = HOUSE
  const upstairs: [number, number][] = [
    [690, 480],
    [810, 480],
    [990, 480],
    [1120, 480],
  ]
  const windowsOf = [...entries.values()].filter((entry) => entry.def.kind === 'window' && entry.def.frame)
  return (
    <g>
      {/* Chimney, gable, body. */}
      <rect x={1110} y={318} width={46} height={110} fill={rgb(mix(palette.siding, [0, 0, 0], 0.2))} />
      <path d={`M ${left - 10} ${eaves} L ${peak.x} ${peak.y + 22} L ${right + 10} ${eaves} Z`} fill={rgb(palette.siding)} />
      <rect x={left} y={eaves - 4} width={right - left} height={GROUND - eaves + 4} fill={rgb(palette.siding)} />
      <path
        d={`M ${left - 44} ${eaves + 8} L ${peak.x} ${peak.y} L ${right + 44} ${eaves + 8} L ${right + 44} ${eaves + 22} L ${peak.x} ${peak.y + 18} L ${left - 44} ${eaves + 22} Z`}
        fill={rgb(palette.roof)}
      />
      {snowCover && (
        <path d={`M ${left - 48} ${eaves + 6} L ${peak.x} ${peak.y - 6} L ${right + 48} ${eaves + 6} L ${right + 44} ${eaves + 14} L ${peak.x} ${peak.y + 6} L ${left - 44} ${eaves + 14} Z`} fill={rgb(palette.snow)} />
      )}
      <rect x={left - 6} y={floor - 14} width={right - left + 12} height={10} fill={rgb(palette.trim)} />
      <rect x={left - 12} y={GROUND} width={right - left + 24} height={8} fill={rgb(mix(palette.frame, [0, 0, 0], 0.3))} />
      {upstairs.map(([x, y]) => (
        <Window key={x} x={x} y={y} w={70} h={84} palette={palette} lit={lit * (x === 990 ? 0.4 : 0.7)} />
      ))}
      {windowsOf.map((entry) => (
        <Window key={entry.def.id} {...entry.def.frame!} palette={palette} lit={lit} open={entry.open} />
      ))}
      {/* The front door, its step, and the doorbell's light. */}
      <rect x={FRONT_DOOR.left - 8} y={FRONT_DOOR.top - 8} width={FRONT_DOOR.right - FRONT_DOOR.left + 16} height={GROUND - FRONT_DOOR.top + 8} fill={rgb(palette.trim)} />
      <rect x={FRONT_DOOR.left} y={FRONT_DOOR.top} width={FRONT_DOOR.right - FRONT_DOOR.left} height={GROUND - FRONT_DOOR.top} fill={rgb(mix(palette.roof, [120, 60, 40], 0.35))} />
      <circle cx={FRONT_DOOR.right - 12} cy={724} r={3.5} fill={rgb(palette.trim)} />
      <rect x={FRONT_DOOR.left - 20} y={GROUND - 6} width={FRONT_DOOR.right - FRONT_DOOR.left + 40} height={10} fill={rgb(palette.trim)} />
      {lit > 0.02 && <ellipse cx={(FRONT_DOOR.left + FRONT_DOOR.right) / 2} cy={GROUND + 18} rx={90} ry={16} fill="url(#security-window)" opacity={lit * 0.25} />}
    </g>
  )
}

function Porch({ palette, snowCover, lit, entry }: { palette: Palette; snowCover: boolean; lit: number; entry: EntryState | undefined }) {
  const { left, right, top, door } = PORCH
  const open = entry?.open ?? false
  return (
    <g>
      <rect x={left} y={top} width={right - left} height={GROUND - top} fill={rgb(mix(palette.siding, [0, 0, 0], 0.12))} />
      <path d={`M ${left - 4} ${top - 22} L ${right + 22} ${top + 6} L ${right + 22} ${top + 18} L ${left - 4} ${top - 8} Z`} fill={rgb(palette.roof)} />
      {snowCover && <path d={`M ${left - 4} ${top - 28} L ${right + 24} ${top} L ${right + 22} ${top + 8} L ${left - 4} ${top - 20} Z`} fill={rgb(palette.snow)} />}
      <rect x={door.left - 6} y={door.top - 6} width={door.right - door.left + 12} height={GROUND - door.top + 6} fill={rgb(palette.trim)} />
      <rect x={door.left} y={door.top} width={door.right - door.left} height={GROUND - door.top} fill={open ? 'rgb(3 5 12)' : rgb(mix(palette.roof, [70, 80, 100], 0.3))} />
      {open && lit > 0.02 && <rect x={door.left} y={door.top} width={door.right - door.left} height={GROUND - door.top} fill="url(#security-window)" opacity={lit * 0.6} />}
      {open && (
        // The door swung outward, seen edge-on.
        <path d={`M ${door.right} ${door.top} L ${door.right + 26} ${door.top + 10} L ${door.right + 26} ${GROUND + 8} L ${door.right} ${GROUND}`} fill={rgb(mix(palette.roof, [70, 80, 100], 0.3))} />
      )}
    </g>
  )
}

function Fence({ palette }: { palette: Palette }) {
  const { left, right, top } = FENCE
  const pickets = []
  for (let x = left + 6; x < right; x += 20) pickets.push(x)
  const colour = rgb(mix(palette.trim, palette.frame, 0.3))
  return (
    <g>
      <rect x={left} y={top + 14} width={right - left} height={6} fill={colour} />
      <rect x={left} y={GROUND - 22} width={right - left} height={6} fill={colour} />
      {pickets.map((x) => (
        <path key={x} d={`M ${x} ${GROUND} V ${top + 6} L ${x + 6} ${top} L ${x + 12} ${top + 6} V ${GROUND} Z`} fill={colour} />
      ))}
    </g>
  )
}

