<div align="center">
  <img src="docs/logo.png" alt="Docking" width="140" />
  <h1>Docking</h1>
  <p><strong>A calm, friendly, self-hosted Docker &amp; Compose workbench.</strong><br />Fast &amp; lightweight &middot; Multi-host &middot; CVE Safe-Pull &middot; Self-updating &middot; MIT licensed</p>

  <p>
    <a href="https://github.com/rahbut/docking/actions/workflows/ci.yml"><img src="https://github.com/rahbut/docking/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
    <a href="https://github.com/rahbut/docking/pkgs/container/docking"><img src="https://img.shields.io/badge/image-ghcr.io%2Frahbut%2Fdocking-2496ED?logo=docker&logoColor=white" alt="GHCR Image" /></a>
    <img src="https://img.shields.io/badge/platforms-linux%2Famd64%20%7C%20linux%2Farm64-informational" alt="Platforms" />
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License" /></a>
  </p>
</div>

<p align="center">
  <img src="docs/overview.jpg" alt="Docking multi-host fleet overview" width="880" />
</p>

---

## Why Docking?

Most homelab Docker UIs make you pick a side. **Dockge** feels calm and keeps your Compose files right on disk, but stops there. **Dockpeek** is great for quick port links and update badges, not full stack management. **Dockhand** adds modern security and multi-host features, but under a commercial BSL licence with extra agent and updater images. **Portainer** can do almost anything, at the cost of a heavier UI and paid Business Edition features.

**Docking** brings the best parts together without the clutter. It keeps Dockge's calm, spacious feel and file-first Compose workflow — your `compose.yaml` and `.env` files stay right where `docker compose` expects them — while giving you multi-host management, live stats, effortless updates, cleanup tools, built-in vulnerability scanning, and self-updates straight from the UI.

One lightweight container image for everything, up and running in seconds, and **100% MIT open source**.

---

## What It Does

- **File-first Compose workbench** — edit `compose.yaml` and `.env` inline, watch live streaming deploys, convert `docker run` commands to Compose, and get warned automatically if a stacks mount path doesn't match the host.
- **Updates & easy maintenance** — scheduled and on-demand image update checks, alerts for running containers still on older images, one-click updates and recreates, plus quick pruning for unused images, volumes, and networks.
- **Multi-host, zero fuss** — manage all your servers from one screen using the **exact same `docking` image** (as a standalone peer or headless agent). Single-host setups stay completely uncluttered until you add a second host.
- **Built-in CVE scanning & Safe-Pull** — scan images on demand with **Grype** or **Trivy** (with JSON, CSV, and SARIF exports), and optionally block updates that fail your security thresholds or introduce new vulnerabilities.
- **Zero-config self-updates** — upgrade Docking and any connected remote agents straight from the UI, with no sidecars or extra updater images.
- **Everyday container tools** — live CPU, memory, network, and disk sparklines, clickable `:port` links, interactive web terminal, live logs, container/volume file browser, and global `Ctrl+K` / `⌘K` search.
- **Modern auth included** — passwords, **Passkeys**, personal API tokens, and a searchable audit log out of the box.

---

## How Docking Compares

| | **Docking** | **Dockge** | **Dockpeek** | **Dockhand** | **Portainer CE** |
| --- | --- | --- | --- | --- | --- |
| **Vibe** | Calm, all-in-one | Calm, Compose-only | Quick port launcher | Feature-packed UI | Enterprise dashboard |
| **License** | **MIT** | MIT | MIT | BSL 1.1 (paid tiers) | Zlib CE / Paid BE |
| **Footprint** | **Lightweight Go** | Node.js | Python | Node / SvelteKit | Go |
| **Plain `compose.yaml` on disk** | **Yes** | Yes | No | Partial | No (DB-managed) |
| **Containers, Images, Volumes, Networks** | **Yes** (+ prune & files) | Stacks only | Containers & logs | Yes | Yes |
| **Live sparklines** | **Yes** | Basic stats | No | Yes | Yes |
| **Multi-host** | **Yes** (same image) | Yes (full peers) | Yes (TCP / socket proxy) | Yes (Hawser agent) | Yes (Portainer Agent) |
| **Update checks & updates** | **Yes** (scheduled + stale) | Manual pull | Yes | Yes | Paid BE only |
| **CVE scanning & Safe-Pull** | **Yes** (Grype / Trivy) | No | No | Yes (Grype / Trivy) | No |
| **Self-update from the UI** | **Yes** (primary & agents) | No | No | Yes (updater sidecar) | No |
| **Passkeys, API tokens & Audit log** | **Yes** (all included) | Password / 2FA | Basic auth | Audit log Enterprise | Paid BE for full audit |

**Which should you choose?**
- **Dockge** if you only want a minimal editor for Compose stacks.
- **Dockpeek** if you mainly want a fast dashboard of container links and ports.
- **Dockhand** if you need GitOps auto-sync, Restic backups, or OIDC/LDAP and don't mind BSL licensing.
- **Portainer** if you run Kubernetes/Swarm or need enterprise RBAC and support.
- **Docking** if you want the best of all worlds.

---

## Quick Start

