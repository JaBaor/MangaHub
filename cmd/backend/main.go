// Command backend owns REST/auth/UDP (Member A), with TCP and WS integration points for Member B.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"mangahub/internal/api"
	"mangahub/internal/cache"
	"mangahub/internal/config"
	"mangahub/internal/contracts"
	"mangahub/internal/udp"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("backend: %v", err)
	}
}
func run() error {
	createAdmin := flag.String("create-admin", "", "locally provision a configured admin username and exit")
	flag.Parse()
	if err := config.LoadDotEnv(".env"); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	auth, err := api.NewAuth(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	db, err := api.OpenDatabase(ctx, cfg.BackendDB)
	cancel()
	if err != nil {
		return err
	}
	defer db.Close()
	users, err := api.NewUsers(db, cfg)
	if err != nil {
		return err
	}
	if *createAdmin != "" {
		password := os.Getenv("MANGAHUB_ADMIN_PASSWORD")
		if password == "" {
			return errors.New("set MANGAHUB_ADMIN_PASSWORD temporarily before local provisioning")
		}
		if err := users.ProvisionAdmin(context.Background(), *createAdmin, password); err != nil {
			return err
		}
		log.Printf("backend: admin account %q created", *createAdmin)
		return nil
	}
	catalogClient, err := api.NewCatalogClient(cfg.CatalogAddr, cfg.GRPCTimeout)
	if err != nil {
		return err
	}
	defer catalogClient.Close()
	router := api.NewRouter(users, auth)
	details := cache.NewDetails(cache.NewRedis(cfg.RedisAddr, 200*time.Millisecond), cfg.CacheTTL)
	if details != nil {
		log.Printf("backend: optional Redis cache at %s (TTL %s)", cfg.RedisAddr, cfg.CacheTTL)
	}
	api.MountDiscovery(router, auth, catalogClient, details)
	// Member B replaces NopPublisher with the TCP hub at integration.
	api.MountLibrary(router, auth, api.NewLibraryRepository(db), catalogClient, contracts.NopPublisher{})
	notifications, err := udp.Listen(cfg.UDPAddr, func(token string) (int64, error) {
		identity, err := auth.Verify(token)
		return identity.UserID, err
	})
	if err != nil {
		return err
	}
	defer notifications.Close()
	log.Printf("backend: UDP listening on %s", notifications.Addr())
	api.MountRelease(router, auth, catalogClient, notifications, details)
	// TODO(Member B): start TCP hub and mount WebSocket /ws using auth.Verify.
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: router, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	stop, release := signal.NotifyContext(context.Background(), os.Interrupt)
	defer release()
	done := make(chan error, 1)
	go func() {
		log.Printf("backend: HTTP listening on %s (db=%s)", cfg.HTTPAddr, cfg.BackendDB)
		done <- srv.ListenAndServe()
	}()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-stop.Done():
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}
