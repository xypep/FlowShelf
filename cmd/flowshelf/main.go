// Command flowshelf runs the FlowShelf archive server.
//
// Usage:
//
//	flowshelf [-config file]        start the server
//	flowshelf healthcheck           exit 0 when a running server answers /healthz
//	flowshelf restore <file>        fill a new data directory from an instance export
//	flowshelf backup                make a backup now (the server may run)
//	flowshelf backups               list the kept backups
//	flowshelf restore-backup <name> put the database back to a backup (server stopped)
//	flowshelf -version              print the version
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/xypep/flowshelf/internal/backup"
	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/datadir"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/internal/version"
	"github.com/xypep/flowshelf/internal/web"
	"github.com/xypep/flowshelf/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run is the testable entry point; it returns the process exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("flowshelf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print version and exit")
	configPath := fs.String("config", "", "path to the TOML config file (default "+config.DefaultConfigPath+", optional)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "flowshelf %s\n", version.Version)
		return 0
	}
	cfg, err := config.Load(*configPath, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	switch fs.Arg(0) {
	case "", "serve":
		logger := slog.New(slog.NewTextHandler(stderr, nil))
		if err := serve(ctx, cfg, logger); err != nil {
			logger.Error("server stopped", "error", err)
			return 1
		}
		return 0
	case "restore":
		if fs.NArg() != 2 {
			fmt.Fprintln(stderr, "usage: flowshelf restore <instance export .zip>")
			return 2
		}
		if err := restore(ctx, cfg, fs.Arg(1), stdout); err != nil {
			fmt.Fprintln(stderr, "restore failed:", err)
			return 1
		}
		return 0
	case "backup":
		if err := makeBackup(ctx, cfg, stdout); err != nil {
			fmt.Fprintln(stderr, "backup failed:", err)
			return 1
		}
		return 0
	case "backups":
		if err := listBackups(cfg, stdout); err != nil {
			fmt.Fprintln(stderr, "list backups:", err)
			return 1
		}
		return 0
	case "restore-backup":
		if fs.NArg() != 2 {
			fmt.Fprintln(stderr, "usage: flowshelf restore-backup <name> (see flowshelf backups)")
			return 2
		}
		if err := restoreBackup(ctx, cfg, fs.Arg(1), stdout); err != nil {
			fmt.Fprintln(stderr, "restore failed:", err)
			return 1
		}
		return 0
	case "healthcheck":
		if err := healthcheck(ctx, cfg.ListenAddr); err != nil {
			fmt.Fprintln(stderr, "unhealthy:", err)
			return 1
		}
		fmt.Fprintln(stdout, "ok")
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q (use serve, backup, backups, restore-backup, restore or healthcheck)\n", fs.Arg(0))
		return 2
	}
}

// restore fills the data directory of a new instance from an instance
// export. The server must not run meanwhile; the data directory must not
// have accounts yet.
func restore(ctx context.Context, cfg config.Config, path string, stdout io.Writer) error {
	lock, err := datadir.Acquire(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	conn, err := openDatabase(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	m, err := transfer.NewInstance(conn, storage.New(cfg.DataDir, conn), migrations.FS).Restore(ctx, path)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "restored the export of %s: %d accounts, %d categories, %d entries, %d files\n",
		m.CreatedAt.Format("2006-01-02 15:04 MST"), m.Counts["accounts"], m.Counts["categories"], m.Counts["entries"], m.Counts["files"])
	return nil
}

// openDatabase opens the database of the data directory and brings its
// schema up to date.
func openDatabase(ctx context.Context, cfg config.Config) (*sql.DB, error) {
	conn, err := db.Open(filepath.Join(cfg.DataDir, db.FileName))
	if err != nil {
		return nil, err
	}
	if _, err := db.Migrate(ctx, conn, migrations.FS); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// backups opens the backups of the data directory.
func backups(cfg config.Config, conn *sql.DB) *backup.Service {
	files := storage.New(cfg.DataDir, conn)
	return backup.New(cfg.DataDir, conn, files, transfer.NewInstance(conn, files, migrations.FS), cfg.BackupKeep, cfg.BackupInterval)
}

// makeBackup makes a backup now. A running server does not stand in the
// way: the copy is consistent while it writes.
func makeBackup(ctx context.Context, cfg config.Config, stdout io.Writer) error {
	conn, err := openDatabase(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	b, err := backups(cfg, conn).Create(ctx, backup.Manual)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "backup %s made: %s\n", b.Name, describeBackup(b))
	return nil
}

// listBackups prints the kept backups, newest first.
func listBackups(cfg config.Config, stdout io.Writer) error {
	list, err := backup.New(cfg.DataDir, nil, nil, nil, cfg.BackupKeep, cfg.BackupInterval).List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "no backups in", filepath.Join(cfg.DataDir, backup.DirName))
		return nil
	}
	for _, b := range list {
		fmt.Fprintf(stdout, "%-18s  %-14s  %s\n", b.Name, b.Info.Reason, describeBackup(b))
	}
	return nil
}

