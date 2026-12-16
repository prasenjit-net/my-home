# my-home

my-home is a personal project for home automation, an AI assistant, and voice conversations at home. The current app provides a Go API, a React dashboard, and service health and build information. Smart-home integrations, the AI assistant, and voice conversations are planned.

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
