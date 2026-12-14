// Command callout runs the Callout server: WebRTC probing, the HTTP API and
// storage. Configuration comes from CALLOUT_* environment variables.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/arjun-nair1090/callout/server/internal/api"
	"github.com/arjun-nair1090/callout/server/internal/geo"
	"github.com/arjun-nair1090/callout/server/internal/load"
	"github.com/arjun-nair1090/callout/server/internal/privacy"
	"github.com/arjun-nair1090/callout/server/internal/rtc"
	"github.com/arjun-nair1090/callout/server/internal/store"
)

const (
	devDatabaseURL = "postgres://callout:callout@localhost:5434/callout?sslmode=disable"
	devOrigin      = "http://localhost:5173"
	testsPerHour   = 10
)

func main() {
	if err := run(); err != nil {
		slog.Error("callout: exiting", "err", err)
		os.Exit(1)
	}
}

type config struct {
	dev             bool
	addr            string
	databaseURL     string
	publicIP        string
	udpPort         int
	geoIPDir        string
	trustProxy      bool
	allowedOrigin   string
	maxSessions     int
	maxLoadSessions int
	egressCapGB     int
}

func loadConfig() (config, error) {
	c := config{
		dev:         os.Getenv("CALLOUT_DEV") == "1",
		addr:        envOr("CALLOUT_ADDR", ":8080"),
		databaseURL: os.Getenv("CALLOUT_DATABASE_URL"),
		publicIP:    os.Getenv("CALLOUT_PUBLIC_IP"),
		geoIPDir:    envOr("CALLOUT_GEOIP_DIR", "/usr/share/GeoIP"),
		// CALLOUT_TRUST_PROXY takes the client IP from the first
		// X-Forwarded-For value. Enable it only behind a proxy that
		// overwrites X-Forwarded-For with the real client address (Caddy's
		// reverse_proxy does by default) so clients can't spoof it. Test
		// starts without a usable X-Forwarded-For are then rejected.
		trustProxy:    os.Getenv("CALLOUT_TRUST_PROXY") == "1" || os.Getenv("CALLOUT_TRUST_PROXY") == "true",
		allowedOrigin: os.Getenv("CALLOUT_ALLOWED_ORIGIN"),
	}
	var err error
	if c.udpPort, err = envInt("CALLOUT_UDP_PORT", 50000); err != nil {
		return c, err
	}
	if c.maxSessions, err = envInt("CALLOUT_MAX_SESSIONS", 50); err != nil {
		return c, err
	}
	if c.maxLoadSessions, err = envInt("CALLOUT_MAX_LOAD_SESSIONS", 2); err != nil {
		return c, err
	}
	if c.egressCapGB, err = envInt("CALLOUT_EGRESS_CAP_GB", 8000); err != nil {
		return c, err
	}
	if c.udpPort < 1 || c.udpPort > 65535 {
		return c, errors.New("CALLOUT_UDP_PORT must be between 1 and 65535")
	}
	if c.maxSessions < 1 {
		return c, errors.New("CALLOUT_MAX_SESSIONS must be at least 1")
	}
	if c.databaseURL == "" {
		if !c.dev {
			return c, errors.New("CALLOUT_DATABASE_URL is required")
		}
		c.databaseURL = devDatabaseURL
	}
	if c.allowedOrigin == "" {
		if !c.dev {
			return c, errors.New("CALLOUT_ALLOWED_ORIGIN is required")
		}
		c.allowedOrigin = devOrigin
	}
	return c, nil
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.databaseURL)
	if err != nil {
		return err
	}
	defer st.Close()

	var lookup geo.Lookup
	if cfg.dev {
		lookup = geo.Fixed{Country: "IN", State: "Maharashtra", City: "Pune", ISP: "Airtel", ASN: 24560}
	} else {
		mm, err := geo.OpenMaxMind(
			filepath.Join(cfg.geoIPDir, "GeoLite2-ASN.mmdb"),
			filepath.Join(cfg.geoIPDir, "GeoLite2-City.mmdb"))
		if err != nil {
			return fmt.Errorf("open GeoIP databases: %w", err)
		}
		defer mm.Close()
		lookup = mm
	}

	rtcSrv, err := rtc.NewServer(rtc.Config{PublicIP: cfg.publicIP, UDPPort: cfg.udpPort, MaxSessions: cfg.maxSessions})
	if err != nil {
		return fmt.Errorf("start WebRTC: %w", err)
	}
	defer rtcSrv.Close() // after the HTTP server: ends live sessions while the store is still open

	handler := api.New(api.Deps{
		RTC:            rtcSrv,
		Store:          st,
		Geo:            lookup,
		Hasher:         privacy.NewHasher(time.Now),
		Limiter:        privacy.NewLimiter(testsPerHour, time.Hour, time.Now),
		Loads:          load.NewRegistry(),
		Slots:          load.NewSlots(cfg.maxLoadSessions),
		EgressCapBytes: int64(cfg.egressCapGB) * 1_000_000_000,
		LoadDisabled:   cfg.maxLoadSessions == 0,
		TrustProxy:     cfg.trustProxy,
		AllowedOrigin:  cfg.allowedOrigin,
		Now:            time.Now,
	})

	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second, // load uploads set their own 12 s deadline
		WriteTimeout:      30 * time.Second, // covers ICE gathering and 12 s load streams
		IdleTimeout:       2 * time.Minute,
		// net/http's own error log includes client addresses.
		ErrorLog: log.New(io.Discard, "", 0),
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("callout: listening", "addr", cfg.addr, "udpPort", cfg.udpPort, "dev", cfg.dev,
		"maxSessions", cfg.maxSessions, "maxLoadSessions", cfg.maxLoadSessions)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("callout: shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	return n, nil
}
