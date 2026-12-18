package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"

	"github.com/rahbut/docking/internal/api"
	"github.com/rahbut/docking/internal/config"
	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/scanner"
	"github.com/rahbut/docking/internal/stacks"
	"github.com/rahbut/docking/web"
)

// Version and BuildTime are set at build time via -ldflags.
var (
	Version   = "dev"
	BuildTime = "development"
)

func main() {
	cfg := config.Load()

	rootCmd := &cobra.Command{
		Use:   "docking",
		Short: "Docking — calm, self-hosted Docker & Compose workbench",
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cfg)
		},
	}

	flags := rootCmd.PersistentFlags()
	flags.IntVar(&cfg.Port, "port", cfg.Port, "HTTP listen port")
	flags.StringVar(&cfg.Hostname, "hostname", cfg.Hostname, "HTTP listen hostname")
	flags.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Data directory for SQLite database")
	flags.StringVar(&cfg.StacksDir, "stacks-dir", cfg.StacksDir, "Directory containing Compose stacks")
	flags.StringVar(&cfg.DockerHost, "docker-host", cfg.DockerHost, "Docker daemon socket/host URL")
	flags.StringVar(&cfg.SSLKey, "ssl-key", cfg.SSLKey, "Path to TLS private key")
	flags.StringVar(&cfg.SSLCert, "ssl-cert", cfg.SSLCert, "Path to TLS certificate")
	flags.BoolVar(&cfg.EnableConsole, "enable-console", cfg.EnableConsole, "Enable interactive console")
	flags.StringVar(&cfg.AgentToken, "agent-token", cfg.AgentToken, "Static bearer token for headless agent mode (disables interactive UI login)")

	rootCmd.AddCommand(&cobra.Command{
		Use:   "healthcheck",
		Short: "Check health of a running Docking instance",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHealthCheck(cfg)
		},
	})

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func initLogger(cfg *config.Config) {
	zerolog.TimeFieldFormat = time.RFC3339
	level, err := zerolog.ParseLevel(strings.ToLower(cfg.LogLevel))
	if err != nil {
		level = zerolog.InfoLevel
	}
	if cfg.IsDev {
		level = zerolog.DebugLevel
		log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05"})
	}
	zerolog.SetGlobalLevel(level)
}

func run(cfg *config.Config) error {
	initLogger(cfg)
	log.Info().
		Str("version", Version).
		Str("buildTime", BuildTime).
		Str("dataDir", cfg.DataDir).
		Str("stacksDir", cfg.StacksDir).
		Msg("Starting Docking")

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data directory %q: %w", cfg.DataDir, err)
	}
	if err := os.MkdirAll(cfg.StacksDir, 0o755); err != nil {
		log.Warn().Err(err).Str("stacksDir", cfg.StacksDir).Msg("could not create stacks directory (check permissions)")
	}
	if issue := stacks.CheckStacksDirMountParity(context.Background(), cfg.StacksDir); issue != nil {
		log.Warn().
			Str("containerPath", issue.ContainerPath).
			Str("hostPath", issue.HostPath).
			Bool("unmounted", issue.Unmounted).
			Msg(issue.Message)
	}

	dbPath := filepath.Join(cfg.DataDir, "docking.db")
	store, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("database init: %w", err)
	}
	defer store.Close()

	rootCtx, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()

	localProvider, err := docker.NewLocalProvider("local", cfg.StacksDir, cfg.DockerHost)
	if err != nil {
		return fmt.Errorf("docker provider init: %w", err)
	}
	defer localProvider.Close()

	localHub := docker.NewEventHub(rootCtx, localProvider)
	opsMgr := operations.NewManager()

	// Cron scheduler (local timezone)
	scheduler := cron.New(cron.WithLocation(time.Local))
	_, _ = scheduler.AddFunc("0 * * * *", func() {
		_ = store.PruneExpiredSessions(context.Background())
	})

	srv := &api.Server{
		Config:  cfg,
		Store:   store,
		Ops:     opsMgr,
		Scanner: scanner.NewRunner(cfg.DockerHost),
		Providers: map[string]docker.EnvironmentProvider{
			"local": localProvider,
		},
		Hubs: map[string]*docker.EventHub{
			"local": localHub,
		},
		StaticFS:  web.DistFS(),
		Version:   Version,
		BuildTime: BuildTime,
	}

	srv.Scheduler = api.NewUpdateScheduler(srv, scheduler)
	if cfg.AgentToken != "" {
		log.Info().Msg("Headless agent mode enabled (interactive UI login disabled; Primary drives update schedules)")
		_ = srv.Scheduler.ApplySchedule(false, "02:00")
	}
	scheduler.Start()
	defer scheduler.Stop()

	// Gentle startup update check if no cached digest data exists yet (non-agent mode).
	if cfg.AgentToken == "" {
		go func() {
			select {
			case <-rootCtx.Done():
				return
			case <-time.After(15 * time.Second):
			}
			if summary, err := store.GetAllStackUpdateSummary(rootCtx, "local"); err == nil && len(summary) == 0 {
				enabled, _ := srv.Scheduler.LoadConfig(rootCtx)
				if enabled {
					srv.Scheduler.RunCheckAll(rootCtx, "local")
				}
			}
		}()
	}

	addr := fmt.Sprintf("%s:%d", cfg.Hostname, cfg.Port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	if cfg.SSLKey != "" && cfg.SSLCert != "" {
		cert, err := tls.LoadX509KeyPair(cfg.SSLCert, cfg.SSLKey)
		if err != nil {
			return fmt.Errorf("load TLS cert: %w", err)
		}
		httpServer.TLSConfig = &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		}
	}

	proto := "http"
	if httpServer.TLSConfig != nil {
		proto = "https"
	}
	log.Info().Str("url", fmt.Sprintf("%s://%s", proto, addr)).Msg("Docking listening")

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	errCh := make(chan error, 1)
	go func() {
		if httpServer.TLSConfig != nil {
			errCh <- httpServer.ListenAndServeTLS(cfg.SSLCert, cfg.SSLKey)
		} else {
			errCh <- httpServer.ListenAndServe()
		}
	}()

	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
	case <-quit:
		log.Info().Msg("Shutting down Docking...")
		cancelRoot()
		shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}
	return nil
}

func runHealthCheck(cfg *config.Config) error {
	hostname := os.Getenv("DOCKING_HOST")
	if hostname == "" {
		hostname = "127.0.0.1"
	}
	scheme := "http"
	if cfg.SSLKey != "" && cfg.SSLCert != "" {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s:%d/api/v1/health", scheme, hostname, cfg.Port)
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("healthcheck failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("healthcheck returned status %d", resp.StatusCode)
	}
	return nil
}