// restoreBackup puts the database back to a backup. The server must be
// stopped: the lock on the data directory makes sure it is.
func restoreBackup(ctx context.Context, cfg config.Config, name string, stdout io.Writer) error {
	lock, err := datadir.Acquire(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	conn, err := openDatabase(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	before, restored, err := backups(cfg, conn).Restore(ctx, name)
	if before.Name != "" {
		fmt.Fprintf(stdout, "the state before the restore is backup %s\n", before.Name)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "restored backup %s: %s\nEveryone has to sign in again.\n", restored.Name, describeBackup(restored))
	return nil
}

func describeBackup(b backup.Backup) string {
	return fmt.Sprintf("made %s, %d accounts, %d categories, %d entries, %d files (%s), database %s",
		b.Info.CreatedAt.Format("2006-01-02 15:04 MST"), b.Info.Counts["accounts"], b.Info.Counts["categories"],
		b.Info.Counts["entries"], b.Info.Files, limits.FormatBytes(b.Info.FileBytes), limits.FormatBytes(b.DatabaseBytes))
}

// noMemoryLimit is the runtime's value for "no soft memory limit".
const noMemoryLimit = int64(math.MaxInt64)

// applyMemoryLimit sets the runtime's soft memory limit from the configuration
// unless GOMEMLIMIT is set: the runtime has read that one already at start,
// and an operator who sets it on purpose should win. It returns the limit now
// in effect (0 when there is none) and where it came from.
func applyMemoryLimit(configured int64, getenv func(string) string) (int64, string) {
	if getenv("GOMEMLIMIT") != "" {
		current := debug.SetMemoryLimit(-1)
		if current == noMemoryLimit {
			return 0, "GOMEMLIMIT"
		}
		return current, "GOMEMLIMIT"
	}
	if configured <= 0 {
		debug.SetMemoryLimit(noMemoryLimit)
		return 0, "off"
	}
	debug.SetMemoryLimit(configured)
	return configured, "memory_limit"
}

// serve starts the HTTP server and blocks until ctx is cancelled or the
// listener fails. In-flight requests get a grace period on shutdown.
func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := cfg.EnsureSecretKey(); err != nil {
		return err
	}
	// One server per data directory; a restore waits until it is stopped.
	lock, err := datadir.Acquire(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	limit, source := applyMemoryLimit(cfg.MemoryLimit, os.Getenv)
	logger.Info("memory limit", "bytes", limit, "source", source)
	conn, err := db.Open(filepath.Join(cfg.DataDir, db.FileName))
	if err != nil {
		return err
	}
	defer conn.Close()
	applied, err := db.Migrate(ctx, conn, migrations.FS)
	if err != nil {
		return err
	}
	if applied > 0 {
		logger.Info("database migrated", "applied", applied)
	}

	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	app := web.New(cfg, conn, logger)
	backgroundDone := make(chan struct{})
	go func() {
		defer close(backgroundDone)
		app.RunBackground(ctx)
	}()
	server := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No overall read/write timeout: uploads and downloads of large files
		// legitimately run for a long time.
	}
	logger.Info("flowshelf started",
		"version", version.Version,
		"listen", listener.Addr().String(),
		"access_mode", string(cfg.AccessMode),
		"registration", string(cfg.Registration),
		"data_dir", cfg.DataDir,
	)

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", err)
	}
	// Background work stops with ctx; give it the moment it needs to leave
	// things tidy before the database closes.
	select {
	case <-backgroundDone:
	case <-shutdownCtx.Done():
		logger.Warn("background work did not stop in time")
	}
	return nil
}

// healthcheck asks the locally running server for /healthz. It is used by the
// container HEALTHCHECK so the image needs no curl or wget.
func healthcheck(ctx context.Context, listenAddr string) error {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", listenAddr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
