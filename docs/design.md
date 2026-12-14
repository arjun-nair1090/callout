# Callout: design

Callout is a public website where anyone in India runs a 30-second connection test in the browser and
gets a result they can send to their ISP. Every test lands, anonymised, on a live map of India that shows
which ISPs in which states are losing packets, and when.

This document describes the problem, the choices made and the design as built. The README covers the
measurement method and the privacy rules in full detail; this document explains why they are the way they
are.

## The problem

Online gamers in India get lag and packet loss and have no evidence of where it comes from. The ISP blames
the game, the game blames the ISP. Most of the time the cause is one of three things:

- the player's own setup: Wi-Fi, the home line or router, or on mobile data the phone's signal and location;
- bufferbloat: the line is fine when idle but its latency explodes when someone else downloads, uploads or
  streams;
- the ISP's network, which shows up as many customers in one area having the same problem at the same time.

A browser can't run a traceroute or send ICMP, so it can't point at a hop. But two things it can do still
separate "my home" from "my ISP": comparing a result with other people on the same ISP in the same area,
and measuring the line while it is idle and while it is loaded.

## Goals

1. A browser test, with no install, that measures the path to a server in Mumbai (where Indian game servers
   are hosted): round-trip time, jitter, packet loss and lag spikes, over UDP-like traffic, the kind games
   use.
2. An optional **busy-line test**: right after the idle test, 10 s of download then 10 s of upload while
   ping keeps being measured, graded A+ to F for lag under load.
3. A **public map** of India: per state and ISP, loss, ping and lag under load over the last 7 days or
   24 hours, plus an hour-of-day view per state (evening congestion is the classic ISP problem).
4. A **shareable result page** per test that compares the result with others on the same ISP, in the same
   state, on the same kind of connection, and gives a plain-language verdict.

## Non-goals

- Not a speed test. Download and upload Mbps are a side effect of the busy-line test, shown as small text,
  never as the headline.
- No accounts or logins.
- India only, with one test server, in Mumbai.
- No native app. The browser test works on phones.
- Callout does not measure any game's servers. It measures to the same city, and its copy says "to Mumbai,
  where Indian game servers are", never more.

## What would count as failure even if it worked

- **Storing IP addresses**, or anything else that identifies a person.
- **A map that looks authoritative on thin data.** Colouring "Airtel, Kerala = bad" from two tests is
  misleading and unfair to the ISP. Cells without enough data must show as "not enough data".
- **Falling back to TCP when UDP is blocked.** TCP retransmissions hide exactly the packet loss being
  measured. The test reports "UDP is blocked on this network" instead.
- **An India map with incorrect national boundaries.**

## Constraints

- **Map boundaries.** The map must use boundaries that match the official Survey of India depiction. It
  uses DataMeet's community-maintained state boundaries and draws nothing else: no third-party base tiles,
  so no tile provider can show different borders.
- **Budget: zero.** Everything runs on free tiers (see Hosting).
- **Privacy.** An IP address is used once, on the server, to look up the ISP and approximate location and
  to derive an anonymous tester ID, then discarded.
- **Bandwidth.** The busy-line test loads the line at full speed for 20 s, up to around 1 GB or more on fast
  fibre. The free VM includes 10 TB of outbound traffic a month, so the server counts busy-line bytes and
  paces them against a configurable monthly cap (default 8000 GB).
- **Geolocation is coarse.** Indian mobile carriers use carrier-grade NAT, so city is unreliable while state
  is usable. The map works at state level.

## Approaches considered

| Approach | Trade-off |
| --- | --- |
| **A. A downloadable desktop client that uploads results** | Richest data (per-hop traceroute), but Windows-only and needs an unsigned download, which most people won't run. |
| **B. Browser test only** (chosen) | 30 seconds on any device, nothing to install. No per-hop view, but ISP-level patterns still emerge in aggregate. |
| **C. Both, in stages** | More depth later, at the cost of maintaining a desktop tool. |

Callout is B: reach matters more than per-hop depth, because the comparison with other testers only works
if many people test.

## Architecture

