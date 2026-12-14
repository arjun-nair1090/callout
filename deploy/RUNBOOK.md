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
4. Under **Add SSH keys**, choose **Generate a key pair** and download both keys (or paste your own public key).
5. Click **Create**.

If you see **Out of capacity**, retry later or pick another **availability domain** under
**Placement**. Only if A1 never becomes available, use **VM.Standard.E2.1.Micro** and set
`CALLOUT_MAX_LOAD_SESSIONS=0` in `.env` (busy-line is then disabled).

## 3. Reserve the public IP

1. **Networking > IP management > Reserved public IPs > Reserve public IP address**.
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

## 6. Install Docker

```sh
curl -fsSL https://get.docker.com | sudo sh
sudo usermod -aG docker ubuntu
```

Log out and back in, then check `docker compose version`. Clone the repo:
`git clone <your repo url> callout && cd callout/deploy`.

## 7. DuckDNS name

1. Sign in at <https://www.duckdns.org>, type a subdomain (for example `callout-demo`) and click **add domain**.
2. In the **current ip** box enter the reserved IP and click **update ip**.
3. Your API domain is `callout-demo.duckdns.org`.

## 8. MaxMind account

1. Sign up at <https://www.maxmind.com/en/geolite2/signup> (free GeoLite2).
2. Note your **Account ID** (shown after login).
3. **Manage license keys > Generate new license key**. Name it anything, answer **Yes** to "Will this
   key be used for GeoIP Update?", and copy the key immediately (it is shown once).

## 9. Configure and start

Still in `callout/deploy` on the VM:

```sh
cp .env.example .env
openssl rand -hex 24     # use the output as POSTGRES_PASSWORD
nano .env                # fill in every value, save with Ctrl+O, exit with Ctrl+X
docker compose up -d --build
```

- `API_DOMAIN`: your DuckDNS name. `CALLOUT_PUBLIC_IP`: the reserved IP.
- `CALLOUT_ALLOWED_ORIGIN`: the exact Cloudflare Pages URL from step 10 (set it, then run
  `docker compose up -d` again once you know the URL).
- Compose refuses to start if a required value is empty.

**First start and GeoIP.** The server exits at startup if the GeoLite2 `.mmdb` files are not in
the GeoIP volume yet (`restart: unless-stopped` retries it). On the very first run `geoipupdate`
needs a minute to download them, so expect the server to restart a few times in the first
minutes; that is normal. Check with `docker compose ps`; if it keeps restarting after ~5 minutes,
look at `docker compose logs geoipupdate` (usually a wrong account ID or licence key).

## 10. Cloudflare Pages

1. <https://dash.cloudflare.com> > **Workers & Pages > Create > Pages > Connect to Git**; pick the repo.
2. **Project name**: choose one. Build settings:
   - **Framework preset**: None
   - **Build command**: `npm ci && npm run build`
   - **Build output directory**: `dist`
   - **Root directory (advanced)**: `web`
3. **Environment variables (Production)**:
   - `VITE_API_BASE` = `https://<sub>.duckdns.org`
   - `VITE_SITE_URL` = `https://<project>.pages.dev` . The production build fails without it. Use the
     exact URL Cloudflare assigns after the project is created (it can have a suffix, such as
     `<project>-ab1.pages.dev`; check **Workers & Pages > your project**).
   - `NODE_VERSION` = `24` (the web tooling needs Node 22.12 or newer; 24 is what CI uses).
4. **Save and Deploy**. If you needed to correct `VITE_SITE_URL`, edit it under **Settings >
   Variables and Secrets** and redeploy.
5. `web/public/_redirects` contains the single-page-app rule (`/* /index.html 200`); Pages applies
   it automatically, so deep links like `/map` work.
6. Put the Pages URL into `CALLOUT_ALLOWED_ORIGIN` in the VM's `.env` and run `docker compose up -d`.

## 11. Smoke test

```sh
curl https://<sub>.duckdns.org/healthz
```

Then open the Pages site and run a full test from a phone on Wi-Fi, and another on mobile data.

## Operating it

- **Update**: `cd callout && git pull && cd deploy && docker compose up -d --build`
- **Logs**: `docker compose logs -f server` (also `caddy`, `postgres`, `geoipupdate`). Callout and
  Caddy write no client IPs to logs; Caddy has no access log.
- **Back up Postgres**:
  `docker compose exec -T postgres pg_dump -U callout callout | gzip > callout-$(date +%F).sql.gz`
- **Monthly egress counter** (busy-line is skipped once it reaches `CALLOUT_EGRESS_CAP_GB`; months are UTC):
  `docker compose exec postgres psql -U callout -c "SELECT month, round(bytes/1e9,1) AS gb FROM egress_monthly ORDER BY month DESC LIMIT 3;"`

## Costs and limits

Oracle Always Free includes 10 TB/month of outbound traffic. Callout's cap of 8000 GB
(`CALLOUT_EGRESS_CAP_GB`) stays under it, and busy-line is skipped above the cap. Everything
else (Cloudflare Pages, DuckDNS, GeoLite2, Let's Encrypt) is free.

## Privacy

No IP addresses are stored or logged. Caddy has no access log, the server does not log requests
or client addresses, and the database holds only coarse location and a rotating hashed tester ID.
