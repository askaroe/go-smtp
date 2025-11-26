package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/askaroe/go-smtp/config"
	"github.com/askaroe/go-smtp/internal/handlers"
	"github.com/askaroe/go-smtp/internal/router"
	"github.com/askaroe/go-smtp/internal/sender"
	"github.com/askaroe/go-smtp/internal/server"
	"github.com/askaroe/go-smtp/pkg/utils"
)

func main() {
	logger := utils.NewLogger("go-smtp")
	cfg, err := config.GetConfig()
	ctx, cancel := context.WithCancel(context.Background())
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)

	defer cancel()
	defer stop()

	if err != nil {
		logger.Fatalf("failed to get config: %v", err)
	}

	smtpSender, err := sender.NewSMTPSender(cfg)
	if err != nil {
		logger.Fatalf("failed to create SMTP sender: %v", err)
	}

	handler := handlers.NewHandler(smtpSender, logger)

	r := router.NewRouter(handler)

	srv := server.New(cfg, r, logger)
	srv.Start()
	srv.HandleShutdown()
}
