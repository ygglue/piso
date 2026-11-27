package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"piso/server/internal/config"
	"piso/server/internal/db"
)

func buildStubBinary(t *testing.T, dir, name string, passSelfTest bool) string {
	t.Helper()
	srcDir := filepath.Join(dir, name+"-src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	code := `package main
import (
	"fmt"
	"os"
)
func main() {
	for _, a := range os.Args[1:] {
		if a == "--self-test" {
			`
	if passSelfTest {
		code += `fmt.Println("SELF_TEST_OK 2.0.0")
			os.Exit(0)`
	} else {
		code += `fmt.Fprintln(os.Stderr, "simulated failure")
			os.Exit(2)`
	}
	code += `
		}
	}
	fmt.Println("stub")
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(code), 0644); err != nil {
		t.Fatal(err)
	}
	outBin := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", outBin, filepath.Join(srcDir, "main.go"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build stub binary %s: %v (%s)", name, err, string(out))
	}
	return outBin
}

func setupUpdaterTest(t *testing.T) (*Manager, *db.Store, string, string, string) {
	t.Helper()
	tmp := t.TempDir()

	privHex, pubHex, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig(true)
	cfg.DBPath = filepath.Join(tmp, "piso.db")
	cfg.PortalOverrideDir = filepath.Join(tmp, "portal")
	cfg.Update.PublicKeyPath = filepath.Join(tmp, "update-pub.key")
	cfg.Update.BinaryPath = filepath.Join(tmp, "pisod")
	cfg.Update.BackupDir = filepath.Join(tmp, "backups")
	cfg.Update.StagingDir = filepath.Join(tmp, "staging")
	cfg.Update.PendingMarkerPath = filepath.Join(tmp, "update-pending.json")

	_ = os.WriteFile(cfg.Update.PublicKeyPath, []byte(pubHex), 0644)
	_ = os.MkdirAll(cfg.PortalOverrideDir, 0755)
	_ = os.WriteFile(filepath.Join(cfg.PortalOverrideDir, "custom.css"), []byte("body{color:red}"), 0644)

	cfgPath := filepath.Join(tmp, "config.yaml")
	_ = config.Save(cfgPath, cfg)

	// Write original binary bytes to target path
	_ = os.WriteFile(cfg.Update.BinaryPath, []byte("ORIGINAL_PISOD_V1"), 0755)

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	// Seed sample user, voucher, and transaction
	u := &db.User{DisplayName: "Ate Joy", DeviceToken: "tok-joy"}
	_ = store.CreateUser(u)
	_, _ = store.CreateVouchers(1, 3600, 0, 0, "JOY-")
	_ = store.RecordTransaction(&db.Transaction{UserID: u.ID, Type: "coin", AmountPHP: 5, SecondsDelta: 3600, Note: "test"})

	return NewManager(cfg, false), store, cfgPath, privHex, tmp
}

