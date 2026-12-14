# Callout deployment runbook

Everything here runs on free tiers (₹0): an Oracle Cloud Always Free VM in Mumbai runs
Postgres, the server and Caddy; the site runs on Cloudflare Pages. Do the steps in order.

## 1. Oracle Cloud account

1. Go to <https://www.oracle.com/cloud/free/> and click **Start for free**.
2. Fill in the form. Set **Home Region** to **India West (Mumbai)**. You cannot change it later.
3. A card is needed for verification. Always Free resources are not charged.

## 2. Create the VM

1. In the Oracle console: **hamburger menu > Compute > Instances > Create instance**.
2. **Image and shape > Edit > Change image**: choose **Canonical Ubuntu 24.04**.
3. **Change shape > Ampere**: choose **VM.Standard.A1.Flex** with **2 OCPU and 12 GB** memory.
   The A1 shape is required for the busy-line test.
4. **Networking > Edit**: choose **Create new virtual cloud network** and **Create new public subnet**
   (the defaults are fine), and set **Public IPv4 address** to **Automatically assign public IPv4 address**.
5. Under **Add SSH keys**, choose **Generate a key pair** and download both keys (or paste your own public key).
6. Click **Create**.

If you see **Out of capacity**, retry later or pick another **availability domain** under
**Placement**. Only if A1 never becomes available, use **VM.Standard.E2.1.Micro** and set
`CALLOUT_MAX_LOAD_SESSIONS=0` in `.env` (busy-line is then disabled).

## 3. Reserve the public IP

The automatic IP can change; a reserved one stays yours.

1. **Networking > IP management > Reserved public IPs > Reserve public IP address** (name it, choose **Create**).
2. Open your instance, **Attached VNICs > the VNIC > IPv4 addresses**, edit the address, choose
   **No public IP**, save; then edit again and choose **Reserved public IP** with the one you created.
3. Optional: upgrade the account to **Pay As You Go** (**Billing > Upgrade**) so idle Always Free
   instances are not reclaimed. It stays ₹0 as long as you only use Always Free shapes.

## 4. Open ports in the VCN

**Networking > Virtual cloud networks > your VCN > Subnets > the public subnet > Security Lists >
Default Security List > Add Ingress Rules**. Source CIDR `0.0.0.0/0`, add three rules:

| Protocol | Destination port |
| --- | --- |
| TCP | 80 |
| TCP | 443 |
| UDP | 50000 |

## 5. Open ports in the VM firewall

**Oracle Ubuntu images ship iptables rules that block everything except SSH.** SSH in
(`ssh -i <key> ubuntu@<reserved-ip>`) and run:

```sh
sudo iptables -I INPUT -p tcp --dport 80 -j ACCEPT
sudo iptables -I INPUT -p tcp --dport 443 -j ACCEPT
sudo iptables -I INPUT -p udp --dport 50000 -j ACCEPT
sudo netfilter-persistent save
```

Do this once, before installing Docker. After Docker is running, do not run
`netfilter-persistent save` or `netfilter-persistent reload` again: they would save or flush
Docker's own iptables rules (the ones that publish container ports) and break networking until
Docker is restarted. If you must change the firewall later, add the rule with `iptables -I INPUT`
and, to keep it, run `sudo systemctl stop docker docker.socket`, then `sudo netfilter-persistent save`,
then `sudo systemctl start docker`.

## 6. Install Docker

```sh
curl -fsSL https://get.docker.com | sudo sh
sudo usermod -aG docker ubuntu
```

Log out and back in, then check `docker compose version`.

Clone the repo. A public repo needs nothing: `git clone <repo url> callout`. A private repo needs
credentials:

- Token: on GitHub, **Settings > Developer settings > Personal access tokens > Fine-grained tokens >
  Generate new token**, pick only this repo, **Contents: Read-only**. Then
  `git clone https://<token>@github.com/<you>/<repo>.git callout`.
- Or a deploy key: on the VM run `ssh-keygen -t ed25519 -f ~/.ssh/callout_deploy -N ""` and
  `cat ~/.ssh/callout_deploy.pub`; in the repo go to **Settings > Deploy keys > Add deploy key**, paste it
  (leave write access off). Then
  `GIT_SSH_COMMAND="ssh -i ~/.ssh/callout_deploy" git clone git@github.com:<you>/<repo>.git callout`.

Then `cd callout/deploy`.

## 7. DuckDNS name

1. Sign in at <https://www.duckdns.org>, type a subdomain (for example `callout-demo`) and click **add domain**.
2. In the **current ip** box enter the reserved IP and click **update ip**.
3. Your API domain is `callout-demo.duckdns.org`.

## 8. MaxMind account

1. Sign up at <https://www.maxmind.com/en/geolite2/signup> (free GeoLite2).
2. Note your **Account ID** (shown after login).
3. **Manage license keys > Generate new license key**. Name it anything, answer **Yes** to "Will this
   key be used for GeoIP Update?", and copy the key immediately (it is shown once).

## 9. Cloudflare Pages

Do this before the server starts: the server needs the site's URL, and the site only needs your DuckDNS name.

1. <https://dash.cloudflare.com> > **Workers & Pages**. Click **Create application**. If it opens the
   Workers flow, use the **Pages** tab or the **Looking to deploy Pages? Get started** link, then
   **Import an existing Git repository** (the label may differ slightly). Connect GitHub and pick the repo.
