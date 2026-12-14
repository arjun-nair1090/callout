# Callout

**Test your connection to Mumbai, where Indian game servers are, in 30 seconds in the browser.**

Callout measures packet loss, ping, jitter and lag under load over UDP, then compares you with other testers
on the same ISP in the same state, on the same kind of connection, to help tell whether the lag comes from
your own setup (Wi-Fi, home line or phone signal) or from your ISP. Every test feeds an anonymised live map of
India.

<!--
  TODO(deploy): replace <your-pages-url> with the Cloudflare Pages URL, then uncomment these two links.

- **Live site:** https://<your-pages-url>
- **Live map:** https://<your-pages-url>/map
-->

| Live test with the busy-line phase | Shareable result (demo data) |
| --- | --- |
| ![The test page during the download phase: ping is flat while idle and rises while the line is loaded](docs/screenshots/live-test-busy-line.png) | ![A result page with grade A+, loss, median ping, jitter, spikes and the lag-under-load bars, labelled demo data](docs/screenshots/result-page.png) |

| Map: lag under load, with a state's ISP table and hour-of-day heatmap (demo data) | Map: ping by state (demo data) |
| --- | --- |
| ![The map in lag-under-load mode with the Maharashtra panel open, labelled demo data](docs/screenshots/map-lag-under-load-state-panel.png) | ![The map in ping mode, labelled demo data; states without enough data are grey](docs/screenshots/map-ping.png) |

These screenshots are from a local run. **The ISP and map figures are fake data seeded for the demo, not
real measurements**, and the images labelled "DEMO DATA" carry that notice themselves. The server and browser
were on the same machine, so the ping is about 0 ms; the result page's Mbps line, meaningless on one machine,
is hidden.

<!--
  TODO(deploy): record docs/demo.gif (a full test on the live site), then uncomment this line.

![A full Callout test on the live site](docs/demo.gif)
-->

## What you get

- **A shareable result page** (`/r/<id>`) with packet loss, median ping, jitter and lag spikes, compared with
  other testers on the same ISP in the same state, on mobile data or on broadband like you, over the 24 hours
  before your test, plus a one-paragraph verdict such as "the problem is most likely your Wi-Fi or home line,
  not Airtel" or "others on Jio mobile in Maharashtra are losing packets too". It has a "Copy link to send
  your ISP" button.
- **A lag-under-load grade (A+ to F)** from an optional busy-line test: ping is measured while your line is
  saturated, which shows bufferbloat, the most common home cause of "it lags whenever someone streams".
- **A public map of India** coloured by packet loss, ping or lag under load for each state and ISP, with
  filters for the time window (7 days by default, or 24 h), connection type and ISP, and an hour-of-day
  heatmap (IST) per state that shows evening congestion.

No install, no account, and it works on phones.

## Why

Indian gamers who get lag and packet loss have no evidence of where it comes from. The ISP says it's the
game; the game says it's the ISP. A browser can't run a traceroute, but two things can still separate "my
home" from "my ISP":

