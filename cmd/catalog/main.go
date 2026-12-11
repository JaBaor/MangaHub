// Command catalog owns the catalog SQLite database.
package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"mangahub/internal/catalog"
	"mangahub/internal/catalogpb"
	"mangahub/internal/config"
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		log.Fatalf("catalog: reading .env: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("catalog: config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := catalog.OpenDatabase(ctx, cfg.CatalogDB)
	if err != nil {
		log.Fatalf("catalog: open database: %v", err)
	}
	defer db.Close()
	inserted, err := catalog.SeedIfEmpty(ctx, db, cfg.SeedFile)
	if err != nil {
		log.Fatalf("catalog: seed database: %v", err)
	}
	count, err := catalog.Count(ctx, db)
	if err != nil {
		log.Fatalf("catalog: count records: %v", err)
	}
	log.Printf("catalog: database=%s inserted=%d total=%d", cfg.CatalogDB, inserted, count)
	cancel() // The startup timeout does not govern the running server.
	listener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		log.Fatalf("catalog: listen: %v", err)
	}
	defer listener.Close()
	server := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(server, catalog.NewService(catalog.NewRepository(db)))
	stop, stopCancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopCancel()
	go func() {
		<-stop.Done()
		server.Stop()
	}()
	log.Printf("catalog: gRPC listening on %s", cfg.GRPCAddr)
	if err := server.Serve(listener); err != nil {
		log.Printf("catalog: serve: %v", err)
		os.Exit(1)
	}
}