```
 Browser (static React site on Cloudflare Pages)
   │  1. POST /api/test/start   (HTTPS: WebRTC offer)
   │  2. WebRTC DataChannels over UDP 50000  ─────────►  Go server (Mumbai VM)
   │       probe: unordered, no retransmits                 │  sends probes, times echoes
   │       control: ordered, reliable                       │
   │  3. busy-line load streams (HTTPS)                     ▼
   │  4. GET /api/tests/<id>, /api/map, /api/heatmap      Postgres (same VM)
```

One Go service on one VM in Mumbai does the WebRTC signalling, the probing, the load endpoints, the API and
the writes to Postgres. Caddy sits in front for HTTPS (Let's Encrypt) and serves the API over HTTP/1.1, so
each busy-line load stream is its own TCP connection rather than one multiplexed HTTP/2 connection with a
shared flow-control window. The probes never pass through Caddy.

## The browser test

- The browser opens two DataChannels. `probe` is unordered with zero retransmits, so it has UDP semantics:
  a lost probe is lost, as a game packet would be. `control` is ordered and reliable and carries phase
  changes, progress and the final test ID, so a lost packet can never lose someone's result link. Both work
  through home NAT and mobile carrier-grade NAT, because the browser connects out to the server's public
  IP; no STUN or TURN servers are needed.
- **The server sends the probes and the browser echoes them**, so the server measures round-trip time and
  loss itself. Each probe carries a random nonce, so a client can't answer one before receiving it. Editing
  the page's JavaScript can make a result worse, never better. (A client can still lie about its connection
  type; that is accepted.)
- 20 probes per second for 30 s (600 probes), each about 100 bytes, roughly game-packet sized. A probe not
  echoed within 1 s counts as lost.
- Per test: median round-trip time, p95, jitter (mean absolute difference of consecutive round-trip times),
  loss, and spikes (round-trip time more than the median plus 50 ms).
- The user picks the connection type before starting: Wi-Fi, cable or mobile data. It is required, because
  it is the biggest confounder: the map can filter on it, and the comparison uses it (see Verdicts).
- If the channels don't open within 10 s, the result is "UDP is blocked on this network", and nothing is
  stored.
- **Busy-line phase.** A checkbox, on by default for Wi-Fi and cable and off for mobile data because it uses
  data. After the idle phase the server announces `download` (10 s), then `upload` (10 s), and keeps
  probing. The browser saturates the line with 4 parallel HTTPS streams to load endpoints that accept only
  the current test's one-time token, only during the matching phase, and each request for at most 12 s.
  The server counts the bytes itself, so Mbps can't be faked either. The first second of each loaded phase
  is warm-up and excluded. Bloat is max(download median, upload median) minus the idle median, graded on the
  common bufferbloat scale: A+ under 5 ms, A under 30, B under 60, C under 200, D under 400, F 400 or more.
- At most 2 busy-line phases run at once, server-wide, so load traffic doesn't crowd out other testers'
  probes. A test that can't get a slot runs idle-only and says so.
- The map's loss and ping numbers come only from the idle phase, so load never pollutes them.
- The page draws a live graph of round-trip time during the test.
- A test only counts if it finishes. If the page is left or its tab is hidden (browsers throttle hidden
  tabs, which would look like packet loss), the browser closes the connection and the server stores
  nothing.

## Verdicts

The result page compares a test with its **peers**: other tests on the same ISP, in the same state, in the
same connection class, from the 24 hours before the test.

- **Connection class.** Mobile data is one class; Wi-Fi and cable together ("broadband") are the other.
  Mobile and fixed lines on the same ISP often share one network number (Jio's 4G and JioFiber, or Airtel's
  mobile and broadband), but behave too differently to compare.
- **Anchored to the test.** The window ends at the test's own time, so a shared result link shows the same
  comparison whenever it is opened.
- **Enough peers.** The comparison is used only with at least 5 peer tests from 3 different testers. A test
  whose ISP couldn't be identified has no peer group.

The first matching rule wins: loss at least 3× the peers' median points to the tester's own connection;
peers losing packets too points to the ISP; otherwise high loss is reported without blame, then a poor
lag-under-load grade (bufferbloat), then frequent spikes, then "clean". The local cause is named for the
connection type: Wi-Fi or home line for Wi-Fi, home line or router for cable, the phone's signal or
location for mobile data.

## Privacy and anti-abuse

- On test start the server looks up the request's IP in the offline MaxMind GeoLite2 ASN and City
  databases and keeps the ASN, the ISP name, the state and, if present, the city. It **never writes the IP
  anywhere**, including logs and error messages.
