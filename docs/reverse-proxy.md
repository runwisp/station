# Reverse proxy

Station listens on plain HTTP (`:8787`). Anything reachable from outside your
own network needs TLS in front of it: your team signs in over it, and daemons
upload log archives to it. The daemon connection itself never sends the runner
token and is encrypted with keys derived from it, but log uploads over plain
HTTP are not.

Daemons use the same base URL as the browser, and Station must sit at the
domain root (no `/station/` path prefix).

## What the proxy has to do

1. Pass WebSocket upgrades (`Upgrade` and `Connection` headers) on
   `/api/v1/runner/ws`. That is the daemon connection.
2. Not buffer `text/event-stream` responses. Live logs and dashboard updates
   are server-sent events.
3. Keep idle connections open longer than 20 seconds. Daemons ping every 15
   seconds (`RUNWISP_HUB_HEARTBEAT_INTERVAL`) and event streams send a
   keepalive every 20.
4. Accept request bodies up to 1 GiB without a short read timeout. Daemons
   `PUT` log archives to `/_obj/...`, and Station caps one archive at 1 GiB.
5. Send `X-Forwarded-For` and `X-Forwarded-Proto`, and keep the original
   `Host` (or send `X-Forwarded-Host`).

Then tell Station to believe those headers:

```sh
RUNWISP_HTTP_TRUSTED_PROXIES=127.0.0.1,172.16.0.0/12
```

Forwarding headers from anyone else are ignored. Without this, per-IP rate
limits see the proxy as the only client, the session cookie isn't marked
`Secure`, and daemons are told to upload log archives over plain `http://`.
When forwarding headers arrive from an address that isn't trusted, the station
logs a warning and shows the instance operator a banner with that address, so
you know what to add.

## Caddy

```caddyfile
station.example.com {
	reverse_proxy 127.0.0.1:8787 {
		flush_interval -1   # live logs (SSE)
	}
}
```

Caddy gets the certificate, passes WebSocket upgrades and the `Host` header,
sets the forwarding headers and has no body size limit. This is the shortest
working setup.

## nginx

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl;
    server_name station.example.com;
    ssl_certificate     /etc/letsencrypt/live/station.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/station.example.com/privkey.pem;

    client_max_body_size 1g;          # log archive uploads
    proxy_request_buffering off;      # stream uploads instead of spooling them

    location / {
        proxy_pass http://127.0.0.1:8787;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;            # daemon WebSocket
        proxy_set_header Connection $connection_upgrade;
        proxy_buffering off;                               # live logs (SSE)
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }
}

server {
    listen 80;
    server_name station.example.com;
    return 301 https://$host$request_uri;
}

# Drop requests for any other Host, so a forged Host header never reaches
# the station.
server {
    listen 80 default_server;
    listen 443 ssl default_server;
    ssl_reject_handshake on;
    return 444;
}
```

nginx needs the `Upgrade`/`Connection` headers set explicitly, and its default
`client_max_body_size` of 1m rejects most log archives with `413`.

## Traefik

Static configuration (`traefik.yml`):

```yaml
entryPoints:
  websecure:
    address: ":443"
    transport:
      respondingTimeouts:
        readTimeout: 0   # the 60s default covers the whole upload body
certificatesResolvers:
  le:
    acme:
      email: admin@example.com
      storage: /var/lib/traefik/acme.json
      tlsChallenge: {}
providers:
  file:
    filename: /etc/traefik/station.yml
```

`/etc/traefik/station.yml`:

```yaml
http:
  routers:
    station:
      rule: Host(`station.example.com`)
      entryPoints: [websecure]
      service: station
      tls:
        certResolver: le
  services:
    station:
      loadBalancer:
        servers:
          - url: http://127.0.0.1:8787
```

Traefik handles WebSockets and forwarding headers on its own. It has no body
size limit unless you add the `buffering` middleware.

## Without TLS

On a network you trust (your LAN, a VPN like Tailscale) you can skip the proxy.
Daemons refuse an `http://` station unless they run with
`RUNWISP_STATION_ALLOW_INSECURE=true`, and the Connect runner wizard adds it
for you when the station URL is `http://`. Browsers sign in fine over plain
HTTP; see [Signing in over plain HTTP](troubleshooting.md#signing-in-over-plain-http).

## Publishing the port

With the proxy on the same host, publish the station on loopback only
(`127.0.0.1:8787:8787` in `compose.yml`) so nothing reaches it around the
proxy. The ops listener (`/healthz`, `/readyz`, `/metrics`) is on
`127.0.0.1:9787` and should stay off the internet; see
[Monitoring](monitoring.md).
