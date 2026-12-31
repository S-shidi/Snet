# Snet

[中文](README.md) | **English**

`wireguard` · `p2p` · `nat-traversal` · `self-hosted` · `openwrt` · `android` · `macos` · `windows` · `nas` · `remote-access`

**Build a private network of your own — wherever you are, your network stays online.**

P2P direct + on-demand relay · macOS / Windows / Android / NAS / iOS

[Website](https://snet.ink/en/) · [Guide](https://snet.ink/en/help.html) · [Guide](https://snet.ink/en/help.html) · [GitHub Releases](https://github.com/S-shidi/Snet/releases)

## Why Snet

Snet is a self-hosted WireGuard mesh VPN / private networking tool. It puts your computers, NAS, phones, routers and cloud hosts on one private LAN so you can reach your home NAS, router admin pages, Docker services, office intranet and home lab without a public IP. P2P direct connections are tried first; when direct fails, traffic falls back to Relay v2 on demand. The client ships with an official default coordination server, and you can also self-host a coordination server (Cell).

- **Cross-platform**: macOS, Windows, Android, Linux / Docker / Synology NAS, plus OpenWrt firmware; desktop supports multiple networks in parallel.
- **P2P first, on-demand relay**: LAN, IPv6 and NAT hole-punching are preferred; if direct fails, fall back to Relay v2.
- **Visible paths and addresses**: member cards show public address, direct/relay state, NAT type and subnet routes.
- **Connectivity tests**: run a test against any member and get RTT/loss over in-tunnel UDP without relying on ICMP.
- **Standard WireGuard access**: export a `.conf` or QR code for iPhone, iPad, routers and any standard WireGuard client.
- **`.snet` names**: optionally resolve members as `<device>.<subdomain>.snet` with split DNS.
- **Subnet routes and gateway**: delegate a home or office LAN to an always-on gateway; optional LAN NAT gateway covers devices without a client.
- **File transfer**: send files directly over the WireGuard tunnel with explicit accept, SHA-256 verification and progress; file contents stay off the coordination server.
- **Public ingress**: map a selected HTTP/HTTPS service to your own domain with automatic HTTPS, optional PIN / OIDC / basic auth, IP allowlists and access-log redaction.
- **Self-hosting**: one Cell runs `snetserv` + `relay` + optional `snet-edge` + TURN on your own Linux host.

## Use cases

- **Remote work / home access**: reach your home NAS, router admin pages and office intranet while travelling.
- **Home lab / NAS**: keep NAS, Docker services and local AI web UIs reachable from outside without exposing NAS admin ports.
- **Multi-site mesh**: join laptops, desktops, phones, NAS and cloud hosts across cities and NATs.
- **Small team network**: give a small team a private network with roles, group/tag L3 ACL, audit logs and a self-hosted Cell.

**When Snet is not a good fit**

- You need a `0.0.0.0/0` global exit route or a circumvention tool.
- You need a multi-tenant SaaS platform; the current server model is a single Cell private deployment.
- You need a CDN or media acceleration; Snet is a networking tool, not an accelerator.
- You need enterprise-grade SSO, SIEM, EDR or large-scale compliance features.

> This repository contains the client and hardware firmware. The coordination server (`snetserv`), Relay (`relay`) and public ingress (`snet-edge`) are separate server components; the admin console is a private component.

## Architecture

```text
Client (snetd + Web console + snetctl) ──443/80──► snet-edge ──► snetserv:8090
Client ──8090/tcp──► snetserv (coordination API / TLS)
Client ──8091/udp──► snetserv (public IP probe)
Client ──8092/udp──► relay (Relay v2)
WireGuard client ──51821/udp──► snetserv (embedded Hub, snet-hub0)
```

A **Cell** is an independently runnable unit (`snetserv` + `relay`, plus optional `snet-edge`) that can be backed up, upgraded and isolated on its own.

## Install the client

- **macOS** (Apple Silicon / Intel, macOS 12+): download the universal `.dmg` from [Latest Release](https://github.com/S-shidi/Snet/releases/latest).
- **Windows**: download `Snet-v*-win-Setup.zip`, unzip and run the installer.
- **Android**: download the APK from [Latest Release](https://github.com/S-shidi/Snet/releases/latest).
- **NAS / Linux**: use the [Docker client guide](deploy-prod/docker-client/README.md) (the official image is `linux/amd64`; ARM NAS needs a locally built image).

After first launch, open the Web console, accept the user/privacy agreement, set the admin password and create or join a network. The built-in official coordination server works out of the box; fill in your own `https://your-domain:8090` to use a self-hosted Cell.

## Docker / NAS

```bash
mkdir -p /opt/snet
cd /opt/snet
curl -fLO https://raw.githubusercontent.com/S-shidi/Snet/master/deploy-prod/docker-client/compose.yaml
docker compose up -d
```

Open `http://<host-ip>:8081`. The container needs host networking, `NET_ADMIN`, `/dev/net/tun` and a persistent data directory that keeps `device.id`. See the [Docker client guide](deploy-prod/docker-client/README.md) for manual `docker run`, upgrades and troubleshooting.

## Self-host a Cell

**Prerequisites**: Linux + Docker Compose v2, kernel `wireguard` module, a domain A record pointing to the host, and free ports 80/443 for a complete Cell.

```bash
git clone https://github.com/S-shidi/Snet.git
cd Snet
sudo ./deploy-prod/server/install-cell.sh \
  --domain snet.example.com \
  --email you@example.com
```

The script provisions `/opt/stacks/snet`, generates secrets, pulls server images, validates Compose and starts the Cell. See [server deployment](docs/server-deployment.md) for manual setup, TLS, multi-Cell, backups, upgrades and rollback. Never expose `8094/tcp` or `8096/tcp` publicly.

## Hardware firmware

OpenWrt firmware is available for WankeCloud S805 and NanoPi R5C. WankeCloud is flashed to eMMC with Amlogic USB Burning Tool; NanoPi R5C is written to SD/eMMC. After flashing WankeCloud, open `http://snet.lan` (or the device IP) to access the console. See [hardware firmware](docs/HARDWARE.md).

## FAQ

### How is Snet different from Tailscale or ZeroTier?

Snet is WireGuard-based and focuses on self-hosting, P2P-first direct paths and on-demand relay. Coordination, relay and public ingress can run on your own server; an official default server is also built in. It supports standard WireGuard config import, OpenWrt / WankeCloud firmware and subnet routes. See the [cross-city mesh solution](https://snet.ink/en/solutions/multi-site.html).

### Can I reach my home NAS without a public IP?

Yes. Run the Snet client on the NAS or an always-on device (Linux / NAS / OpenWrt / WankeCloud) and join a network, then join the network from your laptop or phone. Reach the NAS and LAN by virtual IP or **subnet routes**. With the official default coordination server, no public IP is required at home. See the [Docker/NAS client guide](deploy-prod/docker-client/README.md) and [network troubleshooting](docs/NETWORK-TROUBLESHOOTING.md).

### How do I flash Snet on a WankeCloud?

Download the matching WankeCloud S805 firmware and flash it to eMMC with Amlogic USB Burning Tool. After first boot, open `http://snet.lan` and join a network with an invite link. Verify SHA-256 and use an image that matches your hardware revision. See [hardware firmware](docs/HARDWARE.md).

### Is Snet open source? Can I self-host the server?

The client, shared Web UI, desktop/mobile apps, Docker/NAS client and firmware are licensed under BSD-3-Clause. The server (`snetserv`, `relay`, `snet-edge`) and admin console are separate proprietary components; self-hosting and commercial licensing terms are in the Snet-Server repository's `LICENSE` / `COMMERCIAL.md`.

### How does public access work?

An owner/admin enables Relay HUB first, then adds a public access mapping (domain, protocol, target device, port). After the target device approves, `snet-edge` provisions a certificate and serves HTTPS. With the official server, follow the console/help prompt to CNAME your domain to the coordination server's public host; with a self-hosted Cell, point an A/AAAA record to the Cell server's public IP. See the [public access guide](https://snet.ink/en/help.html#public).

### Is there an iPhone / iPad app?

Not natively. Enable Relay HUB, then generate a standard WireGuard `.conf` or QR code and import it into a WireGuard client. Android has an official app (single-network today); desktop supports multiple networks in parallel.

## Docs

- [Client deployment](deploy-prod/README-client.md)
- [Docker client / NAS](deploy-prod/docker-client/README.md)
- [Manual client (binary + systemd)](deploy-prod/manual-client/README.md)
- [Coordination server (Cell) deployment](docs/server-deployment.md)
- [snetctl CLI](docs/SNETCTL.md)
- [Hardware firmware](docs/HARDWARE.md)
- [File transfer](docs/FILE-TRANSFER.md)
- [Network troubleshooting](docs/NETWORK-TROUBLESHOOTING.md)
- [Docs index](docs/README.md)

## Security and license

Do not post real `.env` files, private keys, tokens, QR codes or exported WireGuard configs in issues, PRs or chats. Report security issues via GitHub Security Advisories — see [SECURITY.md](SECURITY.md).

Client components are BSD 3-Clause. Server, Relay, ingress and admin components are proprietary and not covered by this repository's BSD license; see [COMMERCIAL.md](COMMERCIAL.md).
