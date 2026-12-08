package main

import (
	"context"
	"flag"
	"log"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"pulse/internal/config"
	"pulse/internal/database"
)

func main() {
	configPath := flag.String("config", "server.dev.yml", "path to the YAML config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()

	pool, err := database.NewPostgresPool(ctx, cfg.Database.DSN())
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	app := fiber.New()

	if err := app.Listen(":" + strconv.Itoa(cfg.Server.Port)); err != nil {
		log.Fatal(err)
	}
}
