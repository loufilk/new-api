// Command studio-storage is the Wanchuan Studio storage service: a small HTTP
// server that keeps each user's studio records and media blobs as files under
// one data directory. Only the new-api gateway talks to it.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/studio-storage/internal/httpapi"
	"github.com/QuantumNous/new-api/studio-storage/internal/store"
)

const minTokenLength = 32

type config struct {
	token          string
	dataDir        string
	addr           string
	maxRecordBytes int64
	maxBlobBytes   int64
	userQuotaBytes int64
}

// loadConfig reads the service settings; getenv is os.Getenv outside tests.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		token:          getenv("STUDIO_STORAGE_TOKEN"),
		dataDir:        getenv("STUDIO_STORAGE_DATA_DIR"),
		addr:           getenv("STUDIO_STORAGE_ADDR"),
		maxRecordBytes: 2 << 20,
		maxBlobBytes:   512 << 20,
		userQuotaBytes: 5 << 30,
	}
	if len(cfg.token) < minTokenLength {
		return config{}, fmt.Errorf("STUDIO_STORAGE_TOKEN must be at least %d characters", minTokenLength)
	}
	if cfg.dataDir == "" {
		cfg.dataDir = "/data"
	}
	if cfg.addr == "" {
		cfg.addr = ":8080"
	}
	limits := []struct {
		name  string
		value *int64
	}{
		{"STUDIO_STORAGE_MAX_RECORD_BYTES", &cfg.maxRecordBytes},
		{"STUDIO_STORAGE_MAX_BLOB_BYTES", &cfg.maxBlobBytes},
		{"STUDIO_STORAGE_USER_QUOTA_BYTES", &cfg.userQuotaBytes},
	}
	for _, limit := range limits {
		raw := getenv(limit.name)
		if raw == "" {
			continue
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			return config{}, fmt.Errorf("%s must be a positive number of bytes", limit.name)
		}
		*limit.value = value
	}
	return cfg, nil
}

func main() {
	// "studio-storage healthcheck" is the container HEALTHCHECK: the image has
	// no shell or HTTP client of its own.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := checkHealth(os.Getenv("STUDIO_STORAGE_ADDR")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}
	st, err := store.Open(store.Config{
		Dir:            cfg.dataDir,
		MaxBlobBytes:   cfg.maxBlobBytes,
		UserQuotaBytes: cfg.userQuotaBytes,
	})
	if err != nil {
		log.Fatalf("open data directory %s: %v", cfg.dataDir, err)
	}
	defer st.Close()

	// No read or write timeout: either would cut a large blob transfer.
	server := &http.Server{
		Addr:              cfg.addr,
		Handler:           httpapi.New(st, cfg.token, cfg.maxRecordBytes),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	log.Printf("studio-storage listening on %s, data in %s", cfg.addr, cfg.dataDir)

	select {
	case err := <-serveErr:
		log.Fatalf("serve: %v", err)
	case <-ctx.Done():
	}
	log.Print("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("shutdown: %v", err)
	}
}

func checkHealth(addr string) error {
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", resp.StatusCode)
	}
	return nil
}
