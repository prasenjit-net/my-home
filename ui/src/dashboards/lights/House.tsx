import { memo, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { mix, rgb, seeded, type RGB, type SkyColours } from '../scene/sky'
import { pine, pineSnow } from '../scene/trees'
import type { LightState, RoomState } from './lightState'
import { usePress } from './press'
import { floorViews, GROUND, HOUSE, VIEW, type Floor, type RoomDef } from './rooms'

export interface HouseProps {
  rooms: RoomState[]
  sky: SkyColours
  /** 0 by day to 1 at night. */
  night: number
  snowCover: boolean
  selected: string | undefined
  /** The part of the house in view: all of it, or one floor, on phones. */
  view: Floor | 'all'
  labels: boolean
  still: boolean
  onTap: (room: string) => void
  onHold: (room: string) => void
}

const FULL = floorViews.all

/**
 * The transform that brings a part of the drawing to fill the view, for a
 * stage of width by height pixels: the drawing is fitted to the stage, its
 * bottom on the stage's, so the part is scaled to the stage's own shape.
 */
function zoom(view: Floor | 'all', width: number, height: number) {
  if (view === 'all' || width === 0 || height === 0) return 'none'
  const part = floorViews[view]
  const fit = Math.min(width / FULL.w, height / FULL.h)
  const shown = { w: width / fit, h: height / fit }
  const centre = { x: FULL.x + FULL.w / 2, y: FULL.y + FULL.h - shown.h / 2 }
  const scale = Math.min(shown.w / part.w, shown.h / part.h)
  // The part sits at the stage's bottom, under the sky.
  const x = centre.x - scale * (part.x + part.w / 2)
  const y = FULL.y + FULL.h - scale * (part.y + part.h)
  return `translate(${x}px, ${y}px) scale(${scale})`
}

/** The size an element is drawn at, kept up to date. */
function useSize<T extends Element>() {
  const ref = useRef<T>(null)
  const [size, setSize] = useState({ width: 0, height: 0 })
  useLayoutEffect(() => {
    const element = ref.current
    if (!element) return
    const observer = new ResizeObserver(([entry]) => setSize({ width: entry.contentRect.width, height: entry.contentRect.height }))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])
  return [ref, size] as const
}

const idOf = (entity: string) => entity.replace(/[^a-z0-9]/gi, '-')

/** How strongly a light shows: less against daylight. */
const strength = (light: LightState, day: number) => light.level * (1 - day * 0.5)

function House({ rooms, sky, night, snowCover, selected, view, labels, still, onTap, onHold }: HouseProps) {
  const day = sky.light
  const palette = useMemo(() => {
    const tint = (colour: RGB, amount = 0.18) => mix(colour, sky.horizon, amount * day)
    return {
      frame: tint(mix([22, 26, 42], [74, 70, 70], day)),
      siding: tint(mix([30, 34, 52], [136, 124, 110], day)),
      roof: tint(mix([18, 20, 32], [62, 62, 72], day)),
      inside: mix([10, 13, 26], [112, 118, 128], day * 0.85),
      furniture: mix([5, 7, 16], [64, 66, 74], day),
      ground: snowCover ? mix([44, 52, 82], [220, 228, 240], day) : mix([12, 18, 22], [74, 98, 60], day),
      far: mix(mix([10, 14, 28], [96, 116, 104], day), sky.horizon, 0.3),
      tree: snowCover ? mix([12, 20, 30], [40, 66, 58], day) : mix([8, 14, 18], [34, 62, 44], day),
      snow: mix([150, 166, 206], [244, 248, 255], day),
    }
  }, [sky.horizon, day, snowCover])
  const outside = rooms.find((state) => state.room.floor === 'outside')
  const indoors = rooms.filter((state) => state.room.box)
  const [svg, size] = useSize<SVGSVGElement>()
  const far = useMemo(() => {
    const random = seeded(23)
    const trees: [number, number][] = []
    for (let x = -900; x < 2500; x += 22 + random() * 30) trees.push([x, 46 + random() * 60])
    return trees
  }, [])

  return (
    <svg
      ref={svg}
      className="lights-house"
      viewBox={`${FULL.x} ${FULL.y} ${FULL.w} ${FULL.h}`}
      preserveAspectRatio="xMidYMax meet"
      overflow="visible"
      role="group"
      aria-label="The house"
    >
      <defs>
        {rooms.flatMap((state) => state.lights.map((light) => <LightGradient key={light.def.entity} light={light} />))}
        {indoors.map(({ room }) => (
          <clipPath key={room.id} id={`lights-clip-${room.id}`}>
            <rect x={room.box!.x} y={room.box!.y} width={room.box!.w} height={room.box!.h} />
          </clipPath>
        ))}
        <linearGradient id="lights-ground" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={rgb(palette.ground)} />
          <stop offset="0.3" stopColor={rgb(mix(palette.ground, [0, 0, 0], 0.35))} />
          <stop offset="1" stopColor={rgb(mix(palette.ground, [0, 0, 0], 0.7))} />
        </linearGradient>
        <linearGradient id="lights-sheen" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="white" stopOpacity={0.1 + day * 0.12} />
          <stop offset="0.35" stopColor="white" stopOpacity="0" />
          <stop offset="0.7" stopColor="white" stopOpacity="0.03" />
          <stop offset="1" stopColor="white" stopOpacity="0" />
        </linearGradient>
        <linearGradient id="lights-cone" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="white" stopOpacity="0.9" />
          <stop offset="1" stopColor="white" stopOpacity="0" />
        </linearGradient>
        <radialGradient id="lights-pool">
          <stop offset="0" stopColor="white" stopOpacity="0.85" />
          <stop offset="1" stopColor="white" stopOpacity="0" />
        </radialGradient>
        <mask id="lights-cone-mask" maskContentUnits="objectBoundingBox">
          <rect width="1" height="1" fill="url(#lights-cone)" />
        </mask>
      </defs>

      <g className="lights-zoom" style={{ transform: zoom(view, size.width, size.height) }}>
        {/* Far hills and woods, then the ground. */}
        <path
          d={`M -1200 ${GROUND - 60} C -600 ${GROUND - 140} 0 ${GROUND - 90} 500 ${GROUND - 120} S 1300 ${GROUND - 170} 1800 ${GROUND - 110} S 2600 ${GROUND - 90} 2800 ${GROUND - 120} L 2800 ${GROUND} L -1200 ${GROUND} Z`}
          fill={rgb(palette.far)}
        />
        <path d={far.map(([x, h]) => pine(x, GROUND - 30, h, h * 0.5)).join('')} fill={rgb(mix(palette.far, [0, 0, 0], 0.35))} />
        <rect x={-3000} y={GROUND - 4} width={7600} height={3000} fill="url(#lights-ground)" />

        {outside && <Backyard state={outside} day={day} />}
        <Structure palette={palette} snowCover={snowCover} />
        {indoors.map((state) => (
          <g key={state.room.id} className="lights-floor" data-dim={view !== 'all' && state.room.floor !== view}>
            <Room state={state} day={day} night={night} palette={palette} still={still} />
          </g>
        ))}
        <Frame palette={palette} snowCover={snowCover} />
        {indoors.map((state) => (
          <Spill key={state.room.id} state={state} day={day} />
        ))}
        {outside && <Outdoors state={outside} day={day} night={night} palette={palette} snowCover={snowCover} still={still} />}

        {/* Near trees frame the house. */}
        <path d={pine(-70, GROUND + 20, 470, 210) + pine(1700, GROUND + 26, 430, 190)} fill={rgb(mix(palette.tree, [0, 0, 0], 0.35))} />
        {snowCover && <path d={pineSnow(-70, GROUND + 20, 470, 210) + pineSnow(1700, GROUND + 26, 430, 190)} fill={rgb(palette.snow)} opacity={0.85} />}

        {rooms.map((state) => (
          <RoomTarget
            key={state.room.id}
            state={state}
            selected={selected === state.room.id}
            label={labels}
            onTap={() => onTap(state.room.id)}
            onHold={() => onHold(state.room.id)}
          />
        ))}
      </g>
    </svg>
  )
}

export default memo(House)

type Palette = Record<'frame' | 'siding' | 'roof' | 'inside' | 'furniture' | 'ground' | 'far' | 'tree' | 'snow', RGB>

/** Each light's own glow, in its colour. */
function LightGradient({ light }: { light: LightState }) {
  const colour = rgb(light.colour)
  return (
    <radialGradient id={`lights-glow-${idOf(light.def.entity)}`}>
      <stop offset="0" stopColor={colour} stopOpacity="1" />
      <stop offset="0.35" stopColor={colour} stopOpacity="0.5" />
      <stop offset="1" stopColor={colour} stopOpacity="0" />
    </radialGradient>
  )
}

const glowOf = (light: LightState) => `url(#lights-glow-${idOf(light.def.entity)})`

/** The house's walls and roof, behind the rooms. */
function Structure({ palette, snowCover }: { palette: Palette; snowCover: boolean }) {
  const { left, right, garageLeft, eaves, peak } = HOUSE
  return (
    <g>
      {/* The chimney, behind the roof. */}
      <rect x={1170} y={150} width={54} height={120} fill={rgb(mix(palette.siding, [0, 0, 0], 0.2))} />
      <rect x={1164} y={142} width={66} height={14} fill={rgb(palette.roof)} />
      {snowCover && <rect x={1164} y={136} width={66} height={8} rx={4} fill={rgb(palette.snow)} />}
      {/* The gable, and the house's body. */}
      <path d={`M ${left - 10} ${eaves} L ${peak.x} ${peak.y + 26} L ${right + 10} ${eaves} Z`} fill={rgb(palette.siding)} />
      <rect x={left - 10} y={eaves - 8} width={right - left + 20} height={GROUND - eaves + 8} fill={rgb(palette.frame)} />
      {/* The garage. */}
      <rect x={garageLeft - 8} y={576} width={left - garageLeft + 8} height={GROUND - 576} fill={rgb(palette.frame)} />
      {/* A round attic window, reflecting the sky. */}
      <circle cx={peak.x} cy={232} r={40} fill={rgb(mix(palette.frame, [0, 0, 0], 0.2))} />
      <circle cx={peak.x} cy={232} r={32} fill={rgb(mix(palette.inside, palette.roof, 0.4))} />
      <path d={`M ${peak.x - 32} 232 H ${peak.x + 32} M ${peak.x} 200 V 264`} stroke={rgb(palette.frame)} strokeWidth={5} />
    </g>
  )
}

/** The roof, the floor between storeys, and the glass front's frame, over
 * the rooms. */
function Frame({ palette, snowCover }: { palette: Palette; snowCover: boolean }) {
  const { left, right, garageLeft, eaves, peak } = HOUSE
  const roof = rgb(palette.roof)
  const frame = rgb(mix(palette.frame, [255, 255, 255], 0.06))
  return (
    <g>
      {/* The roof: a deep overhang either side. */}
      <path
        d={`M ${left - 52} ${eaves + 6} L ${peak.x} ${peak.y} L ${right + 52} ${eaves + 6} L ${right + 52} ${eaves + 22} L ${peak.x} ${peak.y + 24} L ${left - 52} ${eaves + 22} Z`}
        fill={roof}
      />
      {snowCover && (
        <path
          d={`M ${left - 56} ${eaves + 4} L ${peak.x} ${peak.y - 4} L ${right + 56} ${eaves + 4} L ${right + 52} ${eaves + 12} L ${peak.x} ${peak.y + 8} L ${left - 52} ${eaves + 12} Z`}
          fill={rgb(palette.snow)}
        />
      )}
      {/* Between the storeys, and the plinth. */}
      <rect x={left - 10} y={548} width={right - left + 20} height={12} fill={frame} />
      <rect x={garageLeft - 20} y={GROUND} width={right - garageLeft + 40} height={8} fill={rgb(mix(palette.frame, [0, 0, 0], 0.3))} />
      {/* The garage roof. */}
      <rect x={garageLeft - 22} y={566} width={left - garageLeft + 30} height={14} fill={roof} />
      {snowCover && <rect x={garageLeft - 24} y={560} width={left - garageLeft + 34} height={8} rx={4} fill={rgb(palette.snow)} />}
      {/* The end walls. */}
      <rect x={left - 10} y={eaves + 14} width={10} height={GROUND - eaves - 14} fill={frame} />
      <rect x={right} y={eaves + 14} width={10} height={GROUND - eaves - 14} fill={frame} />
      <rect x={garageLeft - 8} y={576} width={8} height={GROUND - 576} fill={frame} />
    </g>
  )
}

interface RoomProps {
  state: RoomState
  day: number
  night: number
  palette: Palette
  still: boolean
}

/** One room, seen through the glass: its walls, its furniture, and each
 * light's glow where it hangs. */
function Room({ state, day, palette, still }: RoomProps) {
  const { room } = state
  const box = room.box!
  const furniture = rgb(mix(palette.furniture, state.colour, 0.22 * state.level))
  // Glass reflects the sky, less where a room is lit.
  const reflection = day * 0.35 * (1 - state.level * 0.7)
  return (
    <g className="lights-room" clipPath={`url(#lights-clip-${room.id})`}>
      <rect x={box.x} y={box.y} width={box.w} height={box.h} fill={rgb(palette.inside)} />
      <rect x={box.x} y={box.y + box.h - 12} width={box.w} height={12} fill={rgb(mix(palette.inside, [0, 0, 0], 0.35))} />
      <g className="lights-glows">
        {state.lights.map((light) => (
          <Glow key={light.def.entity} light={light} box={box} day={day} />
        ))}
      </g>
      <g fill={furniture}>{furnitureOf(room)}</g>
      {state.lights.map((light) => (
        <FixtureGlyph key={light.def.entity} light={light} box={box} still={still} />
      ))}
      <rect x={box.x} y={box.y} width={box.w} height={box.h} fill="rgb(150 180 220)" opacity={reflection} className="lights-reflection" />
      <rect x={box.x} y={box.y} width={box.w} height={box.h} fill="url(#lights-sheen)" />
      {room.id === 'garage' && <GarageDoor box={box} />}
    </g>
  )
}

const point = (box: NonNullable<RoomDef['box']>, [fx, fy]: [number, number]) => [box.x + fx * box.w, box.y + fy * box.h] as const

/** How far each kind of light reaches, in drawing units. */
const reach: Partial<Record<LightState['def']['fixture'], number>> = {
  chandelier: 190,
  fan: 170,
  pendant: 130,
  lamp: 140,
  table: 110,
  desk: 100,
  strip: 120,
  night: 64,
  tree: 110,
  idol: 80,
  wall: 110,
}

function Glow({ light, box, day }: { light: LightState; box: NonNullable<RoomDef['box']>; day: number }) {
  const opacity = strength(light, day)
  const colour = rgb(light.colour)
  if (light.def.fixture === 'recess') {
    const count = Math.max(1, Math.round(box.w / 95))
    const width = box.w / count
    return (
      <g className="lights-glow" opacity={opacity}>
        <rect x={box.x} y={box.y} width={box.w} height={box.h} fill={colour} opacity={0.2} />
        {Array.from({ length: count }, (_, index) => {
          const cx = box.x + width * (index + 0.5)
          return (
            <g key={index}>
              <path
                d={`M ${cx - 7} ${box.y + 4} L ${cx + 7} ${box.y + 4} L ${cx + width * 0.5} ${box.y + box.h} L ${cx - width * 0.5} ${box.y + box.h} Z`}
                fill={colour}
                mask="url(#lights-cone-mask)"
                opacity={0.75}
              />
              <ellipse cx={cx} cy={box.y + box.h - 8} rx={width * 0.5} ry={12} fill="url(#lights-pool)" opacity={0.6} />
            </g>
          )
        })}
      </g>
    )
  }
  const [x, y] = point(box, light.def.at)
  const r = reach[light.def.fixture] ?? 110
  return (
    <g className="lights-glow" opacity={opacity}>
      <rect x={box.x} y={box.y} width={box.w} height={box.h} fill={colour} opacity={0.12} />
      <circle cx={x} cy={y} r={r} fill={glowOf(light)} />
      {light.def.fixture === 'strip' && <ellipse cx={x} cy={y} rx={r * 0.9} ry={r * 0.5} fill={glowOf(light)} />}
    </g>
  )
}

/** A light's fitting, bright when on. */
function FixtureGlyph({ light, box, still }: { light: LightState; box: NonNullable<RoomDef['box']>; still: boolean }) {
  const lit = light.on
  const bulb = lit ? rgb(mix(light.colour, [255, 255, 255], 0.45)) : 'rgb(120 126 140 / 0.55)'
  const metal = 'rgb(8 10 18 / 0.85)'
  const [x, y] = point(box, light.def.at)
  const floor = box.y + box.h - 12
  switch (light.def.fixture) {
    case 'recess': {
      const count = Math.max(1, Math.round(box.w / 95))
      const width = box.w / count
      return (
        <g fill={bulb}>
          {Array.from({ length: count }, (_, index) => (
            <rect key={index} x={box.x + width * (index + 0.5) - 8} y={box.y} width={16} height={4} rx={2} />
          ))}
        </g>
      )
    }
    case 'pendant':
      return (
        <g>
          {[-0.14, 0, 0.14].map((offset) => {
            const px = x + offset * box.w
            return (
              <g key={offset}>
                <line x1={px} y1={box.y} x2={px} y2={y - 8} stroke={metal} strokeWidth={2} />
                <path d={`M ${px - 12} ${y + 6} L ${px - 6} ${y - 8} L ${px + 6} ${y - 8} L ${px + 12} ${y + 6} Z`} fill={metal} />
                <ellipse cx={px} cy={y + 6} rx={10} ry={3} fill={bulb} />
              </g>
            )
          })}
        </g>
      )
    case 'chandelier':
      return (
        <g>
          <line x1={x} y1={box.y} x2={x} y2={y - 6} stroke={metal} strokeWidth={2} />
          <path d={`M ${x - 34} ${y} Q ${x} ${y + 22} ${x + 34} ${y} M ${x - 18} ${y + 4} Q ${x} ${y + 30} ${x + 18} ${y + 4}`} stroke={metal} strokeWidth={3} fill="none" />
          {[-34, -18, 0, 18, 34].map((dx) => (
            <circle key={dx} cx={x + dx} cy={y + (dx === 0 ? 14 : Math.abs(dx) === 18 ? 6 : 0) - 4} r={4} fill={bulb} />
          ))}
        </g>
      )
    case 'fan':
      return (
        <g>
          <line x1={x} y1={box.y} x2={x} y2={y} stroke={metal} strokeWidth={3} />
          <path d={`M ${x - 62} ${y + 2} Q ${x - 30} ${y - 4} ${x} ${y + 2} Q ${x + 30} ${y - 4} ${x + 62} ${y + 2} L ${x} ${y + 6} Z`} fill={metal} />
          <path d={`M ${x - 11} ${y + 6} Q ${x} ${y + 22} ${x + 11} ${y + 6} Z`} fill={bulb} />
        </g>
      )
    case 'lamp':
      return (
        <g>
          <line x1={x} y1={y} x2={x} y2={floor} stroke={metal} strokeWidth={3} />
          <ellipse cx={x} cy={floor} rx={12} ry={3} fill={metal} />
          <path d={`M ${x - 16} ${y + 6} L ${x - 10} ${y - 16} L ${x + 10} ${y - 16} L ${x + 16} ${y + 6} Z`} fill={bulb} />
        </g>
      )
    case 'table':
      return (
        <g>
          <path d={`M ${x - 3} ${y + 6} L ${x + 3} ${y + 6} L ${x + 6} ${y + 36} L ${x - 6} ${y + 36} Z`} fill={metal} />
          <path d={`M ${x - 13} ${y + 6} L ${x - 8} ${y - 12} L ${x + 8} ${y - 12} L ${x + 13} ${y + 6} Z`} fill={bulb} />
        </g>
      )
    case 'desk':
      return (
        <g>
          <path d={`M ${x - 12} ${y + 34} L ${x + 10} ${y + 34} M ${x - 2} ${y + 34} L ${x - 12} ${y + 6} L ${x + 8} ${y - 8}`} stroke={metal} strokeWidth={3} fill="none" />
          <path d={`M ${x + 2} ${y - 12} L ${x + 20} ${y - 2} L ${x + 12} ${y + 8} Z`} fill={bulb} />
        </g>
      )
    case 'strip':
      return <rect x={x - 54} y={y - 30} width={108} height={60} rx={3} fill="none" stroke={bulb} strokeWidth={3} opacity={lit ? 0.9 : 0.4} />
    case 'night':
      return <path d={`M ${x - 9} ${y + 6} Q ${x} ${y - 12} ${x + 9} ${y + 6} Z`} fill={bulb} />
    case 'wall':
      return <path d={`M ${x - 9} ${y - 8} L ${x + 9} ${y - 8} L ${x + 6} ${y + 6} L ${x - 6} ${y + 6} Z`} fill={bulb} />
    case 'tree':
      return <ChristmasTree x={x} floor={floor} light={light} still={still} />
    case 'idol':
      return (
        <g>
          <path d={`M ${x - 22} ${floor} V ${y + 6} H ${x + 22} V ${floor} Z`} fill={metal} />
          <path d={`M ${x - 16} ${y + 6} V ${y - 20} Q ${x} ${y - 40} ${x + 16} ${y - 20} V ${y + 6} Z`} fill={metal} stroke={bulb} strokeWidth={2} />
          {[-14, -7, 0, 7, 14].map((dx) => (
            <circle key={dx} cx={x + dx} cy={y - 26 - (14 - Math.abs(dx)) * 0.7} r={2.4} fill={bulb} />
          ))}
          <circle cx={x} cy={y - 8} r={5} fill={lit ? bulb : metal} />
        </g>
      )
    default:
      return null
  }
}

const TREE_COLOURS = ['rgb(255 96 96)', 'rgb(255 214 102)', 'rgb(120 220 140)', 'rgb(120 170 255)', 'rgb(255 160 220)']

function ChristmasTree({ x, floor, light, still }: { x: number; floor: number; light: LightState; still: boolean }) {
  const h = 128
  const lights = useMemo(() => {
    const random = seeded(7)
    return Array.from({ length: 16 }, (_, index) => {
      const t = 0.15 + random() * 0.8
      const half = 44 * t
      return { x: x + (random() * 2 - 1) * half * 0.85, y: floor - h + t * (h - 12), colour: TREE_COLOURS[index % TREE_COLOURS.length], delay: random() * 2 }
    })
  }, [x, floor])
  return (
    <g>
      <rect x={x - 4} y={floor - 12} width={8} height={12} fill="rgb(20 12 8)" />
      <path d={`M ${x} ${floor - h} L ${x + 46} ${floor - 12} L ${x - 46} ${floor - 12} Z`} fill="rgb(10 34 24)" />
      <path d={`M ${x} ${floor - h - 8} l 4 8 l -4 3 l -4 -3 Z`} fill={light.on ? 'rgb(255 220 120)' : 'rgb(90 90 90)'} />
      {lights.map((dot, index) => (
        <circle
          key={index}
          cx={dot.x}
          cy={dot.y}
          r={2.6}
          fill={light.on ? dot.colour : 'rgb(80 90 100)'}
          className={light.on && !still ? 'lights-twinkle' : undefined}
          style={{ animationDelay: `${-dot.delay}s` }}
        />
      ))}
    </g>
  )
}

/** A glass garage door, its panels over the inside. */
function GarageDoor({ box }: { box: NonNullable<RoomDef['box']> }) {
  const lines: ReactNode[] = []
  for (let y = box.y + 26; y < box.y + box.h; y += 34) {
    lines.push(<line key={y} x1={box.x} y1={y} x2={box.x + box.w} y2={y} />)
  }
  return (
    <g stroke="rgb(255 255 255 / 0.16)" strokeWidth={3}>
      <rect x={box.x + 2} y={box.y + 20} width={box.w - 4} height={box.h - 20} fill="rgb(255 255 255 / 0.04)" />
      {lines}
      {[0.25, 0.5, 0.75].map((f) => (
        <line key={f} x1={box.x + box.w * f} y1={box.y + 20} x2={box.x + box.w * f} y2={box.y + box.h} strokeWidth={2} />
      ))}
    </g>
  )
}

/** Light from a ground floor room, falling on the ground in front. */
function Spill({ state, day }: { state: RoomState; day: number }) {
  const box = state.room.box!
  if (box.y + box.h < GROUND) return null
  const brightest = [...state.on].sort((a, b) => b.level - a.level)[0]
  if (!brightest) return null
  return (
    <ellipse
      className="lights-glow"
      cx={box.x + box.w / 2}
      cy={GROUND + 30}
      rx={box.w * 0.7}
      ry={44}
      fill={glowOf(brightest)}
      opacity={state.level * (1 - day * 0.75) * 0.7}
    />
  )
}

/** The backyard wall light, glowing from behind the house's right end. */
function Backyard({ state, day }: { state: RoomState; day: number }) {
  const light = state.lights.find((entry) => entry.def.entity === 'light.loft_recess_light')
  if (!light) return null
  const [x, y] = light.def.at
  return (
    <g className="lights-glow" opacity={strength(light, day)}>
      <circle cx={x + 70} cy={y} r={190} fill={glowOf(light)} />
    </g>
  )
}

const along = (from: [number, number], to: [number, number], count: number) =>
  Array.from({ length: count }, (_, index) => {
    const t = (index + 0.5) / count
    return [from[0] + (to[0] - from[0]) * t, from[1] + (to[1] - from[1]) * t] as const
  })

/** The lights outside: the eaves' string, the flood lights, the fence, the
 * decorated shrub, and the lamp post. */
function Outdoors({ state, day, night, palette, snowCover, still }: { state: RoomState; day: number; night: number; palette: Palette; snowCover: boolean; still: boolean }) {
  const get = (entity: string) => state.lights.find((light) => light.def.entity === entity)
  const eaves = get('light.outdoor_permanent_light')
  const flood = get('light.outdoor_flood_lights')
  const fence = get('light.outdoor_fence_light')
  const garland = get('light.outdoor_decoration_light_2')
  const post = get('light.tz3000_ckkbyyn6_ts0001_4')
  const backyard = get('light.loft_recess_light')
  const { left, right, eaves: eavesY, peak } = HOUSE
  const dim = 'rgb(110 116 130 / 0.5)'
  const fenceX = Array.from({ length: 6 }, (_, index) => 1440 + index * 30)
  const metal = rgb(mix(palette.frame, [0, 0, 0], 0.4))

  return (
    <g>
      {/* The backyard wall light's lamp, on the end wall. */}
      {backyard && (
        <path d={`M ${backyard.def.at[0]} ${backyard.def.at[1] - 10} h 10 v 20 h -10 Z`} fill={backyard.on ? rgb(mix(backyard.colour, [255, 255, 255], 0.5)) : dim} />
      )}

      {/* Flood lights, under the eaves at each end, beaming down. */}
      {flood &&
        [left + 30, right - 30].map((x) => (
          <g key={x}>
            <path
              className="lights-glow"
              d={`M ${x - 8} ${eavesY + 30} L ${x + 8} ${eavesY + 30} L ${x + 150} ${GROUND + 30} L ${x - 150} ${GROUND + 30} Z`}
              fill={rgb(flood.colour)}
              mask="url(#lights-cone-mask)"
              opacity={strength(flood, day) * 0.35 * night}
            />
            <ellipse className="lights-glow" cx={x} cy={GROUND + 30} rx={170} ry={30} fill="url(#lights-pool)" opacity={strength(flood, day) * 0.5 * night} />
            <rect x={x - 12} y={eavesY + 22} width={24} height={10} rx={3} fill={flood.on ? rgb(mix(flood.colour, [255, 255, 255], 0.6)) : dim} />
          </g>
        ))}

      {/* The string along the eaves. */}
      {eaves && (
        <g>
          {[...along([left - 46, eavesY + 22], [peak.x, peak.y + 24], 22), ...along([peak.x, peak.y + 24], [right + 46, eavesY + 22], 22)].map(([x, y], index) => (
            <g key={index}>
              <circle className="lights-glow" cx={x} cy={y + 6} r={16} fill={glowOf(eaves)} opacity={strength(eaves, day)} />
              <circle cx={x} cy={y + 6} r={3.4} fill={eaves.on ? rgb(mix(eaves.colour, [255, 255, 255], 0.35)) : dim} />
            </g>
          ))}
        </g>
      )}

      {/* The decorated shrub, behind the fence. */}
      {garland && (
        <g>
          <path d={pine(garland.def.at[0], GROUND, 190, 120)} fill={rgb(palette.tree)} />
          {snowCover && <path d={pineSnow(garland.def.at[0], GROUND, 190, 120)} fill={rgb(palette.snow)} opacity={0.85} />}
          <Garland x={garland.def.at[0]} light={garland} day={day} still={still} />
        </g>
      )}

      {/* The fence, with a light on every post. */}
      {fence && (
        <g>
          <rect x={1436} y={GROUND - 44} width={160} height={6} fill={metal} />
          <rect x={1436} y={GROUND - 20} width={160} height={6} fill={metal} />
          {fenceX.map((x) => (
            <g key={x}>
              <rect x={x - 3} y={GROUND - 62} width={8} height={62} fill={metal} />
              <circle className="lights-glow" cx={x + 1} cy={GROUND - 64} r={30} fill={glowOf(fence)} opacity={strength(fence, day)} />
              <rect x={x - 4} y={GROUND - 68} width={10} height={6} rx={2} fill={fence.on ? rgb(mix(fence.colour, [255, 255, 255], 0.4)) : dim} />
            </g>
          ))}
        </g>
      )}

      {/* The lamp post at the drive. */}
      {post && (
        <g>
          <ellipse className="lights-glow" cx={post.def.at[0]} cy={GROUND + 24} rx={130} ry={26} fill="url(#lights-pool)" opacity={strength(post, day) * 0.6 * night} />
          <circle className="lights-glow" cx={post.def.at[0]} cy={GROUND - 132} r={120} fill={glowOf(post)} opacity={strength(post, day) * 0.8} />
          <rect x={post.def.at[0] - 4} y={GROUND - 120} width={8} height={120} fill={metal} />
          <path
            d={`M ${post.def.at[0] - 14} ${GROUND - 120} h 28 l -4 -26 h -20 Z M ${post.def.at[0] - 16} ${GROUND - 146} h 32 l -16 -10 Z`}
            fill={metal}
          />
          <rect x={post.def.at[0] - 9} y={GROUND - 142} width={18} height={20} fill={post.on ? rgb(mix(post.colour, [255, 255, 255], 0.5)) : dim} />
        </g>
      )}
    </g>
  )
}

function Garland({ x, light, day, still }: { x: number; light: LightState; day: number; still: boolean }) {
  const dots = useMemo(() => {
    const out: [number, number][] = []
    for (let tier = 0; tier < 4; tier++) {
      const y = GROUND - 150 + tier * 34
      const half = 14 + tier * 14
      for (let index = 0; index <= 4; index++) out.push([x - half + (index / 4) * half * 2, y + (index % 2) * 6])
    }
    return out
  }, [x])
  return (
    <g>
      {dots.map(([dx, dy], index) => (
        <g key={index}>
          <circle className="lights-glow" cx={dx} cy={dy} r={12} fill={glowOf(light)} opacity={strength(light, day)} />
          <circle
            cx={dx}
            cy={dy}
            r={2.8}
            fill={light.on ? rgb(mix(light.colour, [255, 255, 255], 0.3)) : 'rgb(90 96 110 / 0.6)'}
            className={light.on && !still ? 'lights-twinkle' : undefined}
            style={{ animationDelay: `${-(index % 5) * 0.4}s` }}
          />
        </g>
      ))}
    </g>
  )
}

/** Each room's furniture, as silhouettes. */
function furnitureOf(room: RoomDef): ReactNode {
  const box = room.box!
  const X = (f: number) => box.x + f * box.w
  const Y = (f: number) => box.y + f * box.h
  const floor = box.y + box.h - 12
  const r = (x0: number, x1: number, top: number, bottom = floor, key?: string | number) => (
    <rect key={key ?? `${x0}-${top}`} x={X(x0)} y={top} width={X(x1) - X(x0)} height={bottom - top} rx={3} />
  )
  switch (room.furniture) {
    case 'master':
      return (
        <>
          {r(0.14, 0.26, Y(0.78))}
          {r(0.8, 0.92, Y(0.78))}
          {r(0.28, 0.31, Y(0.44))}
          <path d={`M ${X(0.3)} ${floor} V ${Y(0.66)} Q ${X(0.3)} ${Y(0.62)} ${X(0.34)} ${Y(0.62)} H ${X(0.76)} Q ${X(0.79)} ${Y(0.62)} ${X(0.79)} ${Y(0.68)} V ${floor} Z`} />
          <rect x={X(0.32)} y={Y(0.56)} width={X(0.42) - X(0.32)} height={Y(0.63) - Y(0.56)} rx={6} />
          {/* A dresser at the left. */}
          {r(0.01, 0.11, Y(0.84))}
        </>
      )
    case 'bath':
      return (
        <>
          {r(0.12, 0.88, Y(0.66))}
          <rect x={X(0.24)} y={Y(0.28)} width={X(0.76) - X(0.24)} height={Y(0.5) - Y(0.28)} rx={4} opacity={0.6} />
          <rect x={X(0.44)} y={Y(0.6)} width={X(0.56) - X(0.44)} height={Y(0.66) - Y(0.6)} />
        </>
      )
    case 'loft':
      return (
        <>
          {/* A sofa. */}
          <path d={`M ${X(0.1)} ${floor} V ${Y(0.6)} Q ${X(0.1)} ${Y(0.56)} ${X(0.14)} ${Y(0.56)} H ${X(0.44)} Q ${X(0.48)} ${Y(0.56)} ${X(0.48)} ${Y(0.6)} V ${floor} Z`} />
          {r(0.07, 0.1, Y(0.66))}
          {r(0.48, 0.51, Y(0.66))}
          {/* The stair's rail, going down at the right. */}
          <path d={`M ${X(0.76)} ${Y(0.6)} H ${X(1)} V ${Y(0.63)} H ${X(0.76)} Z`} />
          {[0.78, 0.84, 0.9, 0.96].map((f) => r(f, f + 0.012, Y(0.62), floor, f))}
        </>
      )
    case 'kid':
      return (
        <>
          <path d={`M ${X(0.08)} ${floor} V ${Y(0.7)} H ${X(0.6)} V ${floor} Z`} />
          {r(0.06, 0.1, Y(0.52))}
          {r(0.58, 0.62, Y(0.6))}
          <rect x={X(0.12)} y={Y(0.64)} width={X(0.26) - X(0.12)} height={Y(0.7) - Y(0.64)} rx={6} />
          {/* A bookshelf, and stars on the wall. */}
          {r(0.66, 0.78, Y(0.5))}
          <path
            d={[0.24, 0.42, 0.6].map((f, index) => `M ${X(f)} ${Y(0.22 + index * 0.06)} l 3 7 l 7 1 l -5 5 l 1 7 l -6 -3 l -6 3 l 1 -7 l -5 -5 l 7 -1 Z`).join(' ')}
            opacity={0.5}
          />
        </>
      )
    case 'office':
      return (
        <>
          {/* The desk, a monitor, and a chair. */}
          {r(0.1, 0.66, Y(0.74), Y(0.78))}
          {r(0.12, 0.15, Y(0.78))}
          {r(0.61, 0.64, Y(0.78))}
          <rect x={X(0.42)} y={Y(0.48)} width={X(0.62) - X(0.42)} height={Y(0.66) - Y(0.48)} rx={3} />
          {r(0.5, 0.54, Y(0.66), Y(0.74))}
          <rect x={X(0.68)} y={Y(0.48)} width={X(0.71) - X(0.68)} height={Y(0.82) - Y(0.48)} rx={2} />
          <rect x={X(0.68)} y={Y(0.78)} width={X(0.8) - X(0.68)} height={Y(0.82) - Y(0.78)} rx={2} />
          {r(0.7, 0.72, Y(0.82))}
        </>
      )
    case 'guest':
      return (
        <>
          <path d={`M ${X(0.24)} ${floor} V ${Y(0.7)} H ${X(0.72)} V ${floor} Z`} />
          {r(0.22, 0.26, Y(0.5))}
          <rect x={X(0.27)} y={Y(0.64)} width={X(0.4) - X(0.27)} height={Y(0.7) - Y(0.64)} rx={6} />
        </>
      )
    case 'living':
      return (
        <>
          {/* The TV on its console. */}
          {r(0.14, 0.5, Y(0.8))}
          <rect x={X(0.32) - 50} y={Y(0.52) - 27} width={100} height={54} rx={3} />
          {/* A sofa, a low table, and the console. */}
          <path d={`M ${X(0.56)} ${floor} V ${Y(0.66)} Q ${X(0.56)} ${Y(0.6)} ${X(0.6)} ${Y(0.6)} H ${X(0.8)} Q ${X(0.84)} ${Y(0.6)} ${X(0.84)} ${Y(0.66)} V ${floor} Z`} />
          {r(0.54, 0.57, Y(0.72))}
          {r(0.83, 0.86, Y(0.72))}
          {r(0.86, 0.97, Y(0.74), Y(0.77))}
          {r(0.87, 0.885, Y(0.77))}
          {r(0.945, 0.96, Y(0.77))}
          {/* A rug's edge. */}
          <rect x={X(0.36)} y={floor - 3} width={X(0.9) - X(0.36)} height={3} opacity={0.6} />
        </>
      )
    case 'dining':
      return (
        <>
          {r(0.14, 0.86, Y(0.7), Y(0.74))}
          {r(0.2, 0.24, Y(0.74))}
          {r(0.76, 0.8, Y(0.74))}
          {/* Chairs either end. */}
          <path d={`M ${X(0.02)} ${floor} V ${Y(0.5)} H ${X(0.06)} V ${Y(0.76)} H ${X(0.14)} V ${floor} H ${X(0.12)} V ${Y(0.8)} H ${X(0.05)} V ${floor} Z`} />
          <path d={`M ${X(0.98)} ${floor} V ${Y(0.5)} H ${X(0.94)} V ${Y(0.76)} H ${X(0.86)} V ${floor} H ${X(0.88)} V ${Y(0.8)} H ${X(0.95)} V ${floor} Z`} />
          {/* A painting. */}
          <rect x={X(0.3)} y={Y(0.28)} width={X(0.7) - X(0.3)} height={Y(0.46) - Y(0.28)} rx={2} opacity={0.5} />
        </>
      )
    case 'kitchen':
      return (
        <>
          {/* Cabinets along the back, the hood, and the island. */}
          {r(0.0, 1.0, Y(0.64), Y(0.68))}
          <rect x={X(0)} y={Y(0.68)} width={box.w} height={floor - Y(0.68)} opacity={0.55} />
          {r(0.0, 0.6, Y(0.16), Y(0.36))}
          <path d={`M ${X(0.76)} ${Y(0.12)} H ${X(0.96)} V ${Y(0.28)} L ${X(1)} ${Y(0.36)} H ${X(0.72)} L ${X(0.76)} ${Y(0.28)} Z`} />
          {r(0.16, 0.68, Y(0.72))}
          {r(0.14, 0.7, Y(0.7), Y(0.73))}
        </>
      )
    case 'garage':
      return (
        <>
          {/* A car. */}
          <path
            d={`M ${X(0.12)} ${floor - 14} V ${Y(0.72)} Q ${X(0.13)} ${Y(0.66)} ${X(0.22)} ${Y(0.64)} L ${X(0.34)} ${Y(0.5)} Q ${X(0.38)} ${Y(0.46)} ${X(0.46)} ${Y(0.46)} H ${X(0.64)} Q ${X(0.7)} ${Y(0.46)} ${X(0.74)} ${Y(0.52)} L ${X(0.82)} ${Y(0.64)} Q ${X(0.9)} ${Y(0.66)} ${X(0.9)} ${Y(0.74)} V ${floor - 14} Z`}
          />
          <circle cx={X(0.28)} cy={floor - 12} r={18} />
          <circle cx={X(0.74)} cy={floor - 12} r={18} />
          {/* Shelves on the back wall. */}
          {r(0.02, 0.1, Y(0.3), Y(0.33))}
          {r(0.02, 0.1, Y(0.5), Y(0.53))}
        </>
      )
    default:
      return null
  }
}

interface TargetProps {
  state: RoomState
  selected: boolean
  label: boolean
  onTap: () => void
  onHold: () => void
}

/** The part of the house a room answers to: tap for its lights, hold to
 * switch them all. Outside answers on the yard either side. */
function RoomTarget({ state, selected, label, onTap, onHold }: TargetProps) {
  const { room } = state
  const { handlers, holding } = usePress({ onTap, onHold })
  const count = `${state.on.length} of ${state.lights.length} on`
  const areas = room.box
    ? [room.box]
    : [
        { x: -20, y: 600, w: HOUSE.garageLeft - 20, h: 200 },
        { x: HOUSE.right + 12, y: 560, w: VIEW.width - HOUSE.right, h: 240 },
      ]
  const anchor = areas[0]
  const lit = state.on.length > 0
  const name = room.short ?? room.name
  return (
    <g
      className="lights-target"
      role="button"
      tabIndex={0}
      aria-label={`${room.name}, ${count}. Hold to switch ${lit ? 'off' : 'on'}.`}
      aria-pressed={selected}
      data-selected={selected}
      data-holding={holding}
      {...handlers}
    >
      {areas.map((area, index) => (
        <rect key={index} className="lights-target-area" x={area.x} y={area.y} width={area.w} height={area.h} rx={6} />
      ))}
      {label && (
        <g className="lights-label" transform={`translate(${anchor.x + 10} ${room.box ? anchor.y + 10 : anchor.y - 10})`}>
          <rect x={0} y={0} width={name.length * 8.6 + 34} height={26} rx={13} />
          <circle cx={13} cy={13} r={5} fill={lit ? rgb(mix(state.colour, [255, 255, 255], 0.3)) : 'rgb(255 255 255 / 0.25)'} />
          <text x={24} y={18}>
            {name}
          </text>
        </g>
      )}
    </g>
  )
}
