# my-home

my-home is a personal project for home automation, an AI assistant, and voice conversations at home. The current app provides a Go API, a React dashboard, and service health and build information. You can type to the Agent or talk to it hands-free.

## Local development

Use Go 1.26.12+, Node.js 26, and npm.

```bash
make install-deps
make init        # asks for each setting; `make init ARGS=-y` accepts every default
make dev-all
```

`my-home init` writes `config.yaml` for settings and `.env` for API keys and tokens. It shows each default in brackets: my-home's default, or the current value when the files already exist. Press Enter to keep it. Keys and tokens are read without echo, and `.env` is readable only by you. A rerun keeps settings it doesn't ask about, and other variables in `.env`. `-y` accepts every default without asking and creates only missing files. Add `--force` to rewrite existing files with their current values.

Create an account to sign in with, then open the dashboard at [localhost:8080](http://localhost:8080). The Go server proxies UI requests to Vite during development and handles API requests under `/api`.

```bash
go run . user add <username> --admin
```

| Command | Purpose |
| --- | --- |
| `make init` | Set up `config.yaml` and `.env` |
| `make dev` | Start the Go server with Vite proxy support |
| `make dev-ui` | Start the Vite development server |
| `make test` | Run Go tests |
| `make lint` | Run Go vet |
| `make lint-ui` | Run ESLint |

## First run

If `config.yaml` and the SQLite database (`data/my-home.db`) both don't exist, `my-home serve` starts in setup mode instead of failing. It prints a one-time setup code and serves a setup page at the usual address:

```text
my-home has no config file or database yet, so it is starting in setup mode.
  Open:        http://localhost:8080
  Setup code:  K7QF-9XPD
```

Open the page, enter the code, and fill in the first admin account, the app address, and optionally Home Assistant and the Agent’s API keys. **Save and start my-home** creates the admin, writes `config.yaml` and `.env` (readable only by you), and starts the app in the same process; the page then sends you to it. The code proves you can reach the machine, so nobody else on the network can configure it. To choose it yourself, for example in Docker, set `MY_HOME_SETUP_CODE` (at least 8 characters) and it is used instead of a generated one, and not printed. After 10 wrong codes the page stops answering until you restart. If you stop the server first, nothing is written. If either file already exists, setup mode does not start. `my-home init` remains the terminal alternative.

## Accounts

Everyone signs in with a username and password. There are two roles: a **user** can use dashboards, the Agent, and tasks, and an **admin** can also manage accounts on the **People** page. my-home has no page for creating the first admin, so the first visitor to a new server cannot make themselves admin. Create it on the server:

```bash
my-home user add alice --admin --name "Alice"   # asks for the password twice, without echo
my-home user list
my-home user reset-password alice               # also signs alice out everywhere
docker exec -it my-home my-home user add alice --admin
```

Accounts live in the same SQLite file as tasks (`tasks.database_path`), and the commands work while the server runs. A password needs at least 12 characters, and is stored as an argon2id hash. After five wrong passwords for one username, or twenty from one address, each further attempt waits twice as long as the last, up to 15 minutes.

On **People**, an admin adds someone and passes on the temporary password my-home generates, which that person replaces when they first sign in. An admin can also change a name or role, set a new temporary password, sign someone out everywhere, and disable or delete an account. my-home always keeps at least one active admin, and admins cannot disable or delete themselves. Disabling or deleting someone also ends anything they have open, such as a dashboard's live stream, within 30 seconds. Each change is logged with the admin who made it.

A sign-in lasts while the device is used at least once every 30 days, for up to 90 days, so a wall tablet stays signed in. Under **Settings**, you can change your password, which signs out your other devices, and sign out any device. Over HTTPS the session cookie is `__Host-my_home_session` and Secure. Over plain HTTP on the LAN, where a Secure cookie cannot be set, it is `my_home_session`. Every API route except `/api/auth/login`, `/api/auth/me`, and `/api/dashboards/manifest` needs a session.

## Backup and restore

An admin backs up and restores everything my-home stores on the **Backup** page, or on the server:

```bash
my-home backup                                   # writes my-home-backup-<time>.zip
docker exec my-home my-home backup --out - > my-home-backup.zip
```

A backup is a zip file holding one JSON file with every account, task, template, and run. Either the zip file or the JSON file restores. It leaves out sign-ins, and `config.yaml` and `.env`, so back those up separately. The file holds password hashes: keep it somewhere safe. A backup made by an older version restores into a newer one. A newer one is refused.

Restoring wipes everything on the server and replaces it with the backup. my-home first saves the data it replaces in a `backups` folder next to the database, keeping the last three copies, and everyone signs in again afterwards. On the **Backup** page, a server that already holds data asks for your password. On a new server, create an admin with `my-home user add <username> --admin`, sign in, and restore: you then sign in with an account from the backup. The page takes backups of up to 100 MB. A command-line restore takes any size, but only while the server is stopped:

```bash
docker compose stop my-home
docker compose run --rm -v ./my-home-backup.zip:/backup.zip:ro my-home restore /backup.zip
docker compose start my-home
```

## Home Assistant

Give my-home its own Home Assistant user that isn't an administrator. The token can do whatever its user can, and an administrator's token can also change Home Assistant's settings, add integrations, and read every secret Home Assistant holds.

1. In Home Assistant, open **Settings › People**, add a person such as `my-home`, turn on **Allow login**, and leave **Administrator** off.
2. Log in to Home Assistant as that user, open the profile's **Security** tab, and create a **Long-lived access token**. [Home Assistant token documentation](https://contributors.home-assistant.io/core/internals/auth-api/#long-lived-access-tokens)

my-home checks whose token it has. If it's an administrator's, the server logs a warning and admins see one on the Tasks page.

Add the local URL and token to the server’s `.env` file. If the hostname does not resolve from the Go server, use the local IP address.

```dotenv
HOME_ASSISTANT_URL=http://homeassistant.local:8123
HOME_ASSISTANT_TOKEN=your_long_lived_access_token
```

Run `make run`. The dashboard shows whether the server is connected to Home Assistant. The token needs permission to control the entities your tasks use.

Go keeps one connection to Home Assistant’s `/api/websocket` for the whole server. It authenticates, subscribes to `state_changed`, loads current states into a cache, and reconnects with backoff. Tasks and the Agent read entity states from this cache. [Home Assistant WebSocket API](https://contributors.home-assistant.io/core/internals/websocket-api/#subscribe-to-events)

## Agent proof of concept

The Agent runs on OpenAI or on Claude, one at a time. Choose the provider in `config.yaml` (or with `APP_AGENT_PROVIDER`), and put its API key in the server’s `.env` file.

```yaml
agent:
  provider: anthropic   # or openai, the default
  model: ""             # optional: overrides OPENAI_MODEL or ANTHROPIC_MODEL
```

```dotenv
ANTHROPIC_API_KEY=your_api_key_here   # for provider: anthropic
OPENAI_API_KEY=your_api_key_here      # for provider: openai
```

The model is `agent.model` if set, else `ANTHROPIC_MODEL` or `OPENAI_MODEL`, else the provider’s default: `claude-opus-5-5` for Anthropic and `gpt-6.1-terra` for OpenAI. Any model with tool use works. For faster voice replies on Claude, try `claude-sonnet-5-5`. Restart the server after changing the provider. [Anthropic API keys](https://console.anthropic.com/settings/keys) · [OpenAI API keys](https://developers.openai.com/api/docs/quickstart#create-and-export-an-api-key)

Run `make run`, open [localhost:8080/agent](http://localhost:8080/agent), and select **New session**. Try asking for the current time or the app version to exercise the native tools. Expand **Tools used** on a reply to see which tools ran. **Close session** removes its history and cancels an in-flight turn. A session belongs to the person signed in, can be reopened by refreshing the same tab, and expires after 30 minutes of inactivity. Each person can keep 4 sessions open, and send 20 messages in quick succession, then one every 10 seconds. Sessions live in Go memory and expire on server restart.

To add MCP tool servers, set `AGENT_MCP_SERVERS` to a JSON array of named Streamable HTTP endpoints. `tokenEnv` is optional and names a separate server environment variable containing the endpoint’s bearer token. Use endpoints you trust to execute tool calls and return data to the model. [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)

```dotenv
AGENT_MCP_SERVERS='[{"name":"local-tools","url":"http://127.0.0.1:8000/mcp"},{"name":"private-tools","url":"https://mcp.example.com/mcp","tokenEnv":"PRIVATE_MCP_TOKEN"}]'
PRIVATE_MCP_TOKEN=your_optional_mcp_token_here
```

The browser talks to Go. Go calls the Anthropic Messages API or the OpenAI Responses API, discovers and invokes tools on configured MCP servers, and passes text or structured results back to the model. Go keeps the session and replays its context on each turn, rather than relying on conversation state at the provider (OpenAI requests use `store: false`). With Claude, Go marks the instructions, tools, and conversation for prompt caching. `ANTHROPIC_BASE_URL` and `OPENAI_BASE_URL` point at a compatible proxy if needed. For local testing, set `APP_SERVER_HOST=127.0.0.1` to keep the agent endpoints on your machine.

## Talking to the Agent

The Agent page has a **Text** and a **Voice** mode. Voice needs a Gemini API key for speech, as well as the Agent's provider key above, in the server's `.env` file.

```dotenv
GEMINI_API_KEY=your_api_key_here
```

Start or restart the server, open [localhost:8080/agent](http://localhost:8080/agent), start a session, switch to **Voice**, select **Start talking**, and allow microphone access. Speak naturally. When you pause for about a second, the page sends what you said to the Agent, which answers in a sentence or two and reads the answer aloud, then listens again. Select **Interrupt** to stop an answer, or **End** to stop listening. Typed and spoken messages share one session, and spoken ones are marked with a microphone, so you can switch modes mid-conversation.

The browser detects speech and pauses, and streams each utterance to Go over one WebSocket for the whole conversation. Go sends the audio to Gemini Transcribe Live 1, passes the transcript to the Agent with an instruction to answer briefly for speech, and reads the answer with Gemini 3.8 Flash-Lite TTS. Each utterance is limited to 30 seconds, and listening stops after 3 minutes of quiet or 30 minutes in all. This app does not save recordings. Transcripts live only in the Agent session, in memory.

Microphone access requires localhost or HTTPS. Use headphones in a noisy room, or the answer's echo can be heard as speech. For local testing, use `APP_SERVER_HOST=127.0.0.1` to keep the voice endpoint on the local machine.

## Tasks

Describe an automation in Agent chat, such as “turn off the office desk light in 20 minutes if it’s on.” The agent finds entity IDs, previews the definition, and saves a task. The task runtime inside `my-home serve` runs it later, even after the chat closes or the server restarts. Open [localhost:8080/tasks](http://localhost:8080/tasks) to see tasks, upcoming runs, run traces, and Home Assistant connectivity. You can pause, resume, or cancel a task there.

Tasks can run once, on a fixed interval, on a daily or weekly calendar in a chosen time zone, or when a Home Assistant entity changes state, such as “when office motion turns on, turn on the desk light if the office is occupied, at most once every 5 minutes.” Repeating and event-driven tasks need a stop rule: a run limit, an end time, or an explicit “never stop.” Tasks can also set thermostats with `climate.set_temperature`, converting °C and °F to the unit Home Assistant uses. A change that happens while my-home is disconnected from Home Assistant does not trigger a task, and timer runs missed while the server was down are recorded as missed instead of run late.

Ask the Agent to change a task (“move it to 8 a.m.,” “stop after five more runs”) or copy it (“the same for the living room”). A change saves a new revision that applies to future runs, and runs already queued keep the revision they were admitted under. The task page lists every revision and what changed, and **Dry run** shows what a run would do now without calling Home Assistant.

A task's steps can wait, such as “turn the light off, then back on 10 minutes later” or “once the door closes, turn off the light, giving up after an hour,” and can repeat a sequence a fixed number of times. A waiting run is saved, so a restart continues the wait from its original deadline and never repeats an action that already ran. The **Tasks** entry in the navigation shows a count of failed, partial, uncertain, missed, and blocked outcomes until you acknowledge them.

Ask the Agent to alert you when a task has a problem (“and tell my phone if it fails”). It adds a Home Assistant `notify` service, which sends one notification per problem, at most hourly per task. A failed notification is recorded on the task page and is not retried. Templates are reusable tasks with typed parameters. my-home ships two: turn a light off after a delay, and turn a light off every night. Ask the Agent to use one, or to save a task as a new template (“save that as a template for any light”). Each template change saves a new version, and a task records the template version and values it was created from.

Tasks are stored in SQLite at `tasks.database_path`. Tasks can call only the services in `tasks.allowed_actions`, on entities that match `tasks.allowed_entities`, and notify only through `tasks.allowed_notifications` (by default `notify.persistent_notification` and `notify.mobile_app_*`). Anyone signed in can create tasks through the Agent, and pause, resume, or cancel any task. [Task system design](TASK_SYSTEM_DESIGN.md)

Set `OPENAI_BASE_URL` to send Responses API requests to a compatible proxy or a local test server instead of `https://api.openai.com/v1`.

## Dashboards

Dashboards show your home live and let you control it. Each opens full-screen at its own address, such as [localhost:8080/d/entities](http://localhost:8080/d/entities), for a wall tablet or a phone. The **Dashboard** page lists them, under the server's status. They update the moment something changes in Home Assistant, without reloading. When the server is redeployed, an open dashboard reloads itself to pick up the new code.

Dashboards are written in code, not configured in the UI. To add one, write a component in `ui/src/dashboards/` and list it in `ui/src/dashboards/index.ts`. Inside it, `useEntity('light.kitchen')` returns that entity live, and `useCallService()` changes it. The page streams only the entities its components use, so a dashboard never lists them separately. **All entities** (`/d/entities`) lists every entity, which helps when looking up IDs. **Downstairs** (`/d/downstairs`) and **Upstairs** (`/d/upstairs`) are the dashboards for each floor, and models for others.

**Climate** (`/d/climate`) is drawn as one scene rather than tiles. The two thermostats and the office space heater sit over a sky that follows `sun.sun` and the Open-Meteo weather: sunrise and dusk colours, clouds, rain, snow, fog, and lightning. The scene also shows what the heating is doing. A zone's windows in the drawn house glow amber while it heats and icy blue while it cools. The chimney smokes while any zone heats, and snow settles when it snows or freezes. On a computer or a tablet on its side, both thermostats get a dial, with the house between them. On an upright tablet or a phone, you swipe between zones, or tap one in the zones tray. Tablets fit the page on one screen; phones scroll. The zones and entities are listed at the top of `ui/src/dashboards/climate/zones.ts`.

**Lights** (`/d/lights`) draws the whole house as one glass-fronted cutaway under the same sky: two storeys and the garage, each room lit by its own lights in their real colour and brightness, with the light falling on the ground outside. The yard shows the eaves string, flood lights, fence lights, lamp post, and backyard wall light. Tap a room for its lights (switch, dim, warm to cool white, colour) and its scenes; hold a room to switch all its lights. The shortcuts run this home's scripts and most-used scenes. The ones used around the current hour, going by a month of the logbook, come first, marked Now. Wind down, Downstairs off, and Away run only when held, so a stray tap does not. The page also points out sunset with the outside lights off, and office lights on with nobody there (from its presence sensor). On a phone, swipe the house, or use the tabs, to go from Upstairs to Downstairs to Outside. Rooms, lights, and shortcuts are listed in `ui/src/dashboards/lights/rooms.ts` and `shortcuts.ts`. The WiZ bulbs, which duplicate other lights, are left out.

**Security** (`/d/security`) draws the property from the street under the same sky: the entrance gate and driveway, the garage, the house, the back porch, and the backyard fence. Each lock, door, and window has a marker where it really is, green when shut and amber or red when open or unlocked. Each outdoor camera's view is a faint cone, which turns amber while it sees something. The page's colours follow the alarm. While Home Alarm or Alarmo is set, a dome stands over the house: blue for Home, indigo for Night, deep blue with a sweep for Away. It pulses amber during the entry delay and turns red when the alarm goes off. A water leak, or a smoke or CO alarm a camera hears, turns the page red too. A garage left with its remotes on, or a window left open, counts as a problem only after dark or while the alarm is set. Down the side are the ways in, and the last 12 hours of camera detections, doorbell rings, doors, and the alarm. Below them is the camera strip, with grey-green night vision when a camera sees in the dark; tap a camera to watch it large. When the doorbell rings, its camera fills the screen for a minute, and a dimmed wall tablet wakes. Around sunset, the page lists what is still open, and it mentions the alarm left off when everyone is out or late at night. It only shows these things: nothing on it locks, opens, or arms anything. The property is listed in `ui/src/dashboards/security/site.ts`. Preview it with `state=` (`secure`, `open`, `home`, `night`, `away`, `arming`, `pending`, `triggered`, or `leak`) and `ring`, as in `/d/security?demo&state=away&time=22:00`.

A switcher floats at the top of Climate, Lights, and Security, to go straight from one to another. It keeps `?kiosk`, `?demo`, and the preview's time and weather, so a wall tablet stays a wall tablet.

Add `?demo` to try a dashboard against a pretend home instead of Home Assistant, if it has one (`preview` in `ui/src/dashboards/index.ts`). On the Climate and Lights dashboards, preview any weather with `weather=` (a Home Assistant condition, such as `snowy`), `time=HH:MM`, `temp=`, and `wind=`, as in `/d/climate?demo&weather=lightning-rainy&time=20:00` or `/d/lights?demo&time=18:30`.

```tsx
const kitchen = useEntity('light.kitchen')
const callService = useCallService()
// Shows "on" at once, until Home Assistant confirms or 5 seconds pass.
callService('light', 'turn_on', { entity_id: 'light.kitchen' }, { 'light.kitchen': { state: 'on' } })
```

Build dashboards from the tiles in `ui/src/home/tiles/`: `LightTile` (tap to switch, drag to dim, glows in the light's colour), `SwitchTile`, `FanTile` (speeds), `ClimateTile` (setpoint and modes), `CoverTile` (blinds and garage doors, which move only from their own buttons), `MediaTile` (with album art), `SensorTile` (readings and binary sensors, with optional `tone` thresholds and a `trend` line of recent history), `SceneButton`, `CameraTile` (a snapshot every 10 seconds; tap to watch it large), `StateTile` (locks, the alarm, a garage door, or a vacuum, shown but not controlled), and `WatchTile` (many sensors in one tile, such as every leak sensor, red when one turns on), laid out with `Grid`, `Section`, `HeaderBar` (clock, weather, who's home), and `RoomSummary`. Each takes an entity ID and reads the rest from Home Assistant, so `<LightTile entity="light.kitchen" />` is a complete tile. `DashboardShell` takes a `theme`: `night`, `warm`, `forest`, or `dusk`. The **Tile gallery** (`/d/gallery`) shows every tile against a pretend home, so you can try them, and design new dashboards, without touching real devices.

If the page loses the server, or the server loses Home Assistant, the dashboard dims, ignores taps, and says so at the top, rather than showing old states as current. A failed change goes back to Home Assistant's state and shows why.

### On a wall tablet

Add `?kiosk` to a dashboard's address, such as `/d/kitchen?kiosk`, or choose **Open as wall tablet** on the dashboards page. In kiosk mode the dashboard:

- keeps the screen on, and goes full-screen on the first tap where the browser allows it
- dims from 22:30 to 06:30. The first tap on a dimmed screen only wakes it, so nothing is switched by someone feeling their way in the dark. It stays bright for a minute after the last tap.
- scrolls back to the top after two minutes untouched
- reloads once a day at 03:30 if nobody is using it, so a tablet left on for weeks starts fresh
- moves its content a pixel or two every five minutes, against burn-in on OLED screens

Change any of these for one dashboard with `kiosk` in its entry in `ui/src/dashboards/index.ts`, such as `kiosk: { dim: { from: '21:00', to: '07:00', brightness: 0.15 } }` or `dim: false`.

To install a dashboard, open it in kiosk mode and use **Add to Home Screen** (Safari's share menu on an iPad, or Chrome's menu on Android). It then opens full-screen, straight into that dashboard.

Browsers keep a page's screen awake only over HTTPS, or on the machine running my-home. At an address such as `http://192.168.1.20:8080`, the dashboard says the screen may turn off. Either serve my-home over HTTPS, for example through [Cloudflare Tunnel](#cloudflare-tunnel) or behind a reverse proxy such as Caddy, or turn off the tablet's auto-lock: **Settings › Display & Brightness › Auto-Lock › Never** on an iPad, or a stay-awake or kiosk browser setting on Android. On iPad, **Guided Access** also keeps the tablet on the dashboard.

Dashboards can call only the services in `dashboard.allowed_actions`, on entities that match `dashboard.allowed_entities`, unless the entity's device class is in `dashboard.blocked_device_classes`. A pattern is an exact name, or a prefix ending in `*`: `light.*` matches a domain, and `*` matches everything. The defaults allow lights, switches, fans, covers, climate, media players, `input_boolean`, and `scene.turn_on` on any entity. They leave out locks, alarm panels, and scripts. Scripts dashboards may run are named one by one in `dashboard.allowed_scripts` (by default none): `script.turn_on` and `script.turn_off` are allowed on those, and only those, without adding `script.*` to `allowed_actions`. A script can do anything, so list only ones you would put on a wall. Covers include garage doors and gates, so `dashboard.blocked_device_classes` (by default `[garage, gate, door]`) refuses them, whatever the entity is called. Set it to `[]` to open your garage from a dashboard. To narrow dashboards further, replace `*` in `allowed_entities` with the entities dashboards may control, such as `[light.*, cover.living_room_blinds]`. Anyone signed in can use a dashboard.

The browser never talks to Home Assistant. `GET /api/home/stream` sends Server-Sent Events: a `snapshot` of the requested entities (`?entities=light.kitchen,sensor.hall_temperature`, or all of them), then a `state` event per change and a `status` event when the Home Assistant connection changes. After Home Assistant reconnects it sends a new snapshot. `POST /api/home/services/{domain}/{service}` calls a service. Its JSON body must name targets in `entity_id`. Areas, devices, and other targets are refused, because the allowlist cannot see what they reach. Requests from other websites are refused. `GET /api/home/entities/{entity_id}/picture` serves an entity's picture, such as a camera snapshot or album art, which needs Home Assistant's token, for entities that match `dashboard.allowed_pictures` (default: all). `GET /api/home/entities/{entity_id}/history?hours=24` returns recent numeric values for trend lines. `GET /api/home/entities/{entity_id}/forecast?type=daily` returns a weather entity's forecast (`daily`, `hourly`, or `twice_daily`) from `weather.get_forecasts`, kept for 10 minutes. `GET /api/home/activity?entities=a,b&hours=12` returns what happened to up to 40 entities in the last 1 to 48 hours, newest first (the 100 most recent changes). That means each event of an event entity, such as a camera's detection or a doorbell ring, each time a binary sensor turned on, and every change of anything else.

## Build and run

```bash
make build
./build/my-home serve
```

The build embeds the React UI from `ui/dist` in the Go executable. Run `./build/my-home version` to print build metadata. Run `./build/my-home init --path <directory>` to create local configuration files.

### Docker

Each release publishes an image for `linux/amd64` and `linux/arm64` to Docker Hub as [`prasenjitnet/my-home`](https://hub.docker.com/r/prasenjitnet/my-home), tagged with the version (`1.4.2`), the minor version (`1.4`), and `latest`.

```bash
docker run -d --name my-home -p 8080:8080 \
  -v "$PWD/config.yaml:/app/config.yaml:ro" \
  -v "$PWD/.env:/app/.env:ro" \
  -v my-home-data:/data \
  prasenjitnet/my-home:latest
```

The image reads `config.yaml` and `.env` from `/app`. Both are optional: without them it runs on its defaults and `APP_*` variables, which you can also pass with `-e`. The task database is kept at `/data/my-home.db`, so mount a volume at `/data` to keep tasks when the container is replaced. The image runs as a non-root user (UID 65532). A bind-mounted data directory must be writable by that user.

Each release is signed with [cosign](https://docs.sigstore.dev/cosign/) by the release workflow, which runs from `main`, with no key to keep, and each archive comes with an SPDX bill of materials (`.sbom.json`). To check a download, put it next to `checksums.txt` and `checksums.txt.sigstore.json` from the release, and run:

```bash
cosign verify-blob \
  --certificate-identity 'https://github.com/prasenjit-net/my-home/.github/workflows/release.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --bundle checksums.txt.sigstore.json checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

To check an image:

```bash
cosign verify prasenjitnet/my-home:1.4.2 \
  --certificate-identity 'https://github.com/prasenjit-net/my-home/.github/workflows/release.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### Home Assistant add-on

my-home also runs as a Home Assistant add-on, which starts with Home Assistant, is restarted by the Supervisor's watchdog if it stops answering, and updates from the add-on store. In **Settings › Add-ons › Add-on Store › ⋮ › Repositories**, add this repository's URL, install **my-home**, and start it. [my_home/DOCS.md](my_home/DOCS.md) walks through the first start.

The add-on opens in Home Assistant's sidebar through [ingress](https://developers.home-assistant.io/docs/add-ons/presentation#ingress), for admins, with no setup code on the first start because Home Assistant has already signed them in. The Supervisor's proxy (172.30.32.2) is the only address trusted to say a request came that way, so the same headers sent to the add-on's published port do nothing. The UI's URLs are relative to the `<base href>` in `index.html`, which the server rewrites to Home Assistant's path, and the session cookie is limited to that path. The add-on's own port is off until you give it a host port on the Network tab.

An add-on is recognized by the `SUPERVISOR_TOKEN` the Supervisor sets. In that mode my-home reaches Home Assistant through the Supervisor, so there is no URL or token to make, keeps its files in `/data`, and always listens on 8080 inside the add-on: change the port on the add-on's **Network** tab. The add-on's image is `prasenjitnet/my-home-addon` ([Dockerfile.addon](Dockerfile.addon)), published with each release. The add-on's `version` in `my_home/config.yaml` must name a released tag, so the release workflow sets it, and adds the release's changes to `my_home/CHANGELOG.md`, as its last step, once the image is published. It pushes that commit to `main`, or opens a pull request if `main` is protected. To do the same by hand, run `.github/scripts/bump-addon-version.sh <version> <previous tag>`.

### Cloudflare Tunnel

[Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/) serves my-home at your own domain over HTTPS. `cloudflared` connects out to Cloudflare, so no port is opened on your router.

Everyone signs in (see [Accounts](#accounts)). For a second check before anyone reaches the sign-in page, you can put a [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/) application in front of the hostname, with a policy that allows only your household's email addresses. A Cloudflare [rate limiting rule](https://developers.cloudflare.com/waf/rate-limiting-rules/) on `POST /api/auth/login` slows down guessing before it reaches my-home.

1. In the Cloudflare dashboard, open **Zero Trust › Networks › Tunnels**, create a tunnel with the **Cloudflared** connector, and copy its token.
2. Add a **public hostname** such as `home.example.com`, with service type **HTTP** and URL `my-home:8080`.
3. Next to [docker-compose.yml](docker-compose.yml), put your `config.yaml` and `.env`, and a `cloudflared.env` containing `TUNNEL_TOKEN=<token>`. Set `app.url` in `config.yaml` to `https://home.example.com`.
4. Run `docker compose up -d`, then create an admin with `docker compose exec my-home my-home user add <username> --admin`.

The Compose file runs both containers with a read-only filesystem, no Linux capabilities, and no published port. my-home believes the visitor's address in `CF-Connecting-IP` only from `cloudflared`'s fixed address. To reach my-home on your LAN as well, uncomment `ports` in the Compose file.

## Configuration

The service reads `config.yaml` from the working directory by default. Use `--config` to select a different file. Environment variables with the `APP_` prefix override YAML values. The service also reads `.env` and `.env.local` to fill in unset variables.

| Variable | Purpose |
| --- | --- |
| `APP_APP_NAME` | Application display name |
| `APP_APP_ENV` | Application environment |
| `APP_SERVER_PORT` | HTTP port |
| `APP_LOGGING_LEVEL` | Log level |
| `APP_UI_DEVPROXYURL` | Vite URL used in development mode |
| `APP_SERVER_ALLOWEDHOSTS` | Extra host names the server answers to, comma-separated |
| `APP_SERVER_CLIENTIPHEADER` | Header a proxy reports the visitor's address in, such as `CF-Connecting-IP` |
| `APP_SERVER_TRUSTEDPROXIES` | Addresses or CIDR ranges of proxies whose header is believed, comma-separated |

The server answers only to the host name in `app.url`, `localhost`, IP addresses, and private names ending in `.local`, `.home.arpa`, `.internal`, or `.localhost`. Any other host gets `421 Misdirected Request`, which stops a hostile web page from reaching my-home by [DNS rebinding](https://en.wikipedia.org/wiki/DNS_rebinding). Add other names you use, such as `myhome.lan`, to `server.allowedHosts`. `/livez` answers at any host name, for health checks.

Every response tells the browser to load scripts and styles only from my-home, to refuse being shown in another site's frame, and to allow the microphone but not the camera or location. When `app.url` starts with `https://`, responses also ask browsers to use HTTPS from then on. API responses are never cached by Cloudflare or other shared caches.

### Changing settings while running

Admins can read and change the saved settings over the API: `GET /api/settings` returns them, with secrets shown only as set or not set, and `PUT /api/settings` validates and saves them to `config.yaml` and `.env`, then restarts my-home inside the same process so they take effect. A blank secret keeps the saved one, and `"clear": ["apiKey"]` removes it. The database path is never changed this way. In a Home Assistant add-on, Home Assistant's address and token and the listen address and port are fixed and ignored. The Settings page for this comes next.

## Repository layout

- `cmd/app/` contains the `serve`, `init`, `user`, and `version` commands.
- `internal/api/` contains HTTP handlers, including `/api/health` and `/api/meta`.
- `internal/auth/` keeps accounts and sign-in sessions.
- `internal/config/` and `internal/server/` handle settings and HTTP serving.
- `ui/` contains the React application. `ui/src/home/` holds the live entity store and hooks for dashboards, and `ui/src/dashboards/` the dashboards themselves.
