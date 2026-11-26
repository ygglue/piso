package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/fingerprint"
	"piso/server/internal/network"
	"piso/server/internal/session"
	"piso/server/internal/subvendo"
	"piso/server/internal/web"
)

func main() {
	cfgPath := flag.String("config", "/etc/piso/config.yaml", "Path to YAML config file")
	devMode := flag.Bool("dev", false, "Run in local dev mode with mock network controller")
	listenOverride := flag.String("listen", "", "Override HTTP listen address")
	dbOverride := flag.String("db", "", "Override SQLite database path")
	hashPW := flag.String("hash-password", "", "Print bcrypt hash for password and exit")
	setAdminPW := flag.String("set-admin-password", "", "Set admin password in database and exit")
	flag.Parse()

	if *hashPW != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(*hashPW), bcrypt.DefaultCost)
		if err != nil {
			log.Fatalf("bcrypt error: %v", err)
		}
		fmt.Println(string(hash))
		return
	}

	if *devMode && *cfgPath == "/etc/piso/config.yaml" {
		*cfgPath = "./data/config.yaml"
	}

	cfg, err := config.Load(*cfgPath, *devMode)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if *listenOverride != "" {
		cfg.ListenAddr = *listenOverride
	}
	if *dbOverride != "" {
		cfg.DBPath = *dbOverride
	}

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	if *setAdminPW != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(*setAdminPW), bcrypt.DefaultCost)
		if err != nil {
			log.Fatalf("bcrypt error: %v", err)
		}
		if err := store.SetSetting("admin_password_hash", string(hash)); err != nil {
			log.Fatalf("save password: %v", err)
		}
		fmt.Println("Admin password updated.")
		return
	}

	var netCtrl network.Controller
	if *devMode {
		netCtrl = network.NewMockController()
		log.Printf("[dev] using MockController (no root/nftables required)")
	} else {
		netCtrl = network.NewLinuxController(cfg)
	}

	if err := netCtrl.Init(); err != nil {
		log.Fatalf("init network controller: %v", err)
	}

	matcher := fingerprint.NewMatcher(store, netCtrl, cfg)
	sessMgr := session.NewManager(store, netCtrl, cfg)
	if err := sessMgr.RestoreAuthorized(); err != nil {
		log.Printf("warning: restore authorized clients: %v", err)
	}

	hub := subvendo.NewHub(store, sessMgr, netCtrl, cfg)
	srv := web.NewServer(cfg, *cfgPath, store, netCtrl, matcher, sessMgr, hub, *devMode)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go sessMgr.RunTicker(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("pisod listening on %s (dev=%v, mode=%s)", cfg.ListenAddr, *devMode, cfg.Network.Mode)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down pisod...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
}
