package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"piso/server/internal/updater"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "keygen":
		fs := flag.NewFlagSet("keygen", flag.ExitOnError)
		privPath := fs.String("priv", "update-priv.key", "Output path for Ed25519 private key")
		pubPath := fs.String("pub", "update-pub.key", "Output path for Ed25519 public key")
		_ = fs.Parse(os.Args[2:])

		privHex, pubHex, err := updater.GenerateKeyPair()
		if err != nil {
			log.Fatalf("keygen: %v", err)
		}
		_ = os.MkdirAll(filepath.Dir(*privPath), 0755)
		_ = os.MkdirAll(filepath.Dir(*pubPath), 0755)
		if err := os.WriteFile(*privPath, []byte(privHex+"\n"), 0600); err != nil {
			log.Fatalf("write priv key: %v", err)
		}
		if err := os.WriteFile(*pubPath, []byte(pubHex+"\n"), 0644); err != nil {
			log.Fatalf("write pub key: %v", err)
		}
		fmt.Printf("Generated Ed25519 keypair:\n  Private: %s\n  Public : %s\n", *privPath, *pubPath)

	case "pack":
		fs := flag.NewFlagSet("pack", flag.ExitOnError)
		binPath := fs.String("binary", "", "Path to compiled pisod binary")
		keyPath := fs.String("key", "", "Path to Ed25519 private key hex file")
		ver := fs.String("version", "", "Release version (e.g. 1.1.0)")
		arch := fs.String("arch", "linux/amd64", "Target GOOS/GOARCH")
		notes := fs.String("notes", "", "Release notes")
		outPath := fs.String("out", "", "Output .tar.gz path")
		_ = fs.Parse(os.Args[2:])

		if *binPath == "" || *keyPath == "" || *ver == "" || *outPath == "" {
			fs.Usage()
			os.Exit(1)
		}
		privRaw, err := os.ReadFile(*keyPath)
		if err != nil {
			log.Fatalf("read key: %v", err)
		}
		manifest, err := updater.PackUpdate(*binPath, strings.TrimSpace(string(privRaw)), *ver, *arch, *notes, *outPath)
		if err != nil {
			log.Fatalf("pack failed: %v", err)
		}
		fmt.Printf("Packed signed update %s:\n  Version: %s\n  Arch   : %s\n  SHA256 : %s\n", *outPath, manifest.Version, manifest.Arch, manifest.BinarySHA256)

	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: pisopkg <keygen|pack> [flags]")
}
