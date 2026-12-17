# my-home

my-home is a personal project for home automation, an AI assistant, and voice conversations at home. The current app provides a Go API, a React dashboard, and service health and build information. The Voice page tests speech-to-text and text-to-speech before adding a conversational assistant or home automation.

## Local development

Use Go 1.26.12+, Node.js 26, and npm.

```bash
cp .env.example .env
make install-deps
make dev-all
```

Open the dashboard at [localhost:8080](http://localhost:8080). The Go server proxies UI requests to Vite during development and handles API requests under `/api`.

| Command | Purpose |
| --- | --- |
| `make dev` | Start the Go server with Vite proxy support |
| `make dev-ui` | Start the Vite development server |
| `make test` | Run Go tests |
| `make lint` | Run Go vet |
| `make lint-ui` | Run ESLint |

## Voice proof of concept

Add a Gemini API key to the server's `.env` file.

```dotenv
GEMINI_API_KEY=your_api_key_here
```

Start or restart the server, open [localhost:8080/voice](http://localhost:8080/voice), and allow microphone access. Select **Start recording**, speak, then select **Stop recording**. The page shows the transcript and plays the same words back.

The browser streams microphone audio to Go over a WebSocket. Go sends it to Gemini Transcribe Live 1, passes the finalized transcript to Gemini 3.8 Flash-Lite TTS, and returns a WAV reply. Both Gemini calls run entirely on the server. Each turn is limited to 20 seconds of microphone audio. This app does not save recordings or transcripts.

Microphone access requires localhost or HTTPS. For local testing with a Gemini API key, use `APP_SERVER_HOST=127.0.0.1` to keep the voice endpoint on the local machine.

## Home Assistant light events proof of concept

In Home Assistant, open your profile’s **Security** tab and create a **Long-lived access token**. Use an account that can read your light entities. [Home Assistant token documentation](https://contributors.home-assistant.io/core/internals/auth-api/#long-lived-access-tokens)

Add the local URL and token to the server’s `.env` file. If the hostname does not resolve from the Go server, use the local IP address.

```dotenv
HOME_ASSISTANT_URL=http://homeassistant.local:8123
HOME_ASSISTANT_TOKEN=your_long_lived_access_token
```

Run `make run`, open [localhost:8080/light-events](http://localhost:8080/light-events), and select **Start stream**. Select **Toggle office desk light** to control `light.office_desk_light`. With the stream running, Home Assistant’s reported state change appears in the event list. The token needs permission to control that entity. For local testing, set `APP_SERVER_HOST=127.0.0.1` to keep the page and event stream on your machine.

Go connects to Home Assistant’s `/api/websocket`, authenticates, and subscribes to `state_changed`. It forwards only changes for `light.*` entities. The page shows the latest 50 events received while connected. [Home Assistant WebSocket API](https://contributors.home-assistant.io/core/internals/websocket-api/#subscribe-to-events)

## Build and run

```bash
make build
./build/my-home serve
```

The build embeds the React UI from `ui/dist` in the Go executable. Run `./build/my-home version` to print build metadata. Run `./build/my-home init --path <directory>` to create local configuration files.

## Configuration

The service reads `config.yaml` from the working directory by default. Use `--config` to select a different file. Environment variables with the `APP_` prefix override YAML values. The service also reads `.env` and `.env.local` to fill in unset variables.

| Variable | Purpose |
| --- | --- |
| `APP_APP_NAME` | Application display name |
| `APP_APP_ENV` | Application environment |
| `APP_SERVER_PORT` | HTTP port |
| `APP_LOGGING_LEVEL` | Log level |
| `APP_UI_DEV_PROXY_URL` | Vite URL used in development mode |

## Repository layout

- `cmd/app/` contains the `serve`, `init`, and `version` commands.
- `internal/api/` contains HTTP handlers, including `/api/health` and `/api/meta`.
- `internal/config/` and `internal/server/` handle settings and HTTP serving.
- `ui/` contains the React application.
