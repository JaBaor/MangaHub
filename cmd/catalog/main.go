// Command catalog is the Manga Catalog gRPC service (its own process, its own
// SQLite database). Member A implements this.
package main

import (
	"log"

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
	// TODO(Member A): open cfg.CatalogDB, import cfg.SeedFile if the table is
	// empty, register CatalogService and serve gRPC on cfg.GRPCAddr.
	log.Printf("catalog: would listen on %s (db=%s) - not implemented yet", cfg.GRPCAddr, cfg.CatalogDB)
}