- **Tester ID**: an HMAC-SHA256 of the IP under a secret that lives only in memory and rotates at IST
  midnight. It is used for the map's distinct-tester threshold and the rate limit (10 tests an hour). Once
  the secret is gone, a stored ID can't be turned back into an IP or linked to the same person on another
  day.
- **IPv6**: when a client arrives over IPv6, the /64 prefix is hashed rather than the full address, so one
  phone with many addresses can't count as many testers. The documented deployment is IPv4-only, so in
  practice people behind one carrier-grade NAT address share a tester ID and a rate limit.
- **ISP names**: a small table maps the main Indian ISPs' AS organisation names to brand names (Jio,
  Airtel, BSNL, Vi, ACT, Hathway and others); other networks show their GeoLite2 organisation name.
- The static site is served by Cloudflare Pages, which, like any web host, sees the addresses of browsers
  that load it. Callout's own server stores and logs none.

## Fairness

- **Map threshold.** A state and ISP cell is coloured only with at least 5 tests from at least 3 distinct
  testers in the window; otherwise it is grey, "not enough data". Lag under load has its own threshold,
  counted over busy-line tests only. Aggregates are medians, not means.
- **An ISP is blamed only on evidence**: when enough other testers on the same ISP, in the same state and
  connection class, are losing packets too.
- **Monthly egress, paced.** Busy-line download bytes are counted per UTC month. A test may run the
  busy-line phase only while the month's count is below the cap × the fraction of the month gone, plus a
  burst of 5% of the cap, so a surge of popularity can't spend the month's budget in a day.
- **Capacity.** At most 50 tests run at once. Beyond that people see "busy, try again in a minute" rather
  than a degraded measurement.

## Pages

**Test page.** Connection type, the busy-line checkbox and a start button; during the test, the current
phase, a progress bar, a live graph of round-trip time and running figures.

**Result page (`/r/<id>`, shareable).** The verdict, loss, median ping, jitter and spikes, each banded in
colour and words; the peer comparison ("Others on Airtel broadband in Maharashtra…"); and, if the
busy-line phase ran, the lag-under-load grade with idle, download and upload ping and small Mbps text. If
the busy-line phase was skipped, it says why and offers to run again with it.

**Map page.** A metric toggle (packet loss, ping, lag under load) over a state choropleth drawn with
MapLibre GL from the state shapes only; filters for ISP, connection type and window (7 days by default,
or 24 hours). Choosing a state shows its ISPs with loss, ping, jitter and test counts, and an hour-of-day
by ISP heatmap in IST. While no state has enough tests, the map says what it takes for states to colour
in.

## Stack and hosting

- **Server:** Go with Pion WebRTC, one UDP port shared by all sessions, `net/http`, pgx and geoip2-golang.
- **Database:** Postgres. Plain tables; aggregates are computed by SQL (`percentile_cont` medians,
  `GROUPING SETS` for state totals, IST bucketing with `AT TIME ZONE 'Asia/Kolkata'`). All times are stored
  in UTC and shown in IST. Distinct testers over 7 days are summed per-day counts, because the tester ID
  changes daily; this slightly overcounts, which is accepted.
- **Web:** TypeScript, React, Vite and MapLibre GL, static on Cloudflare Pages.
- **Hosting, all free:**
  - an Oracle Cloud Always Free A1 (ARM) VM in Mumbai, the free option with a public IP, UDP and an
    Indian location, running Caddy, the Go server, Postgres and geoipupdate with Docker Compose. The A1
    shape matters: the smaller E2 shape is capped at about 50 Mbps, which would under-load fast lines and
    make the grade meaningless;
  - Cloudflare Pages for the site;
  - a DuckDNS name for the API, with a Let's Encrypt certificate through Caddy;
  - MaxMind GeoLite2, refreshed weekly;
  - GitHub Actions for CI.
- CORS on the API allows only the site's origin.

## Testing

- Go: unit tests for the statistics, the verdict rules, the thresholds and the store's aggregates (against
  a real Postgres), and end-to-end tests that run a real Pion client against the server over loopback,
  including one that drops every tenth echo and checks the measured loss.
- Web: component tests for the test, result and map pages on thin, empty and failing data.
