import { BookOpen, Droplets, Gamepad2, Moon, Snowflake, Sun } from 'lucide-react'
import DashboardShell from '../home/components/DashboardShell'
import {
  ClimateTile,
  FanTile,
  Grid,
  HeaderBar,
  LightTile,
  RoomSummary,
  SceneButton,
  Section,
  SensorTile,
  WatchTile,
  accents,
} from '../home/tiles'

const masterLights = [
  'light.master_bedroom_left_light',
  'light.master_bedroom_right_light',
  'light.master_bedroom_night_stand',
  'light.master_bedroom_master_bedroom_fan',
]
const tatanLights = ['light.smart_wi_fi_switch', 'light.tatan_bedroom_night_light']
const loftLights = ['light.smart_dimmer_switch_3_way', 'light.smart_switch_single_pole_3_way', 'light.loft_stair_light', 'light.christmas_tree_light']

/**
 * Upstairs: the bedrooms, the loft, the office, and the bathrooms, with the
 * bedtime scenes first. It dims earlier and deeper than downstairs, for a
 * tablet in a hallway outside bedrooms.
 */
export default function UpstairsDashboard() {
  return (
    <DashboardShell theme="dusk">
      <div className="mx-auto max-w-7xl space-y-10 px-4 py-6 sm:px-8 sm:py-10">
        <HeaderBar
          title="Upstairs"
          weather="weather.forecast_home"
          people={['person.prasenjit_purohit', 'person.srabanti_purohit', 'person.areen_purohit']}
        />

        <Section title="Scenes">
          <Grid>
            <SceneButton entity="scene.time_to_sleep_master" name="Bedtime" icon={Moon} accent={accents.climate} />
            <SceneButton entity="scene.time_to_sleep_tatan" name="Tatan’s bedtime" icon={Moon} accent={accents.climate} />
            <SceneButton entity="scene.tatan_reading" name="Tatan reading" icon={BookOpen} accent={accents.light} />
            <SceneButton entity="scene.time_to_play" name="Time to play" icon={Gamepad2} accent={accents.media} />
            <SceneButton entity="scene.bright_loft" name="Bright loft" icon={Sun} accent={accents.light} />
            <SceneButton entity="scene.dark_loft" name="Loft dark" icon={Moon} accent={accents.neutral} />
            <SceneButton entity="scene.super_cool_upstairs" name="Cool upstairs" icon={Snowflake} accent={accents.cooling} />
          </Grid>
        </Section>

        <Section title="Master bedroom" aside={<RoomSummary lights={masterLights} temperature="sensor.upstairs_thermostat_current_temperature" />}>
          <Grid>
            <ClimateTile entity="climate.upstairs_thermostat_t6_pro_thermostat" name="Upstairs thermostat" />
            <LightTile entity="light.master_bedroom_left_light" name="Left" />
            <LightTile entity="light.master_bedroom_right_light" name="Right" />
            <LightTile entity="light.master_bedroom_night_stand" name="Night stand" />
            <LightTile entity="light.master_bedroom_master_bedroom_fan" name="Fan light" />
            <FanTile entity="fan.master_bedroom_master_bedroom_fan" name="Ceiling fan" />
            <SceneButton entity="scene.master_bedroom_dark" name="Bedroom dark" icon={Moon} accent={accents.neutral} />
          </Grid>
        </Section>

        <Section title="Tatan’s bedroom" aside={<RoomSummary lights={tatanLights} />}>
          <Grid>
            <LightTile entity="light.smart_wi_fi_switch" name="Recess lights" />
            <LightTile entity="light.tatan_bedroom_night_light" name="Night light" />
            <SceneButton entity="scene.tatans_bedroom_dark" name="Bedroom dark" icon={Moon} accent={accents.neutral} />
          </Grid>
        </Section>

        <Section title="Loft" aside={<RoomSummary lights={loftLights} />}>
          <Grid>
            <LightTile entity="light.smart_dimmer_switch_3_way" name="Recess lights" />
            <LightTile entity="light.smart_switch_single_pole_3_way" name="Corridor" />
            <LightTile entity="light.loft_stair_light" name="Stairs" />
            <LightTile entity="light.christmas_tree_light" name="Christmas tree" />
          </Grid>
        </Section>

        <Section title="Office" aside={<RoomSummary lights={['light.office_office_lights']} temperature="sensor.office_office_presence_sensor_temperature" />}>
          <Grid>
            <ClimateTile entity="climate.smart_space_heater" name="Space heater" />
            <LightTile entity="light.office_office_lights" name="Lights" />
            <LightTile entity="light.smart_space_heater" name="Heater light" />
            <SensorTile entity="binary_sensor.office_office_presence_sensor_occupancy" name="Presence" />
            <SensorTile entity="sensor.office_office_presence_sensor_temperature" name="Temperature" trend={24} accent={accents.heating} />
            <SensorTile entity="sensor.office_office_presence_sensor_humidity" name="Humidity" precision={0} trend={24} accent={accents.fan} />
            <SceneButton entity="scene.bright_office" name="Bright office" icon={Sun} accent={accents.light} />
            <SceneButton entity="scene.dark_office" name="Office dark" icon={Moon} accent={accents.neutral} />
          </Grid>
        </Section>

        <Section title="Bathrooms and laundry">
          <Grid>
            <LightTile entity="light.common_bath_recess_light" name="Common bath" />
            <SensorTile entity="binary_sensor.common_bath_motion_sensor" name="Common bath" />
            <WatchTile
              name="Water leaks"
              icon={Droplets}
              okText="All dry"
              entities={[
                { entity: 'binary_sensor.master_bathroom_left_sink_sensor', name: 'Master bath, left sink' },
                { entity: 'binary_sensor.master_bathroom_right_sink_sensor', name: 'Master bath, right sink' },
                { entity: 'binary_sensor.laundry_room_water_leak_sensor', name: 'Laundry room' },
              ]}
            />
          </Grid>
        </Section>
      </div>
    </DashboardShell>
  )
}
