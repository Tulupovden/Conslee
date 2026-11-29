<div align="center">
  <img src="ui/src/assets/conslee-logo.svg" alt="Conslee Logo" width="400">
</div>

# Conslee

Conslee is a Docker container management system that automatically starts and stops containers based on demand, schedules, or both. It acts as a reverse proxy layer that monitors traffic and manages container lifecycles efficiently.

## What is Conslee for?

Conslee solves the problem of resource waste from running Docker containers that are only needed occasionally. Instead of keeping containers running 24/7, Conslee intelligently manages their lifecycle:

- **Save Resources**: Stop containers when they're not in use, reducing CPU, memory, and power consumption
- **Cost Efficiency**: Lower infrastructure costs by only running services when needed
- **Automated Management**: No manual intervention required - containers start automatically when accessed and stop after idle periods
- **Flexible Scheduling**: Run services on specific schedules (e.g., business hours, weekdays only) to match your actual usage patterns
- **Seamless Experience**: Users don't notice the difference - containers start quickly when accessed, providing a transparent experience

Whether you're running development environments, staging servers, internal tools, or any containerized service that doesn't need to be always-on, Conslee helps you optimize resource usage while maintaining availability when needed.

## Features

- **On-Demand Mode**: Automatically start containers when the first HTTP request arrives (when someone accesses the service) and stop them after idle timeout
- **Schedule Mode**: Run containers on specific days and time windows
- **Both Modes**: Combine on-demand and scheduled operation
- **Health Checks**: Optional health check paths to verify service readiness
- **Web UI**: Modern, responsive web interface for managing services
- **Multi-language Support**: Available in multiple languages
- **Docker Integration**: Seamless integration with Docker containers and stacks

## Installation

### Prerequisites

- Docker and Docker Compose installed
- Access to Docker socket (`/var/run/docker.sock`)
- A reverse proxy (nginx, Apache, Caddy, Traefik/Pangolin, Nginx Proxy Manager) for production use

### Quick Start with Docker Compose

1. Create a `docker-compose.yml` file:

Images are published for every release tag (`:0.2.0`, `:0.2`, `:latest` — see the [releases](https://github.com/Tulupovden/Conslee/releases)).

```yaml
services:
  conslee:
    image: ghcr.io/tulupovden/conslee:latest
    container_name: conslee
    restart: unless-stopped
    environment:
      - DOCKER_HOST=unix:///var/run/docker.sock
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - ./config:/app/config
      - /etc/localtime:/etc/localtime:ro
    network_mode: host
```

2. (Optional) Create a `config/config.yml` file if you need to change the default port:

```yaml
server:
  listen_addr: :8800
idle_reaper:
  interval: 1m0s
services: []
```

If you don't create `config/config.yml`, it will be automatically generated with default settings on first run. The `config` directory will be created automatically.

3. Start Conslee:

```bash
docker compose up -d
```

4. Access the web interface:

Open your browser and navigate to `http://localhost:8800` (or the port you configured).

## Configuration

### Default Port

By default, Conslee listens on port `8800`. If you need to change this:

1. Create a `config/config.yml` file in the same directory as your `docker-compose.yml`
2. Set the `listen_addr` field:

```yaml
server:
  listen_addr: :8080  # Change to your desired port
```

3. Restart the container:

```bash
docker compose restart conslee
```

### Basic Configuration File

Here's a minimal `config/config.yml` example:

```yaml
server:
  listen_addr: :8800
idle_reaper:
  interval: 1m0s
services: []
```

The configuration file will be automatically created with defaults in the `config` directory if it doesn't exist. You can also manage most settings through the web UI.

## Proxy Configuration

For Conslee to track traffic and work in 'on demand' mode, you need to configure your external proxy (nginx, Apache, Caddy, Traefik/Pangolin, NPM, ...) to forward requests to Conslee instead of directly to containers. Two rules always apply: the upstream is Conslee (never the application), and the client's `Host` header must reach Conslee unchanged. When a user makes an HTTP request to your service, Conslee detects it, automatically starts the required containers if they're stopped, and then forwards the request to the service.

### Important Notes

1. Change the proxy to point to Conslee's listen address (check System Settings, default is `:8800`)
2. In the service configuration, set `targetUrl` to what was previously in the proxy (the container's port)
3. If your proxy uses HTTPS, use HTTP in the proxy (`proxy_pass http://127.0.0.1:8800`), but set HTTPS in the service's `targetUrl` (e.g., `https://127.0.0.1:9000`)

### Nginx Configuration

**Before** (direct to container):
```nginx
location / {
    proxy_pass http://127.0.0.1:9000;
    ...
}
```

**After** (via Conslee):
```nginx
location / {
    proxy_pass http://127.0.0.1:8800;  # Conslee's listen address
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Host $host;
}
```

For convenience, you can use upstream:
```nginx
upstream conslee {
    server 127.0.0.1:8800;
}

server {
    server_name your-domain.com;
    location / {
        proxy_pass http://conslee;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
    }
}
```

### Apache Configuration

**Before** (direct to container):
```apache
ProxyPass / http://127.0.0.1:9000/
ProxyPassReverse / http://127.0.0.1:9000/
```

**After** (via Conslee):
```apache
ProxyPreserveHost On
ProxyPass / http://127.0.0.1:8800/  # Conslee's listen address
ProxyPassReverse / http://127.0.0.1:8800/

<Proxy *>
    Require all granted
</Proxy>
```

### Caddy Configuration

**Before** (direct to container):

```caddyfile
app.example.com {
    reverse_proxy 127.0.0.1:9000
}
```

**After** (via Conslee):

```caddyfile
app.example.com {
    reverse_proxy 127.0.0.1:8800   # Conslee's listen address
}
```

Caddy forwards the client's `Host` header unchanged, so Conslee sees `app.example.com` and knows which service the request belongs to — no extra headers are needed. If Caddy runs in Docker on the same network as Conslee, use the container name instead:

```caddyfile
app.example.com {
    reverse_proxy conslee:8800
}
```

Note that Caddy's `forward_auth` (or any SSO gate) must sit **behind** Conslee, not in front of it — otherwise unauthenticated traffic never reaches Conslee and on-demand wake-up cannot work. See [Services Behind an Authentication Proxy](#services-behind-an-authentication-proxy).

### Traefik Configuration

Traefik needs one router per service with the service hostname as the rule, and Conslee as the backend. **Host-header forwarding must stay enabled** (`passHostHeader`, on by default) or Conslee cannot tell the services apart.

File provider (`dynamic.yml`):

```yaml
http:
  routers:
    app:
      rule: "Host(`app.example.com`)"
      entryPoints: [web]
      service: conslee
    other:
      rule: "Host(`other.example.com`)"
      entryPoints: [web]
      service: conslee

  services:
    conslee:
      loadBalancer:
        servers:
          - url: "http://conslee:8800"
        passHostHeader: true
```

Or with the Docker provider — the labels go on the **Conslee** container, one router per managed service:

```yaml
services:
  app:
    image: your-app
    labels:
      # the application itself must NOT be published by Traefik,
      # otherwise requests bypass Conslee and it can never wake it up
      - "traefik.enable=false"

  conslee:
    image: ghcr.io/tulupovden/conslee:latest
    labels:
      - "traefik.enable=true"
      - "traefik.docker.network=homelab"
      - "traefik.http.routers.app.rule=Host(`app.example.com`)"
      - "traefik.http.routers.app.entrypoints=websecure"
      - "traefik.http.services.app.loadbalancer.server.url=http://conslee:8800"
      - "traefik.http.services.app.loadbalancer.passhostheader=true"
```

Rules of thumb that apply to every proxy:

- the upstream is always Conslee, never the application;
- the hostname in the router rule must match the service's `host` field in Conslee;
- an unknown host is answered by the outer proxy (Traefik replies `404`), which is the correct behaviour.

**Pangolin** drives Traefik itself, so there is no separate Traefik config to write: create a resource whose target points to Conslee's address on the shared Docker network and leave host-header forwarding on. The same applies to any other dashboard that generates Traefik config.

### Service targetUrl Configuration

In the service settings, set `targetUrl` to the address that was previously in your proxy:

- If proxy was: `proxy_pass http://127.0.0.1:9000`  
  Then `targetUrl`: `http://127.0.0.1:9000`

- If proxy was HTTPS but you changed it to HTTP for Conslee:  
  Proxy: `proxy_pass http://127.0.0.1:8800`  
  `targetUrl`: `https://127.0.0.1:9000`  # Use HTTPS here

## Using Conslee

### Creating a Service

1. Click the 'Add' button in the header
2. Enter a service name. For 'On demand' or 'Both' modes, also specify the domain (Host) that will be used to access the service
3. Select one or more Docker containers that should be started
4. For 'On demand' or 'Both' modes, configure the Target URL (internal address where the service runs, e.g., `http://127.0.0.1:8800`). For 'Schedule only' mode, Host and Target URL are optional - if omitted, Conslee will only manage containers by schedule without proxying
5. Set the mode, timeouts, and optional schedule according to your needs

### Service Modes

- **On demand**: Service starts automatically when the first HTTP request arrives (when someone accesses the service via the configured Host domain). The container will stop after the idle timeout period when there's no activity. Requires Host and Target URL to be configured.
- **Schedule only**: Service only runs according to the schedule. Host and Target URL are optional - if not specified, Conslee will not proxy requests and only manage containers by schedule. Requests to the site will not start containers.
- **On demand + schedule**: Service can be started on demand and also follows the schedule. Requires Host and Target URL to be configured.

### Timeouts

- **Idle timeout**: Time after which an inactive service will be stopped. Format: number + unit (s, m, h). Example: `15m`, `1h30m`
- **Startup timeout**: Maximum time to wait for containers to start and become ready. Format: number + unit (s, m, h). Example: `30s`, `2m`

### Scheduling

You can configure services to run on specific days and time windows. Select weekdays and optionally set start/stop times. Empty time fields mean no time restrictions for selected days.

### Health Check

Optionally specify a health check path (e.g., `/health`, `/api/status`). Conslee will check this endpoint to verify the service is ready before routing traffic. Leave empty to disable health checks.

### Settings are applied explicitly

The service settings panel keeps your edits local until you press **Apply** (or **Discard** to drop them). Nothing is written while you type, so a background refresh can no longer swallow half of your changes.

## Networking, Users and Timezones

### Bridge networking instead of host mode

`network_mode: host` is only a convenience of the example. Conslee works fine on a user-defined bridge network:

```yaml
services:
  conslee:
    build: .
    container_name: conslee
    restart: unless-stopped
    environment:
      - DOCKER_HOST=unix:///var/run/docker.sock
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - ./config:/app/config
    ports:
      - "8800:8800"
    networks:
      - homelab

networks:
  homelab:
    external: true
```

Two things to remember in bridge mode:

- publish Conslee's port (`8800:8800`) and point your external proxy at it;
- in `targetUrl` use the **container's internal port** and, if Conslee shares the network, the container name: `http://it-tools:80` — not the host-mapped `192.168.0.180:8003`. The same applies to the TCP readiness check Conslee performs after starting a container.

### Running as non-root (docker-socket-proxy)

Conslee talks to the Docker API through the official Go client and honours `DOCKER_HOST`, so root is not required. Put a socket proxy (for example `tecnativa/docker-socket-proxy`) in front of the socket and keep Conslee unprivileged:

```yaml
services:
  docker-proxy:
    image: tecnativa/docker-socket-proxy
    environment:
      - CONTAINERS=1
      - POST=1
      - ALLOW_START=1
      - ALLOW_STOP=1
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro

  conslee:
    image: ghcr.io/tulupovden/conslee:latest
    environment:
      - DOCKER_HOST=tcp://docker-proxy:2375
    user: "1000:1000"
    ports:
      - "8800:8800"
```

### Timezones

Schedules are evaluated with the clock **inside the Conslee container**. If the container runs in UTC while you configure `08:00` expecting local time, everything shifts by the offset — services start and stop at the wrong hours, or not at all.

The current scheduler clock and timezone are shown in **System Settings** (and printed to the log as `local time: ...` on startup). If it does not match your browser, fix it with either:

```yaml
environment:
  - TZ=Europe/Berlin   # any IANA zone; use UTC if you prefer
```

or, to always follow the host:

```yaml
volumes:
  - /etc/localtime:/etc/localtime:ro
```

`TZ` wins over a mounted `/etc/localtime`, so set only one of them.

## Services Behind an Authentication Proxy

A very common homelab layout is `nginx/NPM → forward-auth (Authelia, Authentik, oauth2-proxy) → Conslee → app`. In that case the health probe never reaches Conslee: the auth layer answers it with a redirect to the identity provider or with `401/403`.

Conslee reports this as a neutral **🔒 authentication gate** instead of a red "proxy layer issue" — nothing is broken. Two things to know:

1. **On-demand wake-up does not work behind such a gate.** For on-demand or combined mode the chain has to be `proxy → Conslee → app`; if the SSO layer sits in front of Conslee, unauthenticated traffic (including the probe) never reaches it. Use schedule mode, or move the auth gate behind Conslee.
2. If you want to silence the indicator for a single service, enable **Skip reverse-proxy health check** in its settings (or set `skip_proxy_check: true` in `config/config.yml`). The container-side check keeps working.

If you do want the probe to pass the gate, add a narrow bypass rule for exactly the health path in your SSO configuration — do not disable authentication for the whole host just to make the light turn green.

## Troubleshooting

### First request after a cold start fails

Some applications bind their port early and then restart the listener once the model or data is loaded — the very first connection is refused or reset. When Conslee itself started the container (a cold start), it now **replays the request** for up to `startup_timeout` instead of returning 502 to the client: a GET/HEAD request is sent again, and a request with a body is buffered (up to 8 MiB) and replayed byte-for-byte. WebSocket upgrades and bodies larger than 8 MiB are never retried.

If the first request still fails, the application needs longer than `startup_timeout` to accept connections, or it does not answer on the `health_path` Conslee waits for — raise the timeout, or set a `health_path` that only becomes available when the app is really ready.

### Proxy Layer Issues

If you see 'Proxy layer issue' warnings:

1. Verify that your external proxy (nginx/Apache) is correctly forwarding requests to Conslee
2. Check that Conslee is running and listening on the configured address (check System Settings)
3. Ensure the Host header is being forwarded correctly from your external proxy

### Container Layer Issues

If you see 'Container layer issue' warnings:

1. Verify the Target URL is correct and the service is accessible at that address
2. Check that the Docker containers are running and healthy
3. Ensure the containers are listening on the correct ports specified in Target URL

## Support the Project

The development of Conslee depends on your support. Your contributions help us improve the project, add new features, and maintain the infrastructure.

You can support the project via [DonationAlerts](https://www.donationalerts.com/r/tulupovden).

Click the "Support Project" button in the web interface sidebar to learn more about supporting Conslee.

## License

This project is distributed under the Apache License 2.0. See the [LICENSE](LICENSE) file for details.

