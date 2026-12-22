import { Link } from 'react-router-dom'
import { ArrowLeft, Clapperboard, Droplets, Power, Sun } from 'lucide-react'
import DashboardShell from '../../home/components/DashboardShell'
import { useKiosk } from '../../home/kiosk/context'
import {
  CameraTile,
  ClimateTile,
  CoverTile,
  FanTile,
  Grid,
  HeaderBar,
  LightTile,
  MediaTile,
  RoomSummary,
  SceneButton,
  Section,
  SensorTile,
  StateTile,
  SwitchTile,
  WatchTile,
  accents,
} from '../../home/tiles'

const co2 = (ppm: number) => (ppm >= 1500 ? 'bad' : ppm >= 1000 ? 'warn' : undefined)

/**
 * Every tile, against the pretend home in demoHome.ts. Copy from here when
 * writing a dashboard: each tile takes an entity ID and works out the rest.
 */
export default function GalleryDashboard() {
  const kiosk = useKiosk()
  return (
    <DashboardShell theme="night">
      <div className="mx-auto max-w-7xl space-y-10 px-4 py-6 sm:px-8 sm:py-10">
        <div className="space-y-6">
          {kiosk.enabled ? (
            <p className="text-sm text-slate-400">A pretend home: nothing here touches real devices.</p>
          ) : (
            <div>
              <Link to="/dashboards" className="inline-flex items-center gap-1 text-sm text-slate-400 hover:text-slate-200">
                <ArrowLeft className="h-4 w-4" aria-hidden />
                Dashboards · a pretend home, nothing here touches real devices
              </Link>
            </div>
          )}
          <HeaderBar title="Living room" weather="weather.home" people={['person.alex', 'person.sam']} />
        </div>

        <Section title="Scenes">
          <Grid>
            <SceneButton entity="scene.movie_night" icon={Clapperboard} accent={accents.media} />
            <SceneButton entity="scene.good_morning" icon={Sun} accent={accents.light} />
            <SceneButton entity="scene.all_off" icon={Power} accent={accents.neutral} />
          </Grid>
        </Section>

        <Section
          title="Lights"
          aside={<RoomSummary lights={['light.living_room_ceiling', 'light.living_room_lamp', 'light.kitchen_island', 'light.hallway']} temperature="sensor.living_room_temperature" />}
        >
          <Grid>
            <LightTile entity="light.living_room_ceiling" />
            <LightTile entity="light.living_room_lamp" />
            <LightTile entity="light.kitchen_island" />
            <LightTile entity="light.hallway" />
            <LightTile entity="light.porch" />
            <LightTile entity="light.does_not_exist" name="Wrong ID" />
          </Grid>
        </Section>

        <Section title="Climate and air">
          <Grid>
            <ClimateTile entity="climate.living_room" />
            <SensorTile entity="sensor.living_room_temperature" />
            <SensorTile entity="sensor.living_room_humidity" precision={0} />
            <SensorTile entity="sensor.living_room_co2" precision={0} tone={co2} />
            <SensorTile entity="sensor.house_power" precision={0} trend={24} accent={accents.climate} />
            <SensorTile entity="sensor.solar_power" precision={0} trend={24} accent={accents.light} />
          </Grid>
        </Section>

        <Section title="Media and covers">
          <Grid>
            <MediaTile entity="media_player.living_room_speaker" />
            <CoverTile entity="cover.living_room_blinds" />
            <CoverTile entity="cover.garage_door" />
          </Grid>
        </Section>

        <Section title="Cameras and security">
          <Grid>
            <CameraTile entity="camera.porch" />
            <StateTile entity="lock.front_gate" />
            <StateTile entity="alarm_control_panel.home" />
            <StateTile entity="cover.garage_door" name="Garage door (view only)" />
            <StateTile entity="vacuum.downstairs" />
            <WatchTile
              name="Water leaks"
              icon={Droplets}
              okText="All dry"
              entities={['binary_sensor.kitchen_leak', 'binary_sensor.laundry_leak', 'binary_sensor.bathroom_leak']}
            />
          </Grid>
        </Section>

        <Section title="Switches and sensors">
          <Grid>
            <SwitchTile entity="switch.coffee_machine" />
            <SwitchTile entity="input_boolean.guest_mode" />
            <FanTile entity="fan.bedroom" />
            <SensorTile entity="binary_sensor.front_door" />
            <SensorTile entity="binary_sensor.back_door" />
            <SensorTile entity="binary_sensor.hallway_motion" />
          </Grid>
        </Section>
      </div>
    </DashboardShell>
  )
}