Pre-built multi-arch images (`linux/amd64`, `linux/arm64`) live at `ghcr.io/rahbut/docking:latest`.

### Docker Compose

Save this as `compose.yaml` inside your stacks folder (for example `/opt/stacks/docking/compose.yaml` — putting Docking alongside your other stacks also lets it upgrade itself from the UI):

```yaml
services:
  docking:
    image: ghcr.io/rahbut/docking:latest
    container_name: docking
    restart: unless-stopped
    ports:
      - "5002:5002"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ./data:/app/data
      - /opt/stacks:/opt/stacks
    environment:
      - DOCKING_STACKS_DIR=/opt/stacks
```

Start it up:

```bash
docker compose up -d
```

Open `http://<host>:5002` in your browser and create your admin account.

### Docker Run

```bash
docker run -d \
  --name docking \
  --restart unless-stopped \
  -p 5002:5002 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v "$(pwd)/data:/app/data" \
  -v /opt/stacks:/opt/stacks \
  -e DOCKING_STACKS_DIR=/opt/stacks \
  ghcr.io/rahbut/docking:latest
```

> **Using a different stacks folder?** `/opt/stacks` is just an example — swap it for wherever you keep your stacks (such as `/volume1/docker` or `~/docker`). Just keep the host path, container mount path, and `DOCKING_STACKS_DIR` identical (e.g. `- /volume1/docker:/volume1/docker` and `DOCKING_STACKS_DIR=/volume1/docker`) so relative bind mounts inside your stacks resolve cleanly.

### Updating Docking

If Docking's `compose.yaml` sits in your stacks folder, you can upgrade it (and any connected remote agents) straight from the browser — no SSH, no sidecars:

- Open the `docking` stack and click **Update**, or
- Go to **Settings → About & Self-Update** and click **Upgrade Docking**.

---

## Adding Remote Hosts

To manage additional Docker hosts, open **Settings → Environments → Add Host** in your primary Docking UI. It walks you through connecting another server using the **same `docking` image** — either as a **headless agent** (generating a ready-to-paste `compose.yaml` and random token for you) or as a **full peer** that also stays usable standalone.

<p align="center">
  <img src="docs/add-remote-host.jpg" alt="Adding a remote Docker host in Docking" width="800" />
</p>

---

## Vulnerability Scanning & Safe-Pull

Docking includes built-in CVE scanning without bloating the app or burning idle memory:

- **Zero setup** — pick **Grype** or **Trivy** in Settings and Docking runs it on demand only when you scan.
- **Scan at any scale** — check a single image, a whole Compose stack, or every image on a host, with results cached per image and exportable to **JSON**, **CSV**, or **SARIF**.
- **Safe-Pull protection** — optionally scan incoming updates *before* replacing running containers, blocking updates that exceed your Critical/High limits or make your vulnerability count worse than what's already running.

<p align="center">
  <img src="docs/cve-scanner-config.jpg" alt="Vulnerability Scanner and Safe-Pull Policy settings in Docking" width="800" />
</p>

<p align="center">
  <img src="docs/cve-scan-results.jpg" alt="Vulnerability scan results overview in Docking" width="800" />
</p>

---

## Configuration

| Environment Variable | Default | Description |
| --- | --- | --- |
| `DOCKING_PORT` | `5002` | HTTP listen port |
| `DOCKING_HOSTNAME` | `""` | Bind address (all interfaces if empty) |
| `DOCKING_DATA_DIR` | `./data` | SQLite data directory (`/app/data` in container) |
| `DOCKING_STACKS_DIR` | `/opt/stacks` | Compose stacks directory |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker Engine socket or daemon URL |
| `DOCKING_AGENT_TOKEN` | `""` | Static bearer token for headless agent mode (disables UI login) |
| `DOCKING_COOKIE_SECURE` | `false` | Require HTTPS on session cookies |
| `DOCKING_WEBAUTHN_RPID` | *(auto)* | WebAuthn Relying Party ID for Passkeys behind a reverse proxy |
| `DOCKING_WEBAUTHN_ORIGINS` | *(auto)* | Comma-separated allowed WebAuthn origins |
| `DOCKING_SSL_CERT` | `""` | TLS certificate path for direct HTTPS |
| `DOCKING_SSL_KEY` | `""` | TLS private key path for direct HTTPS |
| `DOCKING_LOG_LEVEL` | `info` | Log level (`debug`, `info`, `warn`, `error`) |
| `DOCKING_ENABLE_CONSOLE` | `false` | Enable interactive host console |

---

## Development

Requires Go 1.26+ and Node.js 22+.

```bash
make dev    # Run Go backend (:5002) and Vite dev server (:5173) together
make test   # Run Go tests with race detector
make check  # Run go vet and Svelte type checks
make build  # Build binary with embedded web UI (bin/docking)
```

---

## Acknowledgements

Docking stands on the shoulders of great self-hosted tools — especially [Dockge](https://github.com/louislam/dockge) for its calm, file-first Compose UX, [Dockpeek](https://github.com/dockpeek/dockpeek) for quick port navigation and update clarity, and [Dockhand](https://github.com/Finsys/dockhand) for pushing built-in CVE scanning and Safe-Pull forward.

## License

Released under the [MIT License](LICENSE).
