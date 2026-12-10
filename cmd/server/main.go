package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"translator-server/internal/api"
	"translator-server/internal/config"
	"translator-server/internal/secure"
	"translator-server/internal/store"
)

var Version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	migrateThumbnails := flag.Bool("migrate-thumbnails", false, "generate thumbnails for all existing covers and exit")
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	if *showVersion {
		fmt.Println(Version)
		os.Exit(0)
	}

	// Check mode runs before anything else: it must not touch PocketBase, the
	// store or the on-disk data dir, so a parser can be debugged on a live
	// install without any side effects.
	if cfg.CheckParser != "" {
		os.Exit(api.RunParserCheck(cfg))
	}

	encryptor, err := secure.NewEncryptorFromConfig(cfg.AppEncryptionKey, cfg.AppEncryptionPath)
	if err != nil {
		slog.Error("failed to create encryptor", "error", err)
		os.Exit(1)
	}

	app := pocketbase.NewWithConfig(pocketbase.Config{
		DefaultDataDir: cfg.DataDir,
		DefaultDev:     cfg.StaticDir != "",
	})
	if err := app.Bootstrap(); err != nil {
		slog.Error("failed to bootstrap pocketbase", "error", err)
		os.Exit(1)
	}

	st := store.New(app, encryptor)
	if err := st.EnsureSchema(); err != nil {
		slog.Error("failed to ensure schema", "error", err)
		os.Exit(1)
	}

	// Defense in depth for internet exposure: PB's own superuser whitelist
	// middleware only restricts superuser-authenticated requests when the
	// list is non-empty, so default it to loopback. The /_/ dashboard path is
	// answered 404 by the router middleware regardless.
	if len(app.Settings().SuperuserIPs) == 0 {
		app.Settings().SuperuserIPs = []string{"127.0.0.1", "::1"}
		slog.Info("restricted superuser API access to loopback")
	}

	if cfg.PromoteAdmin != "" {
		slog.Info("promoting user to admin")
		user, err := st.PromoteUserByEmail(cfg.PromoteAdmin)
		if err != nil {
			slog.Error("promote-admin failed", "error", err)
			os.Exit(1)
		}
		slog.Info("user promoted to admin, exiting", "userId", user.ID, "email", user.Email)
		os.Exit(0)
	}

	if *migrateThumbnails {
		slog.Info("running thumbnail migration")
		if err := st.RunThumbnailMigration(); err != nil {
			slog.Error("thumbnail migration failed", "error", err)
			os.Exit(1)
		}
		slog.Info("thumbnail migration finished, exiting")
		os.Exit(0)
	}

	if cfg.MigrateChapterStats {
		slog.Info("running chapter stats migration")
		if err := st.RunChapterStatsMigration(); err != nil {
			slog.Error("chapter stats migration failed", "error", err)
			os.Exit(1)
		}
		slog.Info("chapter stats migration finished, exiting")
		os.Exit(0)
	}

	if cfg.MigrateChapterPositions {
		slog.Info("running chapter positions migration")
		if err := st.RunChapterPositionsMigration(); err != nil {
			slog.Error("chapter positions migration failed", "error", err)
			os.Exit(1)
		}
		slog.Info("chapter positions migration finished, exiting")
		os.Exit(0)
	}

	// The parser dir is user-editable content, so it is created if missing and
	// left empty rather than seeded: a site is parsed only once a script for it
	// is dropped in.
	if err := os.MkdirAll(cfg.ParsersDir, 0o755); err != nil {
		slog.Error("failed to create parsers dir", "path", cfg.ParsersDir, "error", err)
		os.Exit(1)
	}

	// A fresh install's first (admin) registration must present a setup token,
	// so an internet-exposed, not-yet-initialized instance cannot be claimed
	// by the first visitor to find it. Resolution: -bootstrap-secret /
	// BOOTSTRAP_SECRET > <data-dir>/setup.key > generate and persist. The
	// handler removes the file once the bootstrap registration completes.
	userCount, err := st.CountUsers()
	if err != nil {
		slog.Error("failed to count users", "error", err)
		os.Exit(1)
	}
	if userCount == 0 {
		setupKeyPath := filepath.Join(cfg.DataDir, "setup.key")
		if cfg.BootstrapSecret == "" {
			if data, readErr := os.ReadFile(setupKeyPath); readErr == nil {
				cfg.BootstrapSecret = strings.TrimSpace(string(data))
			}
		}
		if cfg.BootstrapSecret == "" {
			secret := make([]byte, 32)
			if _, readErr := rand.Read(secret); readErr != nil {
				slog.Error("failed to generate setup token", "error", readErr)
				os.Exit(1)
			}
			cfg.BootstrapSecret = hex.EncodeToString(secret)
			if writeErr := os.WriteFile(setupKeyPath, []byte(cfg.BootstrapSecret), 0o600); writeErr != nil {
				slog.Error("failed to persist setup token", "path", setupKeyPath, "error", writeErr)
				os.Exit(1)
			}
			slog.Info("generated setup token for the first registration; it is also persisted to the setup key file", "token", cfg.BootstrapSecret, "path", setupKeyPath)
		} else {
			slog.Info("fresh install: the first registration must present the setup token")
		}
	}

	server := api.New(st, cfg)
	server.Version = Version
	handler := api.Router(server)

	slog.Info("translator-server listening", "addr", cfg.Addr, "dataDir", cfg.DataDir, "parsersDir", cfg.ParsersDir)
	// ReadHeaderTimeout neutralizes slowloris (headers must arrive complete
	// within 20s) and IdleTimeout reclaims keep-alive sockets. ReadTimeout and
	// WriteTimeout stay unlimited on purpose: they would kill large epub
	// uploads on slow links, long synchronous scrapes (import-from-url,
	// batch-check) and the streamed admin backup. The configurable AI
	// timeout does not apply here — it lives in the async job worker, not in
	// an HTTP request.
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 20 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	if err := httpServer.ListenAndServe(); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}