1. **Comparison with other people on the same ISP in the same state, on the same kind of connection.** If you
   lose 4% of packets and everyone else on your ISP nearby loses 0.2%, the problem is probably your Wi-Fi or
   home line (or, on mobile data, your phone's signal or location). If they are all losing packets, it's the
   ISP.
2. **A busy-line test.** If your ping is fine when the line is idle but rises by hundreds of milliseconds
   when the line is loaded, the problem is bufferbloat, usually in your router, which you can often fix with SQM
   or Smart QoS.

Every test adds to the shared picture, so the map gets more useful the more people use it.

## How it works

```mermaid
flowchart LR
    B["Browser"]
    P["Cloudflare Pages<br/>static React site"]
    subgraph VM["Oracle Cloud VM, Mumbai (docker compose)"]
        C["Caddy<br/>HTTPS, Let's Encrypt"]
        S["Go server<br/>Pion WebRTC + HTTP API"]
        D[("Postgres")]
        G["geoipupdate<br/>weekly"]
        V[("GeoIP volume<br/>GeoLite2 ASN + City")]
    end
    B -->|"HTTPS: pages, scripts, state shapes"| P
    B -->|"HTTPS: test start, results, map, busy-line load"| C
    C -->|"HTTP :8080"| S
    B <-->|"WebRTC over UDP 50000<br/>probe + control DataChannels"| S
    S --> D
    G --> V
    V -->|"read-only"| S
```

1. You choose how the device is connected (Wi-Fi, cable or mobile data) and press start. The browser creates
   a WebRTC peer connection with two DataChannels and sends its offer to `POST /api/test/start`.
2. The server derives the anonymous daily tester ID from the request's IP (see [Privacy](#privacy)), applies
   the rate limit, looks the IP up in the offline GeoLite2 databases (ASN and city), decides whether the
   busy-line phase may run, and answers with its SDP. The IP is then dropped.
3. The DataChannels connect directly to the Go server on UDP port 50000. The server sends the probes, the
   browser echoes them, and the server times them. Phase changes, live progress and the final test ID come
   over the reliable control channel, so the page can draw a live ping graph.
4. If the busy-line phase runs, the browser opens parallel HTTPS streams to the load endpoints through Caddy
   while the probes continue.
5. The server stores the summary and sends the test ID. The browser opens `/r/<id>`.
6. The map page reads thresholded aggregates from `GET /api/map` and `GET /api/heatmap`.

One Go binary does the WebRTC signalling, probing, load endpoints, API and storage. Caddy only terminates
TLS for the API domain. The probes never pass through it; only the HTTPS requests do, including the
busy-line load streams.

## Measurement method

### The probes are sent by the server, so a client can't fake them

The server sends each probe and the browser only echoes it back unchanged. Each probe is 100 bytes: a type
byte, a 4-byte sequence number, an **8-byte random nonce**, and padding to about the size of a game packet.
The server counts an echo only if its length, sequence number and nonce match a probe it sent and has not
yet seen answered, and only if the echo arrives within **1 s**. Everything else is ignored.

The nonce is random for each probe, so a client can't answer a probe before it has received it. Editing
the JavaScript can delay or drop echoes, which makes a result worse, but it can't make one better. The
server computes every number itself; the browser never reports a measurement. The busy-line Mbps figures
are measured the same way: the server counts the bytes it sends and receives on the load streams.

### The probe channel behaves like UDP

WebRTC DataChannels run SCTP over DTLS over UDP. The `probe` channel is created with
`ordered: false, maxRetransmits: 0`: a lost message is never retransmitted and never holds up later ones,
so a lost probe is simply lost, as it would be for a game's UDP packet. The server accepts a `probe` channel
only if it is unordered with zero retransmits. A separate `control` channel (ordered and reliable) carries
phase changes, progress and the final test ID, so a lost packet can't lose someone's result link.

Callout never falls back to TCP. TCP retransmits would hide exactly the packet loss we are trying to
measure. If the channels don't open within **10 s**, the result is "UDP is blocked on this network" and
nothing is stored. No STUN or TURN servers are involved: the browser connects out to the server's public
IP, which works through home NAT and mobile carrier-grade NAT.

### Phases

| Phase | Probes | Duration | Counted |
| --- | --- | --- | --- |
| `idle` | 600, one every 50 ms (20 per second) | 30 s | all 600 |
| `download` (busy-line only) | 200 | 10 s | the last 180: the first 20 (1 s) are warm-up |
| `upload` (busy-line only) | 200 | 10 s | the last 180: the first 20 (1 s) are warm-up |

After the last probe the server waits 1 s for late echoes and then summarises each phase.

**Busy-line test.** This is a checkbox that is on by default for Wi-Fi and cable and off for mobile data,
because it uses data: 10 s of download and 10 s of upload at full speed, which is up to ~1 GB or more on
fast fibre. The server issues a one-time 128-bit token with the test. During `download` the browser runs 4 parallel streams from `GET /api/load/down`; during `upload` it
runs 4 parallel streams to `POST /api/load/up`. The load endpoints accept only the current test's token,
only during the matching phase, at most **4 streams per direction**, and each request for at most **12 s**.
Download data is random, so nothing on the path can compress it. Mbps excludes the first second of each
phase, the same warm-up as the ping figures. **Mbps is a secondary, approximate figure, not a speed test.**

### Definitions

All figures for a phase are computed from that phase's counted probes. The headline numbers and everything
on the map come from the **idle phase only**.

| Metric | Definition |
| --- | --- |
| **Loss** | The percentage of counted probes with no valid echo within 1 s. |
| **Median ping** | The median round-trip time of the echoed probes. |
| **p95** | The 95th-percentile round-trip time (nearest rank). |
| **Jitter** | The mean absolute difference between consecutive echoed round-trip times, in send order. |
| **Spikes** | The number of echoed probes whose round-trip time is more than the median plus 50 ms. |
| **Bloat** | max(download median, upload median) minus the idle median, floored at 0 ms. |
| **Grade** | Bloat on the common bufferbloat scale: **A+** < 5 ms, **A** < 30, **B** < 60, **C** < 200, **D** < 400, **F** ≥ 400. |

### Colour bands

The map and the result page use the same bands for each metric. Each band also has a word, so colour is
never the only cue. Cells below the [publication threshold](#the-map) are grey, labelled "Not enough data".

| Band | Packet loss | Ping (idle median) | Lag under load (bloat) |
| --- | --- | --- | --- |
| 1 | Clean: under 0.5% | Fast: under 30 ms | A+ / A: under 30 ms |
| 2 | Minor: 0.5% to under 1% | OK: 30 to under 60 ms | B: 30 to under 60 ms |
| 3 | Bad: 1% to under 3% | Slow: 60 to under 100 ms | C: 60 to under 200 ms |
| 4 | Severe: 3% or more | Very slow: 100 ms or more | D / F: 200 ms or more |

### Verdicts

The result page's verdict follows the first rule that matches. "Peers" are other tests on the same ISP in
the same state and the same **connection class** (mobile data, or broadband: Wi-Fi and cable together),
from the 24 hours before the test. Mobile data and home broadband on the same ISP are never mixed: Jio's 4G
and JioFiber share one network number, and so do Airtel's mobile and broadband, but they behave too
differently to compare. Because the window ends at the test, a shared result link shows the same comparison
whenever it is opened. The comparison is used only when there are enough peers (5 tests from 3 testers),
and a test whose ISP couldn't be identified is never compared.

| Verdict | When |
| --- | --- |
| Probably your own connection | Your loss is ≥ 1% and about 3× your peers' median loss or more. |
| Probably your ISP | Your loss is ≥ 1% and your peers' median loss is also ≥ 1%. |
| Losing packets | Your loss is ≥ 1%, but neither rule above applies, or there aren't enough peers yet. |
| Bufferbloat | Lag-under-load grade C, D or F. |
| Lag spikes | 10 or more spikes. |
| Clean | Anything else. |

The wording names the likely local cause for the connection you chose:

| Connection | "Probably your own connection" says | Lag spikes are usually |
| --- | --- | --- |
| Wi-Fi | your Wi-Fi or home line (try a cable to confirm) | someone else using the internet, or Wi-Fi interference |
| Cable | your home line or router | someone else using the internet |
| Mobile data | your phone's signal or location (try again from another spot) | your phone's signal or location |

For bufferbloat, Wi-Fi and cable tests are pointed at SQM or Smart QoS in the router; mobile data tests are
told to pause other downloads and streams on the phone.

## The map

- Every state is split by ISP, and there is also a total for each state. Each cell shows the **median** of
  the tests' idle loss, idle median ping and jitter; lag under load is the median bloat of the tests that
  ran the busy-line phase.
- A cell is published only with **at least 5 tests from at least 3 distinct testers** in the window. Lag under
  load has its own threshold, counted over busy-line tests only. Below the threshold the API returns only
  the cell's test counts, with its numbers zeroed, and the map shows it grey as "not enough data".
- Windows are the last 7 days (the default) or the last 24 hours. Testers are counted per IST day, because tester IDs
  change daily (see below). Over 7 days the same person on two days therefore counts twice. That slightly
  overcounts, and it's accepted.
- The hour-of-day heatmap groups a state's tests by ISP and IST hour, with the same thresholds per cell.
- Only tests located in India with a known state appear on the map. A test whose ISP couldn't be identified
  counts towards its state's total but forms no ISP cell, heatmap row or ISP filter entry.
- While no state has reached the threshold, the map says so: states colour in once they have 5 tests from
  3 different people, and it shows how many tests there are so far.

## Privacy

**Callout's server never stores or logs an IP address.** (The website itself is static files on Cloudflare
Pages, which, like any web host, sees the IP addresses of the browsers that load it.) The server uses the
request's IP for two things during `POST /api/test/start`, and then drops it:

1. **A GeoLite2 lookup**, which gives the country, state, city (if the database has one), ASN and ISP name.
   The ISP's AS organisation name is mapped to a familiar brand (Jio, Airtel, BSNL, Vi, ACT and others).
2. **A tester ID**: the first 128 bits of HMAC-SHA256 of the IP under a 32-byte random secret. The secret
   exists only in the server's memory and is replaced at IST midnight (and whenever the server restarts).
   Once it is gone, a stored ID can't be turned back into an IP or linked to the same person on another
   day. When a client arrives over IPv6, its **address is hashed by its /64 prefix**, because Indian mobile
   carriers give each device many addresses and one phone shouldn't count as many testers. The documented
   deployment is IPv4-only (the VM has a public IPv4 address and the DuckDNS name only an IPv4 record), so
   in practice every client arrives over IPv4, and people behind carrier-grade NAT who share one public
   address also share a tester ID and a rate limit.

The tester ID is used for the map's distinct-tester threshold and for the rate limit of **10 tests per hour**
(a test turned away because the server is busy, or refused because results can't be saved right now,
isn't counted).

**What is stored for each test:**

- a random 10-character test ID and the time (UTC)
- the connection type you chose
- coarse location: country, state and city from GeoLite2, plus the ISP name and ASN
- the daily tester ID
- the idle-phase summary: probes sent and received, loss, median ping, p95, jitter and spikes
- if the busy-line phase ran: download and upload median ping and loss, bloat, grade and approximate Mbps;
  otherwise the reason it was skipped

Separately, the server keeps one counter of busy-line download bytes for each month. It holds no per-person
data.

**What is never stored:** IP addresses (in the database, logs or error messages), the full IPv6 address,
the per-probe ping series, the browser's user agent, cookies, accounts, names or emails, or anything
more precise than GeoLite2's city.

This is enforced in the code, not just promised:

- the server has no request logging, and Go's own HTTP error log is discarded because it includes client
  addresses
- the panic handler logs only the path
- Pion's logging is off, and WebRTC errors that could contain ICE candidate addresses are never logged
- Caddy has no access log, and the Caddyfile excludes its error, reverse-proxy and TLS loggers, which
  would print addresses

A test that doesn't finish (the tab is closed or hidden, or the connection drops) is not stored.

A result page is public to anyone who has its link. It shows the ISP, state, connection type and time; the
API response for it also includes the city.

## Fairness

A public map that calls out ISPs has to be fair to them, and to the people using it.

- **Map numbers use the idle phase only.** Ping under load depends mostly on the tester's own line and router
  at that moment, so it never affects the loss or ping colours. Lag under load is a separate view.
- **No colour on thin data.** The 5-test, 3-tester threshold, medians rather than means, and the
  10-tests-per-hour rate limit stop one person or one bad evening from painting an ISP red.
- **An ISP is blamed only on evidence.** The verdict says "your ISP" only when enough other testers on the
  same ISP in the same state, on the same class of connection, are losing packets too.
- **At most 2 busy-line phases run at once, server-wide.** This is `CALLOUT_MAX_LOAD_SESSIONS`, default 2; 0
  turns the busy-line test off. It limits how much load traffic shares the server's link with everyone
  else's probes. A test that can't get a slot runs idle-only and says so, rather than queuing.
- **Monthly egress cap, paced over the month.** The server counts busy-line download bytes for each UTC
  month, against `CALLOUT_EGRESS_CAP_GB` (default 8000 GB, under Oracle's free 10 TB), so the free hosting
  can never start costing money. The budget is spread over the month: a test may run the busy-line phase
  only while this month's count is below the cap × the fraction of the UTC month gone, plus a burst
  allowance of 5% of the cap, and never above the cap itself. On the 1st that allows 5% of the cap
  (400 GB by default); by mid-month, 55%. So a burst of popularity can't spend the whole month's budget
  in a day. The check runs when each test starts; above it, tests run idle-only and say so.
- **Capacity.** At most 50 tests run at once (`CALLOUT_MAX_SESSIONS`). Beyond that, people see "busy, try
  again in a minute" instead of a degraded measurement.

## Limitations: what this can't tell you

- **One vantage point.** Every test measures the path to one VM in Mumbai. Mumbai stands in for where
  Indian game servers are, but a particular game's servers may be reached by a different route or through
  different peering. Callout doesn't measure any game's servers, so a clean result is strong evidence about
  your line and ISP, not a guarantee for one specific game.
- **Browser overhead.** The probes go through the browser's WebRTC stack (SCTP over DTLS) and the page's
  JavaScript. That adds a little latency and jitter that a native game client wouldn't have. Browsers slow
  down hidden tabs, so the test stops (and stores nothing) if its tab is hidden before it finishes.
- **Wi-Fi or line?** The test measures everything between the device and Mumbai, including your Wi-Fi.
  Connection type is whatever you selected, and the server can't verify it. Testing again on a cable is the
  best way to separate the two.
- **GeoIP can be wrong.** State and ISP come from the free GeoLite2 databases. Mobile carriers use
  carrier-grade NAT, so a phone can appear in another state. ISP names are matched from the AS organisation
  name, and an unknown one shows as-is.
- **Shared addresses.** Many mobile users can share one public IPv4 address behind carrier-grade NAT. They
  then count as one tester and share one rate limit.
- **The map shows only areas with enough testers.** Grey means "not enough data", not "fine". Testers
  are self-selected, and people with problems are more likely to test.
- **No per-hop view.** A browser can't traceroute, so Callout can't say which hop in the ISP is at fault, only
  whether the problem looks local or shared by the ISP's customers.
- **Busy-line limits.** Four streams per direction may not saturate very fast lines, and the busy-line test
  needs a free slot and remaining monthly budget.

## Tech stack

- **Server:** Go 1.27 with [Pion WebRTC](https://github.com/pion/webrtc) v4 (DataChannels, one UDP port
  through an ICE UDP mux, a 1:1 NAT host candidate), `net/http`, pgx v5, and geoip2-golang v2. It ships as a
  static binary on a distroless image.
- **Database:** Postgres 17. The map aggregates are plain SQL (`percentile_cont` medians, `GROUPING SETS`
  for state totals, and IST bucketing with `AT TIME ZONE 'Asia/Kolkata'`).
- **Web:** React 19, TypeScript, Vite, React Router, and MapLibre GL with **no base tiles**: only our own
  state shapes are drawn, so no tile provider can draw different borders. Tested with Vitest and Testing
  Library, and linted with oxlint.
- **Infrastructure (₹0):** an Oracle Cloud Always Free A1 VM in Mumbai, Docker Compose, Caddy with Let's
  Encrypt, a DuckDNS name, MaxMind's geoipupdate (weekly), Cloudflare Pages for the site, and GitHub Actions
  for CI.

```
server/   Go: cmd/callout (server), cmd/seed (dev data), internal/{probe,stats,rtc,load,api,store,privacy,geo,verdict}
web/      React site: test page, result page, map
deploy/   docker-compose.yml, Caddyfile, dev and smoke-test compose files, RUNBOOK.md
docs/     design.md (the design) and screenshots
```

[docs/design.md](docs/design.md) explains the design: the problem, the approaches considered, how the test
measures, and how privacy and fairness are handled.

## Run locally

You need Go 1.27.4 or newer, Node 22.12 or newer (CI uses 24) and Docker. The commands use bash syntax, and
each block starts from the repo root.

**1. Postgres.** The dev compose file publishes Postgres on port 5434, which the server's and seed
command's dev defaults expect. It is not the usual 5432 so that it doesn't clash with a Postgres you may
already run; set `CALLOUT_PG_PORT` to change it.

```sh
docker compose -f deploy/docker-compose.dev.yml up -d
```

**2. The server.** `CALLOUT_DEV=1` gives dev defaults: the database at
`postgres://callout:callout@localhost:5434/callout`, the allowed origin `http://localhost:5173`, and a fixed
location (Airtel, Maharashtra), so no MaxMind account is needed. It listens on `:8080` for HTTP and on
UDP 50000. If you use another Postgres port, also set `CALLOUT_DATABASE_URL`.

```sh
cd server
CALLOUT_DEV=1 go run ./cmd/callout
```

**3. Fake data for the map (optional).** In another terminal, insert fake tests spread over the last
7 days. The seed command refuses to run without `CALLOUT_DEV=1`. `-n` defaults to 500.

```sh
cd server
CALLOUT_DEV=1 go run ./cmd/seed -n 500
```

**4. The site.** In development it calls the API at `http://localhost:8080` unless `VITE_API_BASE` is set.

```sh
cd web
npm ci
npm run dev        # http://localhost:5173
```

### Tests

```sh
cd server
CALLOUT_TEST_DATABASE_URL='postgres://callout:callout@localhost:5434/callout?sslmode=disable' go test ./...
```

Without `CALLOUT_TEST_DATABASE_URL`, the store tests are skipped. **The store tests empty the `tests` and
`egress_monthly` tables**, so run the seed again afterwards if you want the dev map back. CI also runs
`go vet` and `go test -race`. The suite includes end-to-end tests that run a real Pion client against the
server over loopback, including one that drops every tenth echo and checks that exactly 10% loss is
measured.

```sh
cd web
npm test
npm run lint
VITE_SITE_URL=https://example.pages.dev VITE_API_BASE=https://api.example.org npm run build   # production builds require both
```

## Deploy

[deploy/RUNBOOK.md](deploy/RUNBOOK.md) is a step-by-step guide. In short:

- An Oracle Cloud Always Free **A1** VM in Mumbai runs `deploy/docker-compose.yml`: Postgres, geoipupdate,
  the Go server and Caddy. TCP 80 and 443 and **UDP 50000** must be open both in the VCN and in the VM's
  firewall.
- A DuckDNS name points at the VM's reserved IP. Caddy gets a Let's Encrypt certificate for it.
- `deploy/.env` (from `.env.example`) holds the domain, the public IP, the site's exact origin for CORS, the
  Postgres password, the MaxMind account ID and licence key, `CALLOUT_MAX_LOAD_SESSIONS` and
  `CALLOUT_EGRESS_CAP_GB`.
- The site deploys to **Cloudflare Pages** from `web/`, with the build command `npm run build` and the output
  directory `dist`. You must set **`VITE_API_BASE`** (the `https://<sub>.duckdns.org` API address) and
  **`VITE_SITE_URL`** (the site's own `https://<project>.pages.dev` address) in the Pages environment
  variables; the production build fails without either. Also set `NODE_VERSION=24`.

## Credits and licences

- **Map boundaries.** The map uses only Callout's own state shapes, from DataMeet's community-maintained
  boundaries, which match the official Survey of India depiction of India's borders. There is no
  third-party base map. State boundaries: [DataMeet India community](https://github.com/datameet/maps/tree/b3fbbde595310b397a55d718e0958ce249a4fa1f/States) (`States/Admin2`, commit b3fbbde), [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/); simplified with mapshaper by `web/scripts/build-states.mjs`.
- **IP geolocation.** This product includes GeoLite Data created by MaxMind, available from
  [https://www.maxmind.com](https://www.maxmind.com). The site's footer carries the same notice. GeoLite
  databases are downloaded at deploy time under MaxMind's GeoLite EULA and are not in this repository.
  The only exceptions are the small test databases in `server/internal/geo/testdata`, used by the Go tests.
- **Fonts.** Chakra Petch and JetBrains Mono are under the SIL Open Font License 1.1. The licence texts are
  in [`web/public/licenses/`](web/public/licenses/) and linked from the site footer.
- **Code.** [MIT](LICENSE), © Callout contributors.
