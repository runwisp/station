# HTTPS

The station speaks plain HTTP on port 8787. That's fine on a network you trust. If it can be
reached from the internet, put HTTPS in front of it, because passwords and logs would otherwise
travel where others can read them.

HTTPS is done by a second program, a reverse proxy. It holds the certificate, accepts the
browser's connection on port 443, and passes everything on to the station. Station comes with one,
Caddy, which gets a free certificate by itself. If you already run nginx, Traefik or your own
Caddy, use that instead.

You need a name for the station, like `station.example.com`, that points to its server in DNS. It
has to be a name of its own; a path like `example.com/station/` doesn't work. Browsers and your
servers both use this name.

## With the bundled Caddy

This is for a station installed with [Docker Compose](install.md#docker-compose) on a server with
nothing else on ports 80 and 443.

1. Add a DNS record for `station.example.com` with the server's address, and let ports 80 and 443
   through the firewall. The certificate authority uses them to check that the name is yours.
2. In the directory with `compose.yml`, add three lines to `.env`:

   ```sh
   COMPOSE_PROFILES=tls
   RUNWISP_DOMAIN=station.example.com
   RUNWISP_HTTP_PUBLISH=127.0.0.1:8787
   ```

   The first starts the Caddy container, the second is your name for the station. The third closes
   port 8787 to the outside, so nobody gets around the encryption.
3. Start it:

   ```sh
   docker compose up -d
   ```

4. After about a minute, check it from another machine:

   ```sh
   curl https://station.example.com/healthz
   ```

   The answer contains `"status":"ok"`. Now open `https://station.example.com` in the browser.

If there's no answer, `docker compose logs caddy` says what the certificate authority complained
about. Usually the DNS record is missing or port 80 is closed.

You can skip the rest of this page, unless servers were connected already. Those still use the old
address: see [Servers that are already connected](#servers-that-are-already-connected).

## With your own proxy

1. Add the station to your proxy, starting from one of the examples below. They assume that the proxy
   runs on the same machine as the station.
2. Tell the station to trust the proxy. A proxy passes on the visitor's address and "this was HTTPS"
   in extra headers. The station ignores these unless it knows the proxy, since anyone could send
   them. With Docker Compose, add to `.env`:

   ```sh
   RUNWISP_HTTP_TRUSTED_PROXIES=172.16.0.0/12
   ```

   The value is the address the proxy connects from, as the station sees it. `172.16.0.0/12` covers
   Docker's own networks, which is where a proxy on the host appears to come from. If the proxy is a
   container in the same Compose project, use its service name, like `nginx`. For a station installed
   as a binary, put `RUNWISP_HTTP_TRUSTED_PROXIES=127.0.0.1` in `/etc/runwisp-station.env`.
3. Close port 8787 to the outside. With Docker Compose, add this to `.env` too:

   ```sh
   RUNWISP_HTTP_PUBLISH=127.0.0.1:8787
   ```

   Don't count on ufw or firewalld for that: ports published by Docker go around them. For a binary,
   set `RUNWISP_HTTP_ADDR=127.0.0.1:8787`.
4. Restart the station: `docker compose up -d`, or `sudo systemctl restart runwisp-station`.

Then check three things. `curl https://station.example.com/healthz` answers with
`"status":"ok"`. The
dashboard opens without the banner **Your reverse proxy isn't trusted**; if you see it, it names the
address to put in `RUNWISP_HTTP_TRUSTED_PROXIES`. And when you click **Run now** on a task, the
output appears while the script is still running.

[Set a variable](configuration.md#set-a-variable) has more on where settings go.

### Caddy

Add this to your `Caddyfile`:

```caddyfile
station.example.com {
	reverse_proxy 127.0.0.1:8787 {
		flush_interval -1
	}
}
```

Caddy gets the certificate and sets the headers itself. `flush_interval -1` passes live output on at
once.

### nginx

nginx needs a certificate first, for example from `certbot certonly`. Most lines below change a default
that gets in Station's way:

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

    # servers upload logs; the default allows 1 MB
    client_max_body_size 1g;
    # pass uploads on without storing them first
    proxy_request_buffering off;

    location / {
        proxy_pass http://127.0.0.1:8787;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # servers connect over a WebSocket
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        # show output while a script runs
        proxy_buffering off;
        # don't cut quiet connections
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }
}

server {
    listen 80;
    server_name station.example.com;
    return 301 https://$host$request_uri;
}
```

Check it with `sudo nginx -t`, then `sudo systemctl reload nginx`.

### Traefik

In the static configuration, `traefik.yml`:

```yaml
entryPoints:
  websecure:
    address: ":443"
    transport:
      respondingTimeouts:
        # the default cuts log uploads off after 60 seconds
        readTimeout: 0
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

In `/etc/traefik/station.yml`:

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

Traefik handles WebSockets and the headers by itself, and doesn't limit upload size unless you add the
`buffering` middleware.

### Any other proxy

It has to:

1. pass on WebSocket connections at `/api/v1/runner/ws`, because that's how your servers connect
2. pass on responses of the type `text/event-stream` without collecting them first, for live output
3. leave quiet connections open for more than 20 seconds
4. accept uploads up to 1 GiB, and not time out while one is going on
5. send `X-Forwarded-For` and `X-Forwarded-Proto`, and keep the original `Host`

## Servers that are already connected

A daemon keeps using the address it was installed with. If that was
`http://<address>:8787` and you closed that port, the server shows as **Offline**. For each such server,
open its runner, click **Connect command**, then **Generate token**. Check that the address in the
command is `https://station.example.com`, and run it on the server. With Docker, run `docker rm -f
runwisp` first.

Crontab lines with a [check-in](check-ins.md) contain the old address too. On those servers, run
`crontab -e` and replace `http://<address>:8787` with `https://station.example.com`.

To avoid all this, set up HTTPS before you connect the first server.

## Without HTTPS

On a home or office network, or inside a VPN such as Tailscale, plain `http://` is fine. The daemon on
each server refuses it unless you allow it with `RUNWISP_STATION_ALLOW_INSECURE=true`. **Connect
runner** adds that line for you. Passwords and logs then travel unencrypted.
