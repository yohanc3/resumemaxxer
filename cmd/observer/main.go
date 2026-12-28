package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/yohanc3/resumemaxxer/internal/config"
	"github.com/yohanc3/resumemaxxer/internal/metrics"
	"github.com/yohanc3/resumemaxxer/internal/observer"
	"github.com/yohanc3/resumemaxxer/internal/storage/db"
)

func main() {

	err := config.LoadConfig()
	if err != nil {
		slog.Error("Cannot load env variables. Exiting observer.", slog.String("error", err.Error()))
		return
	}

	// DB setup
	db, err := db.GetDB()
	if err != nil {
		slog.Error("error when getting db", slog.String("error", err.Error()))
		return
	}
	defer db.Close()

	const pollInterval = 30 * time.Second

	internships := observer.NewObserver(
		pollInterval,
		"https://raw.githubusercontent.com/SimplifyJobs/Summer2026-Internships/refs/heads/dev/.github/scripts/listings.json",
		"internship", db,
	)
	graduates := observer.NewObserver(
		pollInterval,
		"https://raw.githubusercontent.com/SimplifyJobs/New-Grad-Positions/refs/heads/dev/.github/scripts/listings.json",
		"new_grad", db,
	)

	// Initializing observer
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	metrics.StartMetricsServer(":9091",
		metrics.JobsDiscoveredTotal,
	)

	var feeds sync.WaitGroup
	feeds.Go(func() { internships.Watch(ctx) })
	feeds.Go(func() { graduates.Watch(ctx) })
	feeds.Wait()
}
