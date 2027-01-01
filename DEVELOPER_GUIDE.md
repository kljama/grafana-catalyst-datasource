# Developer Guide - Grafana Catalyst Datasource

This guide is for developers who want to contribute to or understand the internal workings of the Grafana Catalyst Datasource plugin.

## Table of Contents

1. [Architecture Overview](#architecture-overview)
2. [Project Structure](#project-structure)
3. [Development Setup](#development-setup)
4. [Testing](#testing)
5. [Code Quality](#code-quality)
6. [Key Components](#key-components)
7. [Backend API](#backend-api)
8. [Contributing](#contributing)

---

## Architecture Overview

The plugin follows a **backend-driven architecture** where:

- **Frontend (TypeScript/React)**: Provides UI for configuration and query building
- **Backend (Go)**: Handles all API communication with Catalyst Center, authentication, and data transformation
- **Plugin SDK**: Uses Grafana's official SDKs for both frontend (@grafana/data, @grafana/ui, @grafana/runtime) and backend (grafana-plugin-sdk-go)

```
┌──────────────────┐
│  Grafana UI      │
└────────┬─────────┘
         │
         ├─► Frontend: Query Editor, Config Editor
         │   - TypeScript/React
         │   - @grafana/ui components
         │
         ├─► Backend Plugin (Go)
         │   - Token management
         │   - API communication
         │   - Data transformation
         │
         └─► Cisco Catalyst Center API
             - /dna/system/api/v1/auth/token
             - /dna/data/api/v1/assuranceIssues
             - /dna/data/api/v1/siteHealthSummaries (metrics that only it has)
             - /dna/intent/api/v1/site-health (all other site health queries)
```

---

## Project Structure

```
.
├── src/                    # Frontend source code
│   ├── components/         # React components
│   │   ├── ConfigEditor.tsx    # Datasource configuration UI
│   │   ├── QueryEditor.tsx     # Query building UI
│   │   ├── VariableQueryEditor.tsx  # Template variable UI
│   │   └── HelpTooltip.tsx     # Reusable help component
│   ├── datasource.ts       # Main datasource class
│   ├── types.ts           # TypeScript type definitions
│   ├── errors.ts          # Error handling utilities
│   ├── validation.ts      # Configuration validation
│   ├── logger.ts          # Structured logging
│   └── module.ts          # Plugin registration
│
├── pkg/backend/           # Backend source code (Go)
│   ├── datasource.go      # Queries, health check, resource routes
│   ├── instance.go        # State of one datasource (ADR-0002)
│   ├── settings.go        # Settings and base URL checks
│   ├── httpclient.go      # HTTP client, TLS, redirects
│   ├── request.go         # Single requests, retries, error texts
│   ├── read_cache.go      # Lists that panels share (ADR-0019)
│   ├── client.go          # Paged lists
│   ├── limits.go          # All limits (ADR-0007)
│   ├── site_translator.go # Site list cache
│   ├── token.go           # Login and token cache
│   ├── model.go           # Data models
│   ├── params.go          # API parameter building
│   └── *_test.go          # Unit tests
│
├── docs/adr/              # Architecture decisions
│
├── .config/              # Build configuration
│   └── webpack/          # Webpack config
│
└── dist/                 # Build output (generated)
```

---

## Development Setup

### Prerequisites

- Node.js ≥ 22
- Go ≥ 1.27 (version in `go.mod`)
- Docker with Compose plugin
- npm or yarn

### Installation

```bash
# Clone the repository
git clone https://github.com/kljama/grafana-catalyst-datasource.git
cd grafana-catalyst-datasource

# Install dependencies
npm ci

# Install Go dependencies
go mod download
```

### Running in Development Mode

#### Option 1: Frontend only (hot reload)

```bash
npm run dev
```

This starts webpack in watch mode. Changes to TypeScript/React files will automatically rebuild.

#### Option 2: Full stack with Grafana

```bash
npm run build && go run github.com/magefile/mage   # the container uses dist/
docker compose up --build
```

This starts:
- Grafana on http://localhost:3000 (admin/admin)
- Plugin automatically provisioned
- Backend plugin running in the container

The data source comes from `provisioning/` and reads `CATALYST_URL`, `CATALYST_USER` and `CATALYST_PASSWORD` from your environment. Do not write credentials into the file.

With `DEVELOPMENT=true docker compose up --build`, the container builds the backend with debug information whenever a file in `pkg/` or `cmd/` changes, and delve listens on port 2345. This writes to your `dist/`: build again before you package.

The backend is built for linux/amd64 only (ADR-0021). On other machines Docker has to emulate it.

---

## Testing

### Unit Tests (Frontend)

```bash
# Run all tests
npm test

# Run tests in watch mode
npm run test:watch

# Run tests with coverage
npm run test:ci
```

### Unit Tests (Backend)

```bash
# Run Go tests
go test ./pkg/backend/... -v

# Run with coverage
go test ./pkg/backend/... -cover
```

`TestLoad` simulates whole dashboards against a server with a request limit. `TestLoadNumbers` prints the numbers behind ADR-0019 and ADR-0022. `LOAD_MINUTES` is the simulated time (default 5), `LOAD_RUNS` the number of runs, `LOAD_SWEEP` starts the alert rules of each run at another second of the minute, and `LOAD_ONLY` is a part of the load names (`documented`: the limits that Cisco documents). Go stops a test after 10 minutes, so each command needs `-timeout`.

```bash
# ADR-0022, the table of loads: both commands (about 90 and 40 minutes)
LOAD_ONLY=documented LOAD_MINUTES=15 LOAD_RUNS=30 LOAD_SWEEP=1 go test ./pkg/backend -run '^TestLoadNumbers$' -v -timeout 6h | grep 'LOAD |'
LOAD_ONLY=documented LOAD_MINUTES=15 LOAD_RUNS=6 go test ./pkg/backend -run '^TestLoadNumbers$' -v -timeout 2h | grep 'LOAD |'

# ADR-0019 (about 60 minutes; it also prints the documented loads, with 5 minutes: ignore those)
LOAD_RUNS=30 LOAD_SWEEP=1 go test ./pkg/backend -run '^TestLoadNumbers$' -v -timeout 2h | grep 'LOAD |'
```

A line has the successful panel queries and the successful rule evaluations (lowest and highest run, and the mean). The table of ADR-0022 has failures: the total minus the mean, lowest and highest over the eight variants of a load in both commands. The order at one moment is random, so the numbers differ a little from run to run. The other numbers of ADR-0022 (answers to a 429, other refresh intervals and answer times, 1000 sites) need changed copies of the code, which are not in the repository.

---

## Code Quality

### Linting

```bash
# Run ESLint
npm run lint

# Auto-fix linting issues
npm run lint:fix
```

### Type Checking

```bash
# Run TypeScript compiler
npm run typecheck
```

### Formatting

```bash
# Format code with Prettier
npm run lint:fix
```

---

## Key Components

### Frontend

#### DataSource (`src/datasource.ts`)

Main class that extends `DataSourceWithBackend`. Responsibilities:
- Provides default query values
- Implements template variable queries
- Applies template variable substitution
- Handles error parsing

Key methods:
- `getDefaultQuery()`: Returns default query structure
- `filterQuery()`: Validates queries before execution
- `metricFindQuery()`: Implements variable queries
- `applyTemplateVariables()`: Substitutes variables in queries

#### Error Handling (`src/errors.ts`)

Structured error types for better user feedback:
- `AuthenticationError`: Credential/token issues
- `ConnectionError`: Network connectivity problems
- `ConfigurationError`: Invalid configuration
- `QueryError`: Query execution failures
- `APIError`: API-specific errors with status codes

Helper functions:
- `parseError()`: Converts raw errors to CatalystError types

#### Validation (`src/validation.ts`)

Input validation utilities:
- `validateConfig()`: Validates datasource configuration

Queries are checked in the backend only.

#### Logger (`src/logger.ts`)

Structured logging with configurable levels:
- Log levels: DEBUG, INFO, WARN, ERROR, NONE
- Contextual logging with metadata
- Child logger support
- Configurable via localStorage

---

### Backend

#### Datasource (`pkg/backend/datasource.go`)

Main backend implementation:
- `QueryData()`: Handles data queries from panels
- `CheckHealth()`: Implements health check endpoint
- `CallResource()`: Handles resource calls (e.g., for variables)

#### Token Manager (`pkg/backend/token.go`)

Token acquisition and caching:
- Automatic token refresh on expiry
- Multiple token expiry detection methods
- One token source per datasource instance, one shared login for concurrent callers
- A failed login is not repeated for 30 seconds
- A 401 of one API blocks only this API (ADR-0007)
- Fallback TTL when expiry not provided

#### Shared lists (`pkg/backend/read_cache.go`)

- `readCache.get()` runs equal reads of panels once and keeps complete lists for `cacheSeconds`
- The rows are shared: never change them, copy them first
- A query with the header `FromAlert` does not use it

#### Models (`pkg/backend/model.go`)

Data structures:
- `QueryModel`: Frontend query representation
- `InstanceSettings`: Datasource configuration
- API response models

---

## Backend API

### Query Data Flow

1. Frontend sends query via `QueryData` RPC
2. Backend parses query model
3. Backend acquires/refreshes token
4. Backend paginates through API (if needed)
5. Backend transforms API response to Grafana DataFrame
6. Response returned to frontend

### Resource Calls

Used for template variables and health checks:

```
GET /resources/issues?limit=25&offset=1&startTime=<ms>&endTime=<ms>
```

Returns one page of issues as `{"response": [...]}`. Only these four parameters are used (ADR-0009). `GET /resources/sites` returns the cached site list.

---

## Contributing

### Workflow

1. Fork the repository
2. Create a feature branch: `git checkout -b feat/my-feature`
3. Make changes and add tests
4. Run linter and tests: `npm run lint && npm test`
5. Build: `npm run build`
6. Commit with conventional commit message: `feat: add feature`
7. Push and create pull request

### Commit Convention

Follow [Conventional Commits](https://www.conventionalcommits.org/):

- `feat:` New feature
- `fix:` Bug fix
- `docs:` Documentation only
- `test:` Adding tests
- `refactor:` Code refactoring
- `chore:` Maintenance tasks

### Code Review Checklist

- [ ] All tests pass
- [ ] Code follows existing patterns
- [ ] Proper error handling
- [ ] Logging added for debugging
- [ ] Documentation updated
- [ ] No breaking changes (or properly documented)

---

## Debugging Tips

### Frontend Debugging

1. Enable DEBUG logging:
```javascript
localStorage.setItem('catalyst_log_level', 'DEBUG');
```

2. Open browser DevTools console

3. Look for log messages prefixed with `[CatalystDatasource]`

### Backend Debugging

1. Check Grafana logs:
```bash
docker compose logs -f grafana
```

2. Look for plugin-specific log messages

3. Use `log.DefaultLogger.Debug()` in Go code for detailed logging

---

## Resources

- [Grafana Plugin Development](https://grafana.com/docs/grafana/latest/developers/plugins/)
- [Plugin SDK for Go](https://github.com/grafana/grafana-plugin-sdk-go)
- [Cisco Catalyst Center API Documentation](https://developer.cisco.com/docs/dna-center/)

---

## License

Apache-2.0 © kljama
