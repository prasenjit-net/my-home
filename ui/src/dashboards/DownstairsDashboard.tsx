import { Droplets, Moon, Sparkles, Sun, TreePine, UtensilsCrossed } from 'lucide-react'
import DashboardShell from '../home/components/DashboardShell'
import {
  CameraTile,
  ClimateTile,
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
  WatchTile,
  accents,
  type Tone,
} from '../home/tiles'

const lowBattery = (percent: number): Tone | undefined => (percent < 10 ? 'bad' : percent < 20 ? 'warn' : undefined)

const livingRoomLights = [
  'light.living_room_living_room_chandelier',
  'light.living_room_recess_light',
  'light.living_room_console_light',
  'light.living_room_corridor_light',
  'light.living_room_tv_decoration_light',
]
const guestLights = ['light.guest_bedroom_guest_bedroom_recess_light', 'light.guest_bedroom_floor_light', 'light.guest_bedroom_guest_bedroom_idol_lights']
const kitchenLights = ['light.tz3000_ckkbyyn6_ts0001', 'light.tz3000_ckkbyyn6_ts0001_2', 'light.tz3000_ckkbyyn6_ts0001_3', 'light.range_light']

/**
 * The wall tablet in the downstairs living space: the living room, kitchen,
 * dining room, and guest bedroom, who is at the door, the yard, the garage, the home's
 * energy, and the leak sensors.
 *
 * The garage door, locks, alarm, and vacuum are shown but not controlled
 * from here. To open the garage from this dashboard, use a CoverTile instead
 * of its StateTile, and take garage out of dashboard.blocked_device_classes,
 * which otherwise makes the server refuse it.
 */
