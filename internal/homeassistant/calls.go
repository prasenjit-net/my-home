package homeassistant

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// dashboardCall is one kind of call my-home's dashboards make: a service, the
// entities it may name, and the service data it may send with them. A request
// goes to Home Assistant only when one of dashboardCalls covers its service,
// every entity it names, and every field it sends.
type dashboardCall struct {
	service  string
	entities []string
	fields   map[string]fieldCheck
}

// fieldCheck says whether a field's value is one the dashboard sends.
type fieldCheck func(value any) bool

// dashboardCalls is everything my-home may ask Home Assistant to do. It is
// code, not configuration: a dashboard that needs another service, entity or
// field adds it here, and TestDashboardCallsMatchTheDashboards fails until the
// two agree.
var dashboardCalls = []dashboardCall{
	// Lights: ui/src/dashboards/lights/lightState.ts acts on the lights in
	// rooms.ts, and runs the scenes there and the shortcuts in shortcuts.ts.
	{service: "light.turn_on", entities: lights, fields: map[string]fieldCheck{
		"brightness_pct":    numberIn(0, 100),
		"color_temp_kelvin": numberIn(1000, 20000),
		"rgb_color":         rgbColor,
	}},
	{service: "light.turn_off", entities: lights},
	{service: "scene.turn_on", entities: scenes},
	{service: "script.turn_on", entities: []string{
		"script.away_mode",
		"script.downstairs_lights_off_except_guest_idol",
		"script.wind_down",
	}},
	{service: "script.turn_on", entities: []string{"script.outdoor_lighting_control"}, fields: map[string]fieldCheck{
		"variables": object(map[string]fieldCheck{"turn_on": boolean}),
	}},

	// Climate: ui/src/dashboards/climate/zones.ts sets the zones' setpoints
	// and modes.
	{service: "climate.set_temperature", entities: thermostats, fields: map[string]fieldCheck{
		"temperature": numberIn(-50, 100),
	}},
	{service: "climate.set_hvac_mode", entities: thermostats, fields: map[string]fieldCheck{
		"hvac_mode": oneOf("heat", "cool", "heat_cool", "auto", "dry", "fan_only", "off"),
	}},
}

var lights = []string{
	"light.christmas_tree_light",
	"light.common_bath_recess_light",
	"light.garage_garage_door_garage_light",
	"light.guest_bathroom_guest_bathroom_bath_light",
	"light.guest_bedroom_floor_light",
	"light.guest_bedroom_guest_bedroom_idol_lights",
	"light.guest_bedroom_guest_bedroom_recess_light",
	"light.living_room_console_light",
	"light.living_room_corridor_light",
	"light.living_room_living_room_chandelier",
	"light.living_room_recess_light",
	"light.living_room_tv_decoration_light",
	"light.loft_recess_light",
	"light.loft_stair_light",
	"light.master_bedroom_left_light",
	"light.master_bedroom_master_bedroom_fan",
	"light.master_bedroom_night_stand",
	"light.master_bedroom_recess_lights",
	"light.master_bedroom_right_light",
	"light.office_desk_light",
	"light.office_floor_light",
	"light.office_recess_light",
	"light.outdoor_decoration_light_2",
	"light.outdoor_fence_light",
	"light.outdoor_flood_lights",
	"light.outdoor_permanent_light",
	"light.range_light",
	"light.smart_dimmer_switch_3_way",
	"light.smart_switch_single_pole_3_way",
	"light.smart_wi_fi_switch",
	"light.tatan_bedroom_night_light",
	"light.tz3000_ckkbyyn6_ts0001",
	"light.tz3000_ckkbyyn6_ts0001_2",
	"light.tz3000_ckkbyyn6_ts0001_3",
	"light.tz3000_ckkbyyn6_ts0001_4",
}

var scenes = []string{
	"scene.bright_dining",
	"scene.bright_guest_bedroom",
	"scene.bright_kitchen",
	"scene.bright_loft",
	"scene.bright_office",
	"scene.christmas_lights_off",
	"scene.christmas_lights_on",
	"scene.dark_loft",
	"scene.dark_office",
	"scene.dining_dark",
	"scene.guest_bedroom_dark",
	"scene.idol_lights_off",
	"scene.idol_lights_on",
	"scene.kitchen_dark",
	"scene.living_room_dark",
	"scene.master_bedroom_dark",
	"scene.movie_time",
	"scene.tatan_reading",
	"scene.tatans_bedroom_dark",
	"scene.time_to_play",
	"scene.time_to_sleep_master",
	"scene.time_to_sleep_tatan",
}

var thermostats = []string{
	"climate.downstairs_thermostat_t6_pro_thermostat",
	"climate.smart_space_heater",
	"climate.upstairs_thermostat_t6_pro_thermostat",
}

// checkDashboardCall says why my-home will not make a call, or returns nil
// when one of dashboardCalls covers it. data holds the service data without
// entity_id.
func checkDashboardCall(action string, entities []string, data map[string]any) error {
	var forService []dashboardCall
	for _, call := range dashboardCalls {
		if call.service == action {
			forService = append(forService, call)
		}
	}
	if len(forService) == 0 {
		return fmt.Errorf("my-home's dashboards do not call %s", action)
	}
	var covering []dashboardCall
	for _, call := range forService {
		if allIn(entities, call.entities) {
			covering = append(covering, call)
		}
	}
	if len(covering) == 0 {
		return fmt.Errorf("my-home's dashboards do not call %s on %s", action, strings.Join(entities, ", "))
	}
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var refused string
	for _, call := range covering {
		bad := firstBadField(call.fields, keys, data)
		if bad == "" {
			return nil
		}
		refused = bad
	}
	return fmt.Errorf("my-home's dashboards do not call %s with that %s", action, refused)
}

func allIn(ids, allowed []string) bool {
	for _, id := range ids {
		if !slices.Contains(allowed, id) {
			return false
		}
	}
	return true
}

func firstBadField(fields map[string]fieldCheck, keys []string, data map[string]any) string {
	for _, key := range keys {
		check, ok := fields[key]
		if !ok || !check(data[key]) {
			return key
		}
	}
	return ""
}

func numberIn(low, high float64) fieldCheck {
	return func(value any) bool {
		n, ok := value.(float64)
		return ok && !math.IsNaN(n) && n >= low && n <= high
	}
}

func oneOf(options ...string) fieldCheck {
	return func(value any) bool {
		s, ok := value.(string)
		return ok && slices.Contains(options, s)
	}
}

func boolean(value any) bool {
	_, ok := value.(bool)
	return ok
}

func rgbColor(value any) bool {
	channels, ok := value.([]any)
	if !ok || len(channels) != 3 {
		return false
	}
	for _, channel := range channels {
		n, ok := channel.(float64)
		if !ok || n < 0 || n > 255 || n != math.Trunc(n) {
			return false
		}
	}
	return true
}

// object accepts a JSON object whose every field passes its check.
func object(fields map[string]fieldCheck) fieldCheck {
	return func(value any) bool {
		m, ok := value.(map[string]any)
		if !ok {
			return false
		}
		for key, item := range m {
			check, ok := fields[key]
			if !ok || !check(item) {
				return false
			}
		}
		return true
	}
}
