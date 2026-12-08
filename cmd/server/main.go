package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"pulse/internal/config"
	"pulse/internal/database"
	"pulse/internal/device"
	"pulse/internal/httpx"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	configPath := flag.String("config", "server.dev.yml", "path to the YAML config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPostgresPool(ctx, cfg.Database.DSN())
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	deviceRepo := device.NewRepository(pool)
	txManager := database.NewTxManager(pool)
	deviceService := device.NewService(deviceRepo, txManager, cfg.Device.MaxPerOrg)

	worker := device.NewDeviceWorker(deviceRepo, cfg.Device.OfflineAfter, cfg.Device.CheckInterval)
	var wg sync.WaitGroup
	wg.Go(func() { worker.Run(ctx) })

	app := fiber.New(fiber.Config{ErrorHandler: httpx.ErrorHandler})
	app.Use(httpx.RequestLogger())
	app.Use(recover.New(recover.Config{PanicHandler: httpx.PanicHandler}))
	device.NewHandler(deviceService).Register(app)

	if err := app.Listen(":"+strconv.Itoa(cfg.Server.Port), fiber.ListenConfig{
		GracefulContext: ctx,
	}); err != nil {
		slog.Error("server stopped", "error", err)
	}

	stop()
	wg.Wait()
	slog.Info("shutdown complete")
}
