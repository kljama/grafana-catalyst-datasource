# grafana-catalyst-datasource — Dev & Release Guide

> For end‑user plugin docs, see [`src/README.md`](./src/README.md).  

This guide covers local development, running a local Grafana, and creating releases either **via GitHub Actions from a git tag** (CI path) or **locally** with `create_release.sh` (for test packaging).

---

## Prerequisites

- **Git**
- **Node.js ≥ 22** and **npm**
- **Go ≥ 1.27** (version in `go.mod`)
- **Docker** with the **Compose plugin**
- CLI tools: `zip`, `awk`, `sed`, `jq`

Target environment: Grafana **12.1+**. Backend binaries are built via `Magefile.go`.

---

## Install & Dev

```bash
sudo apt install -y git zip unzip gawk sed jq golang-go nodejs npm docker.io docker-compose
sudo usermod -aG docker $USER
```


```bash
git clone https://github.com/kljama/grafana-catalyst-datasource.git
cd grafana-catalyst-datasource
npm ci
```

Dev UI (hot reload):

```bash
npm run dev
```

Lint & tests:

```bash
npm run lint
npm run test
```

---

## Local Grafana (Docker)

A `docker-compose.yaml` is included to run a local Grafana with the plugin mounted.

```bash
# build the plugin first: the container uses dist/
./build.sh
docker compose up -d --build

# force a clean re-create (e.g., after dependency updates)
docker compose up -d --force-recreate
```

Unsigned plugins are allowed in this dev setup. For other servers see [Installation](./src/README.md#installation). For provisioning and the rebuild mode see [DEVELOPER_GUIDE.md](./DEVELOPER_GUIDE.md).

---

## Git Workflow (quick)

```bash
git checkout -b feat/my-change
git add -A
git commit -m "feat: concise summary"
git push -u origin feat/my-change
```

Keep `CHANGELOG.md` updated. Commits should follow the [Conventional Commits](https://www.conventionalcommits.org/) specification to facilitate release note generation. The changelog is updated manually.

---

# Release

Choose **one** path below. Do **not** mix them.

## Option A — CI release from git tag (recommended)

Minimal commands (trigger CI by pushing a tag):

```bash
# 1) create and push the annotated tag
export V=1.0.5
git tag -a v$V -m "Release v$V"
git push origin v$V
```

The tagged commit must already be on `main`, otherwise the workflow stops.

What happens next (handled by `.github/workflows/release.yml`):
- The workflow reads the tag (`v1.0.5 → 1.0.5`) and injects it at build time.
- Runs `npm ci --ignore-scripts`, all tests, `govulncheck` and `npm run build` to produce `dist/` (including transformed `dist/plugin.json`).
- Builds the backend with `go run github.com/magefile/mage -v BuildAll` (**linux/amd64** only) and stops if the binary or `go_plugin_build_manifest` is missing.
- Zips the plugin (`<plugin-id>-<version>.zip`, files with mode 644 and the backend with 755, whatever the umask) and **auto-creates a GitHub Release** for the tag with the ZIP, `.sha256` and `.sha1`. A tag with a suffix, such as `v1.4.0-rc.1`, becomes a prerelease.
- Signs a build provenance attestation. Check a download with `gh attestation verify <zip> --repo kljama/grafana-catalyst-datasource`.

> Note: Local scripts are **not used** in the CI path.

---

## Option B — Local/manual packaging (no CI)

Use this to build a ZIP locally for testing.

1) **(Optional)** Tag the commit. Without a tag on a clean checkout the version is `0.0.0-dev.g<commit>`:
```bash
export V=1.0.5
git tag -a v$V -m "Release v$V"
```

2) **Package locally** (frontend + backend + zip):
```bash
./create_release.sh
```

Output: `grafana-catalyst-datasource-<version>.zip` in the repo root.  


---


## License

Apache-2.0 © kljama