func TestBackupStageVerifyApplyAndRollback(t *testing.T) {
	mgr, store, cfgPath, privHex, tmp := setupUpdaterTest(t)

	goodStub := buildStubBinary(t, tmp, "good-pisod", true)
	badStub := buildStubBinary(t, tmp, "bad-pisod", false)

	// 1. Backup creation & inspection
	bak, err := mgr.CreateBackup(store, cfgPath)
	if err != nil {
		t.Fatalf("CreateBackup failed: %v", err)
	}
	if bak.Downloaded {
		t.Fatalf("backup must not start marked as downloaded")
	}

	// Verify backup tar.gz contains piso.db, config.yaml, portal/custom.css
	bakBytes, err := os.ReadFile(bak.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(bakBytes))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		seen[hdr.Name] = true
	}
	_ = gz.Close()
	for _, want := range []string{"piso.db", "config.yaml", "portal/custom.css", "backup-meta.json"} {
		if !seen[want] {
			t.Fatalf("backup missing %s (got %v)", want, seen)
		}
	}

	// 2. Pack valid update & stage/verify
	pkgPath := filepath.Join(tmp, "update-v2.tar.gz")
	if _, err := PackUpdate(goodStub, privHex, "2.0.0", CurrentArch(), "test release", pkgPath); err != nil {
		t.Fatal(err)
	}
	pkgFile, _ := os.Open(pkgPath)
	staged, err := mgr.StageAndVerify(pkgFile, cfgPath, store)
	_ = pkgFile.Close()
	if err != nil {
		t.Fatalf("StageAndVerify valid package failed: %v", err)
	}
	if !staged.Checks.SignatureOK || !staged.Checks.ArchOK || !staged.Checks.SHA256OK || !staged.Checks.SelfTestOK {
		t.Fatalf("expected all checks true: %+v", staged.Checks)
	}

	// 3. Apply MUST fail before backup is downloaded
	if _, err := mgr.ApplyStagedUpdate(staged.StageID, bak.BackupID); err == nil {
		t.Fatalf("expected ApplyStagedUpdate to fail when backup has not been downloaded")
	}
	curBin, _ := os.ReadFile(mgr.cfg.Update.BinaryPath)
	if string(curBin) != "ORIGINAL_PISOD_V1" {
		t.Fatalf("original binary modified before backup download!")
	}

	// 4. Mark backup downloaded, then Apply succeeds atomically
	if _, err := mgr.MarkBackupDownloaded(bak.BackupID); err != nil {
		t.Fatal(err)
	}
	res, err := mgr.ApplyStagedUpdate(staged.StageID, bak.BackupID)
	if err != nil || !res.OK || res.ToVersion != "2.0.0" {
		t.Fatalf("ApplyStagedUpdate failed: res=%+v err=%v", res, err)
	}
	newBin, _ := os.ReadFile(mgr.cfg.Update.BinaryPath)
	goodBytes, _ := os.ReadFile(goodStub)
	if !bytes.Equal(newBin, goodBytes) {
		t.Fatalf("target binary was not replaced with staged binary")
	}

	// 5. Rollback restores ORIGINAL_PISOD_V1
	if err := RollbackFromMarker(mgr.cfg.Update.PendingMarkerPath); err != nil {
		t.Fatalf("RollbackFromMarker failed: %v", err)
	}
	rolledBack, _ := os.ReadFile(mgr.cfg.Update.BinaryPath)
	if string(rolledBack) != "ORIGINAL_PISOD_V1" {
		t.Fatalf("rollback did not restore original binary, got %q", string(rolledBack))
	}

	// 6. Reject wrong signing key
	otherPriv, _, _ := GenerateKeyPair()
	wrongKeyPkg := filepath.Join(tmp, "wrong-key.tar.gz")
	_, _ = PackUpdate(goodStub, otherPriv, "2.0.0", CurrentArch(), "", wrongKeyPkg)
	f1, _ := os.Open(wrongKeyPkg)
	_, err = mgr.StageAndVerify(f1, cfgPath, store)
	_ = f1.Close()
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("expected signature rejection, got %v", err)
	}

	// 7. Reject wrong architecture
	wrongArchPkg := filepath.Join(tmp, "wrong-arch.tar.gz")
	_, _ = PackUpdate(goodStub, privHex, "2.0.0", "plan9/mips", "", wrongArchPkg)
	f2, _ := os.Open(wrongArchPkg)
	_, err = mgr.StageAndVerify(f2, cfgPath, store)
	_ = f2.Close()
	if err == nil || !strings.Contains(err.Error(), "architecture") {
		t.Fatalf("expected arch rejection, got %v", err)
	}

	// 8. Reject failing self-test binary
	failSelfPkg := filepath.Join(tmp, "fail-self.tar.gz")
	_, _ = PackUpdate(badStub, privHex, "2.0.0", CurrentArch(), "", failSelfPkg)
	f3, _ := os.Open(failSelfPkg)
	_, err = mgr.StageAndVerify(f3, cfgPath, store)
	_ = f3.Close()
	if err == nil || !strings.Contains(err.Error(), "self-test") {
		t.Fatalf("expected self-test rejection, got %v", err)
	}

	// 9. Reject path traversal tarball
	var travBuf bytes.Buffer
	gzw := gzip.NewWriter(&travBuf)
	tw := tar.NewWriter(gzw)
	_ = tw.WriteHeader(&tar.Header{Name: "../../evil", Mode: 0644, Size: 4})
	_, _ = tw.Write([]byte("evil"))
	_ = tw.Close()
	_ = gzw.Close()
	if _, err := mgr.StageAndVerify(&travBuf, cfgPath, store); err == nil || !strings.Contains(err.Error(), "unsafe archive path") {
		t.Fatalf("expected path traversal rejection, got %v", err)
	}

	// 10. Reject tampered binary (modify 1 byte inside good archive)
	tamperedPath := filepath.Join(tmp, "tampered.tar.gz")
	origRaw, _ := os.ReadFile(pkgPath)
	gzr, _ := gzip.NewReader(bytes.NewReader(origRaw))
	tr2 := tar.NewReader(gzr)
	var outTamper bytes.Buffer
	gzw2 := gzip.NewWriter(&outTamper)
	tw2 := tar.NewWriter(gzw2)
	for {
		hdr, err := tr2.Next()
		if err != nil {
			break
		}
		var body bytes.Buffer
		_, _ = body.ReadFrom(tr2)
		b := body.Bytes()
		if hdr.Name == "pisod" && len(b) > 10 {
			b[10] ^= 0xff
		}
		_ = tw2.WriteHeader(&tar.Header{Name: hdr.Name, Mode: hdr.Mode, Size: int64(len(b))})
		_, _ = tw2.Write(b)
	}
	_ = tw2.Close()
	_ = gzw2.Close()
	_ = gzr.Close()
	_ = os.WriteFile(tamperedPath, outTamper.Bytes(), 0644)
	f4, _ := os.Open(tamperedPath)
	_, err = mgr.StageAndVerify(f4, cfgPath, store)
	_ = f4.Close()
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch rejection, got %v", err)
	}

	// Confirm original binary remained untouched across all failed attempts
	afterAll, _ := os.ReadFile(mgr.cfg.Update.BinaryPath)
	if string(afterAll) != "ORIGINAL_PISOD_V1" {
		t.Fatalf("expected original binary untouched, got %q", string(afterAll))
	}
}
