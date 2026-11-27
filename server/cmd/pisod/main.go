package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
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
	"piso/server/internal/updater"
	"piso/server/internal/version"
	"piso/server/internal/web"
)

func main() {
	cfgPath := flag.String("config", "/etc/piso/config.yaml", "Path to YAML config file")
	devMode := flag.Bool("dev", false, "Run in local dev mode with mock network controller")
	listenOverride := flag.String("listen", "", "Override HTTP listen address")
	dbOverride := flag.String("db", "", "Override SQLite database path")
	hashPW := flag.String("hash-password", "", "Print bcrypt hash for password and exit")
	setAdminPW := flag.String("set-admin-password", "", "Set admin password in database and exit")
	showVersion := flag.Bool("version", false, "Print version and exit")
	selfTest := flag.Bool("self-test", false, "Run pre-flight self-test and exit")
	rollbackFlag := flag.Bool("rollback", false, "Rollback pending update using marker and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Version)
		return
	}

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

	if *rollbackFlag {
		if err := updater.RollbackFromMarker(cfg.Update.PendingMarkerPath); err != nil {
			log.Fatalf("rollback failed: %v", err)
		}
		fmt.Println("Rollback completed.")
		return
	}

	if *selfTest {
		if _, err := network.BuildNFTRuleset(cfg); err != nil {
			log.Fatalf("self-test nft ruleset failed: %v", err)
		}
		if err := web.HasEmbeddedAssets(); err != nil {
			log.Fatalf("self-test embedded assets failed: %v", err)
		}
		testDBPath := cfg.DBPath
		if testDBPath == "" {
			testDBPath = ":memory:"
		}
		stStore, err := db.Open(testDBPath)
		if err != nil {
			log.Fatalf("self-test db open failed: %v", err)
		}
		_, err = stStore.GetSetting("admin_username")
		_ = stStore.Close()
		if err != nil {
			log.Fatalf("self-test settings query failed: %v", err)
		}
		fmt.Printf("SELF_TEST_OK %s\n", version.Version)
		return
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hub := subvendo.NewHub(store, sessMgr, netCtrl, cfg)
	updMgr := updater.NewManager(cfg, *devMode)
	srv := web.NewServer(cfg, *cfgPath, store, netCtrl, matcher, sessMgr, hub, updMgr, *devMode, stop)

	go sessMgr.RunTicker(ctx)

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.ListenAddr, err)
	}

	// Only clear pending update marker once DB, network controller, and TCP listener all succeed.
	updater.ClearPendingMarker(cfg.Update.PendingMarkerPath)

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("pisod v%s listening on %s (dev=%v, mode=%s)", version.Version, cfg.ListenAddr, *devMode, cfg.Network.Mode)
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down pisod...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
}