2. **Project name**: choose one. Build settings:
   - **Framework preset**: None
   - **Build command**: `npm run build` (Pages installs dependencies itself; writing
     `npm ci && npm run build` is also fine and harmless)
   - **Build output directory**: `dist`
   - **Root directory (advanced)**: `web`
3. **Environment variables (Production)**:
   - `VITE_API_BASE` = `https://<sub>.duckdns.org`. The production build fails without it.
   - `VITE_SITE_URL` = `https://<project>.pages.dev`. The production build fails without it. Use the
     exact URL Cloudflare assigns (it can have a suffix, such as `<project>-ab1.pages.dev`; it is
     shown on the project page, and you can also type your project name first and check it). If it
     differs from what you entered, fix the variable under **Settings > Variables and Secrets** and
     redeploy.
   - `NODE_VERSION` = `24` (the web tooling needs Node 22.12 or newer; 24 is what CI uses).
4. **Save and Deploy**.
5. Deep links such as `/map` work through Pages' default single-page-app fallback, because the site
   has no top-level `404.html`. Do not add a `_redirects` catch-all (`/* /index.html 200`): Pages treats
   it as an infinite loop and ignores it.

## 10. Configure and start

Still in `callout/deploy` on the VM:

```sh
cp .env.example .env
openssl rand -hex 24     # use the output as POSTGRES_PASSWORD
nano .env                # fill in every value, save with Ctrl+O, exit with Ctrl+X
docker compose up -d --build
```

- `API_DOMAIN`: your DuckDNS name. `CALLOUT_PUBLIC_IP`: the reserved IP.
- `CALLOUT_ALLOWED_ORIGIN`: the exact Cloudflare Pages URL from step 9, with no trailing slash.
- Compose refuses to start if a required value is empty.
- `POSTGRES_PASSWORD` only takes effect when the database volume is first created. Changing it later in
  `.env` does not change the password inside Postgres (and the server would then fail to log in).

**First start and GeoIP.** The server exits at startup if the GeoLite2 `.mmdb` files are not in
the GeoIP volume yet (`restart: unless-stopped` retries it). On the very first run `geoipupdate`
needs a minute to download them, so expect the server to restart a few times in the first
minutes; that is normal. Check with `docker compose ps`; if it keeps restarting after ~5 minutes,
look at `docker compose logs geoipupdate` (usually a wrong account ID or licence key).

## 11. Smoke test

```sh
curl https://<sub>.duckdns.org/healthz
```

Then open the Pages site and run a full test from a phone on Wi-Fi, and another on mobile data.

## Operating it

- **Update**: `cd callout && git pull && cd deploy && docker compose up -d --build`
- **Logs**: `docker compose logs -f server` (also `caddy`, `postgres`, `geoipupdate`). Callout and
  Caddy write no client IPs to logs: Caddy has no access log, and its error and TLS-handshake
  loggers, which would include addresses, are excluded in the Caddyfile. Logs rotate (3 files of 10 MB per service).
- **Diagnosing upstream failures**: because those Caddy loggers are excluded for privacy, a 502 or other
  proxy failure leaves no trace in `docker compose logs caddy`. Look at the server instead:
  `docker compose logs server` (and `docker compose ps` to see whether it is restarting).
- **Back up Postgres**:
  `docker compose exec -T postgres pg_dump -U callout callout | gzip > callout-$(date +%F).sql.gz`
- **Monthly egress counter** (months are UTC; busy-line is skipped while the count is above
  `CALLOUT_EGRESS_CAP_GB` × the fraction of the month gone + 5% of the cap, and always at the cap):
  `docker compose exec postgres psql -U callout -c "SELECT month, round(bytes/1e9,1) AS gb FROM egress_monthly ORDER BY month DESC LIMIT 3;"`

## Local smoke test

This needs Docker Compose v2.24.4 or newer (`docker compose version`): the override file uses the
`!override` tag to replace the server's volumes and Caddy's ports, which older versions do not support.

To check the whole stack on your own machine (Docker only, no MaxMind account), create a throwaway
env file **outside the repo** with `API_DOMAIN=localhost`, `CALLOUT_PUBLIC_IP=127.0.0.1`,
`CALLOUT_ALLOWED_ORIGIN=http://localhost:5173`, a `POSTGRES_PASSWORD`, dummy `GEOIPUPDATE_*` values and,
if ports 80/443 are busy, `SMOKE_HTTP_PORT` and `SMOKE_HTTPS_PORT`. Then, from `deploy/`:

```sh
docker compose -p callout-smoke --env-file /path/to/smoke.env -f docker-compose.yml -f docker-compose.smoke.yml up -d --build
curl -k https://localhost/healthz
docker compose -p callout-smoke --env-file /path/to/smoke.env -f docker-compose.yml -f docker-compose.smoke.yml down -v
```

The override turns off geoipupdate and mounts the repo's small test GeoIP databases instead.

## Costs and limits

Oracle Always Free includes 10 TB/month of outbound traffic. Callout's cap of 8000 GB
(`CALLOUT_EGRESS_CAP_GB`) stays under it. The cap is paced over the month (5% of it is available
on the 1st, 55% by mid-month), so a busy day can't spend it all, and busy-line is skipped above
the paced share. Everything else (Cloudflare Pages, DuckDNS, GeoLite2, Let's Encrypt) is free.

## Privacy

Callout's server stores and logs no IP addresses. Caddy has no access log, the server does not log
requests or client addresses, and the database holds only coarse location and a rotating hashed
tester ID. (Cloudflare Pages, which serves the static site, sees visitors' IP addresses like any
web host.)