export default function DownstairsDashboard() {
  return (
    <DashboardShell theme="night">
      <div className="mx-auto max-w-7xl space-y-10 px-4 py-6 sm:px-8 sm:py-10">
        <HeaderBar
          title="Downstairs"
          weather="weather.forecast_home"
          people={['person.prasenjit_purohit', 'person.srabanti_purohit', 'person.areen_purohit']}
        />

        <Section title="Scenes">
          <Grid>
            <SceneButton entity="scene.bright_kitchen" name="Bright kitchen" icon={Sun} accent={accents.light} />
            <SceneButton entity="scene.kitchen_dark" name="Kitchen dark" icon={Moon} accent={accents.neutral} />
            <SceneButton entity="scene.bright_dining" name="Bright dining" icon={UtensilsCrossed} accent={accents.light} />
            <SceneButton entity="scene.dining_dark" name="Dining dark" icon={Moon} accent={accents.neutral} />
            <SceneButton entity="scene.living_room_dark" name="Living room dark" icon={Moon} accent={accents.neutral} />
            <SceneButton entity="scene.christmas_lights_on" name="Christmas lights on" icon={TreePine} accent={accents.scene} />
            <SceneButton entity="scene.christmas_lights_off" name="Christmas lights off" icon={Sparkles} accent={accents.neutral} />
          </Grid>
        </Section>

        <Section title="Living room" aside={<RoomSummary lights={livingRoomLights} temperature="sensor.downstairs_thermostat_current_temperature" />}>
          <Grid>
            <ClimateTile entity="climate.downstairs_thermostat_t6_pro_thermostat" name="Downstairs thermostat" />
            <LightTile entity="light.living_room_living_room_chandelier" name="Chandelier" />
            <LightTile entity="light.living_room_recess_light" name="Recess lights" />
            <LightTile entity="light.living_room_console_light" name="Console" />
            <LightTile entity="light.living_room_corridor_light" name="Corridor" />
            <LightTile entity="light.living_room_tv_decoration_light" name="TV decoration" />
            <FanTile entity="fan.living_room_fan" name="Ceiling fan" />
            <MediaTile entity="media_player.living_room_speaker" name="Speaker" />
            <StateTile entity="vacuum.living_room_robo_vacuum_cleaner" name="Robot vacuum" />
          </Grid>
        </Section>

        <Section title="Kitchen and dining" aside={<RoomSummary lights={kitchenLights} />}>
          <Grid>
            <LightTile entity="light.tz3000_ckkbyyn6_ts0001" name="Pendants" />
            <LightTile entity="light.tz3000_ckkbyyn6_ts0001_2" name="Kitchen recess" />
            <LightTile entity="light.tz3000_ckkbyyn6_ts0001_3" name="Dining recess" />
            <LightTile entity="light.range_light" name="Range" />
            <MediaTile entity="media_player.kitchen_kitchen_home_pod" name="HomePod" />
          </Grid>
        </Section>

        <Section title="Guest bedroom" aside={<RoomSummary lights={guestLights} />}>
          <Grid>
            <LightTile entity="light.guest_bedroom_guest_bedroom_recess_light" name="Recess lights" />
            <LightTile entity="light.guest_bedroom_floor_light" name="Floor lamp" />
            <LightTile entity="light.guest_bedroom_guest_bedroom_idol_lights" name="Idol lights" />
            <SceneButton entity="scene.bright_guest_bedroom" name="Bright guest bedroom" icon={Sun} accent={accents.light} />
            <SceneButton entity="scene.guest_bedroom_dark" name="Guest bedroom dark" icon={Moon} accent={accents.neutral} />
            <SceneButton entity="scene.idol_lights_on" name="Idol lights on" icon={Sparkles} accent={accents.light} />
            <SceneButton entity="scene.idol_lights_off" name="Idol lights off" icon={Moon} accent={accents.neutral} />
          </Grid>
        </Section>

        <Section title="Entrance">
          <Grid>
            <CameraTile entity="camera.entrance_doorbell_live_view" name="Doorbell" />
            <StateTile entity="lock.entrance_gate" name="Gate" />
            <SensorTile entity="binary_sensor.front_door_motion" name="Front door" />
            <SensorTile entity="binary_sensor.g5_bullet_motion" name="Entrance" />
          </Grid>
        </Section>

        <Section title="Outside">
          <Grid>
            <CameraTile entity="camera.front_yard_high_resolution_channel" name="Front yard" />
            <CameraTile entity="camera.backyard_high_resolution_channel" name="Backyard" />
            <LightTile entity="light.outdoor_flood_lights" name="Flood lights" />
            <LightTile entity="light.outdoor_fence_light" name="Fence" />
            <LightTile entity="light.outdoor_permanent_light" name="Permanent lights" />
            <LightTile entity="light.outdoor_decoration_light_2" name="Decoration" />
            <LightTile entity="light.tz3000_ckkbyyn6_ts0001_4" name="Front yard" />
            <LightTile entity="light.loft_recess_light" name="Backyard wall" />
          </Grid>
        </Section>

        <Section title="Garage and energy">
          <Grid>
            <StateTile entity="cover.garage_garage_door_garage_door" name="Garage door" />
            <StateTile entity="lock.garage_garage_door_lock" name="Garage lock" />
            <SensorTile entity="sensor.my_home_solar_power_2" name="Solar" precision={2} trend={24} accent={accents.light} />
            <SensorTile entity="sensor.my_home_load_power_2" name="Home use" precision={2} trend={24} accent={accents.climate} />
            <SensorTile entity="sensor.my_home_grid_power" name="Grid" precision={2} trend={24} accent={accents.cover} />
            <SensorTile entity="sensor.my_home_battery_power_2" name="Powerwall" precision={2} trend={24} accent={accents.scene} />
            <SensorTile entity="sensor.my_home_percentage_charged" name="Powerwall charge" precision={0} trend={24} tone={lowBattery} accent={accents.scene} />
            <SensorTile entity="sensor.indoor_thermometer_temperature" name="Garage" trend={24} accent={accents.fan} />
          </Grid>
        </Section>

        <Section title="Safety">
          <Grid>
            <WatchTile
              name="Water leaks"
              icon={Droplets}
              okText="All dry"
              entities={[
                { entity: 'binary_sensor.kitchen_water_leak_sensor', name: 'Kitchen' },
                { entity: 'binary_sensor.guest_bathroom_water_leak_sensor', name: 'Guest bathroom' },
                { entity: 'binary_sensor.laundry_room_water_leak_sensor', name: 'Laundry room' },
                { entity: 'binary_sensor.master_bathroom_left_sink_sensor', name: 'Master bath, left sink' },
                { entity: 'binary_sensor.master_bathroom_right_sink_sensor', name: 'Master bath, right sink' },
              ]}
            />
            <StateTile entity="alarm_control_panel.alarmo" name="Alarm" />
            <SensorTile entity="sensor.living_room_downstairs_thermostat_cloud_outdoor_temperature" name="Outside" trend={24} accent={accents.fan} />
            <SensorTile entity="sensor.living_room_downstairs_thermostat_cloud_outdoor_humidity" name="Outside humidity" precision={0} />
          </Grid>
        </Section>
      </div>
    </DashboardShell>
  )
}
