// Command backend owns REST/auth and the TCP, UDP, and WebSocket realtime services.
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
	"mangahub/internal/tcphub"
	"mangahub/internal/udp"
	"mangahub/internal/wshub"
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
	auth.SetUsers(users)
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
	stop, release := signal.NotifyContext(context.Background(), os.Interrupt)
	defer release()
	tcpHub := tcphub.NewHub(auth)
	tcpDone := make(chan error, 1)
	go func() { tcpDone <- tcpHub.Serve(stop, cfg.TCPAddr) }()
	chatHub := wshub.NewHub(auth)
	chatHub.SetChatStore(api.NewChatRepository(db))
	go chatHub.Run(stop)
	router.GET("/ws", chatHub.ServeWS)
	api.MountLibrary(router, auth, api.NewLibraryRepository(db), catalogClient, tcpHub)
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
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: router, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	done := make(chan error, 1)
	go func() {
		log.Printf("backend: HTTP listening on %s (db=%s)", cfg.HTTPAddr, cfg.BackendDB)
		done <- srv.ListenAndServe()
	}()
	select {
	case err := <-tcpDone:
		if err != nil {
			return err
		}
		return nil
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
