package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"piso/server/internal/config"
	"piso/server/internal/db"
	"piso/server/internal/version"
)

type Manifest struct {
	Version      string `json:"version"`
	Arch         string `json:"arch"`
	BinarySHA256 string `json:"binary_sha256"`
	BuiltAt      string `json:"built_at"`
	Notes        string `json:"notes"`
}

type BackupMeta struct {
	BackupID   string    `json:"backup_id"`
	Filename   string    `json:"filename"`
	FilePath   string    `json:"-"`
	SizeBytes  int64     `json:"size_bytes"`
	Version    string    `json:"version"`
	CreatedAt  time.Time `json:"created_at"`
	Downloaded bool      `json:"downloaded"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type VerifyChecks struct {
	SignatureOK bool `json:"signature_ok"`
	ArchOK      bool `json:"arch_ok"`
	SHA256OK    bool `json:"sha256_ok"`
	SelfTestOK  bool `json:"self_test_ok"`
}

type StagedUpdate struct {
	StageID          string       `json:"stage_id"`
	Manifest         Manifest     `json:"manifest"`
	Checks           VerifyChecks `json:"checks"`
	SelfTestOutput   string       `json:"self_test_output"`
	StagedBinaryPath string       `json:"-"`
	StageDir         string       `json:"-"`
	VerifiedAt       time.Time    `json:"verified_at"`
}

type PendingMarker struct {
	FromVersion string    `json:"from_version"`
	ToVersion   string    `json:"to_version"`
	PrevBinary  string    `json:"prev_binary"`
	BinaryPath  string    `json:"binary_path"`
	Timestamp   time.Time `json:"timestamp"`
}

type ApplyResult struct {
	OK          bool   `json:"ok"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Restarting  bool   `json:"restarting"`
}

type Manager struct {
	cfg     *config.Config
	devMode bool
	mu      sync.Mutex
	backups map[string]*BackupMeta
	staged  map[string]*StagedUpdate
}

func NewManager(cfg *config.Config, devMode bool) *Manager {
	return &Manager{
		cfg:     cfg,
		devMode: devMode,
		backups: make(map[string]*BackupMeta),
		staged:  make(map[string]*StagedUpdate),
	}
}

func CurrentArch() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// GenerateKeyPair creates a fresh Ed25519 signing keypair encoded as hex strings.
func GenerateKeyPair() (privHex, pubHex string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(priv), hex.EncodeToString(pub), nil
}

// PackUpdate creates a signed .tar.gz update bundle containing manifest.json, manifest.sig, and pisod.
func PackUpdate(binaryPath, privKeyHex, ver, arch, notes, outPath string) (*Manifest, error) {
	privBytes, err := hex.DecodeString(strings.TrimSpace(privKeyHex))
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid ed25519 private key hex")
	}
	binData, err := os.ReadFile(binaryPath)
	if err != nil {
		return nil, fmt.Errorf("read binary: %w", err)
	}
	sum := sha256.Sum256(binData)
	if arch == "" {
		arch = CurrentArch()
	}
	manifest := Manifest{
		Version:      ver,
		Arch:         arch,
		BinarySHA256: hex.EncodeToString(sum[:]),
		BuiltAt:      time.Now().UTC().Format(time.RFC3339),
		Notes:        notes,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(ed25519.PrivateKey(privBytes), manifestBytes)

	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return nil, err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	addFile := func(name string, data []byte, mode int64) error {
		hdr := &tar.Header{
			Name: name,
			Mode: mode,
			Size: int64(len(data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}

	if err := addFile("manifest.json", manifestBytes, 0644); err != nil {
		return nil, err
	}
	if err := addFile("manifest.sig", sig, 0644); err != nil {
		return nil, err
	}
	if err := addFile("pisod", binData, 0755); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return &manifest, nil
}

// LoadPublicKey returns the Ed25519 public key and a short fingerprint.
// In --dev mode only, auto-generates a local dev keypair if none is configured yet.
func (m *Manager) LoadPublicKey() (ed25519.PublicKey, string, error) {
	if m.cfg.Update.PublicKeyPath != "" {
		if raw, err := os.ReadFile(m.cfg.Update.PublicKeyPath); err == nil {
			return parsePubKeyHex(string(raw))
		}
	}
	if strings.TrimSpace(version.EmbeddedUpdatePubKeyHex) != "" {
		return parsePubKeyHex(version.EmbeddedUpdatePubKeyHex)
	}
	if m.devMode && m.cfg.Update.PublicKeyPath != "" {
		privHex, pubHex, err := GenerateKeyPair()
		if err != nil {
			return nil, "", err
		}
		_ = os.MkdirAll(filepath.Dir(m.cfg.Update.PublicKeyPath), 0755)
		privPath := filepath.Join(filepath.Dir(m.cfg.Update.PublicKeyPath), "update-priv.key")
		_ = os.WriteFile(privPath, []byte(privHex+"\n"), 0600)
		if err := os.WriteFile(m.cfg.Update.PublicKeyPath, []byte(pubHex+"\n"), 0644); err != nil {
			return nil, "", err
		}
		return parsePubKeyHex(pubHex)
	}
	return nil, "", errors.New("no update public key configured")
}

func parsePubKeyHex(raw string) (ed25519.PublicKey, string, error) {
	b, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, "", errors.New("invalid update public key")
	}
	fp := sha256.Sum256(b)
	return ed25519.PublicKey(b), hex.EncodeToString(fp[:8]), nil
}

// CreateBackup creates a consistent WAL-safe snapshot of SQLite, config.yaml, and portal overrides.
func (m *Manager) CreateBackup(store *db.Store, cfgPath string) (*BackupMeta, error) {
	if err := os.MkdirAll(m.cfg.Update.BackupDir, 0755); err != nil {
		return nil, fmt.Errorf("mkdir backup dir: %w", err)
	}
	tmpDir, err := os.MkdirTemp("", "piso-bak-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	dbSnapshotPath := filepath.Join(tmpDir, "piso.db")
	escaped := strings.ReplaceAll(dbSnapshotPath, "'", "''")
	if _, err := store.DB.Exec(fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		return nil, fmt.Errorf("sqlite snapshot: %w", err)
	}

	files := make(map[string]string)
	addDigest := func(rel string, full string) error {
		b, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		s := sha256.Sum256(b)
		files[rel] = hex.EncodeToString(s[:])
		return nil
	}
	if err := addDigest("piso.db", dbSnapshotPath); err != nil {
		return nil, err
	}

	var configBackupPath string
	if cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			configBackupPath = cfgPath
			_ = addDigest("config.yaml", cfgPath)
		}
	}

	type portalEntry struct {
		rel  string
		full string
	}
	var portalFiles []portalEntry
	if m.cfg.PortalOverrideDir != "" {
		if info, err := os.Stat(m.cfg.PortalOverrideDir); err == nil && info.IsDir() {
			_ = filepath.WalkDir(m.cfg.PortalOverrideDir, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				rel, err := filepath.Rel(m.cfg.PortalOverrideDir, p)
				if err != nil {
					return nil
				}
				arcRel := path.Join("portal", filepath.ToSlash(rel))
				portalFiles = append(portalFiles, portalEntry{rel: arcRel, full: p})
				_ = addDigest(arcRel, p)
				return nil
			})
		}
	}

	now := time.Now().UTC()
	metaDoc := map[string]any{
		"version":    version.Version,
		"created_at": now.Format(time.RFC3339),
		"files":      files,
	}
	metaBytes, _ := json.MarshalIndent(metaDoc, "", "  ")

	id := db.RandomHex(8)
	filename := fmt.Sprintf("piso-backup-%s-%s.tar.gz", now.Format("20060102-150405"), id[:6])
	outPath := filepath.Join(m.cfg.Update.BackupDir, filename)

	f, err := os.Create(outPath)
	if err != nil {
		return nil, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	writeFileEntry := func(arcName, srcPath string) error {
		b, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: arcName, Mode: 0640, Size: int64(len(b)), ModTime: now}); err != nil {
			return err
		}
		_, err = tw.Write(b)
		return err
	}

	if err := writeFileEntry("piso.db", dbSnapshotPath); err != nil {
		_ = f.Close()
		return nil, err
	}
	if configBackupPath != "" {
		if err := writeFileEntry("config.yaml", configBackupPath); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	for _, pf := range portalFiles {
		if err := writeFileEntry(pf.rel, pf.full); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "backup-meta.json", Mode: 0640, Size: int64(len(metaBytes)), ModTime: now}); err != nil {
		_ = f.Close()
		return nil, err
	}
	if _, err := tw.Write(metaBytes); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := tw.Close(); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = f.Sync()
	info, _ := f.Stat()
	_ = f.Close()

	var sz int64
	if info != nil {
		sz = info.Size()
	}

	bm := &BackupMeta{
		BackupID:  id,
		Filename:  filename,
		FilePath:  outPath,
		SizeBytes: sz,
		Version:   version.Version,
		CreatedAt: now,
		ExpiresAt: now.Add(30 * time.Minute),
	}
	m.mu.Lock()
	m.backups[id] = bm
	m.mu.Unlock()
	return bm, nil
}

func (m *Manager) MarkBackupDownloaded(backupID string) (*BackupMeta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	bm, ok := m.backups[backupID]
	if !ok {
		return nil, errors.New("backup not found")
	}
	if time.Now().UTC().After(bm.ExpiresAt) {
		delete(m.backups, backupID)
		return nil, errors.New("backup expired; please create a new backup")
	}
	bm.Downloaded = true
	cp := *bm
	return &cp, nil
}

func (m *Manager) HasValidDownloadedBackup(backupID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	bm, ok := m.backups[backupID]
	if !ok || !bm.Downloaded || time.Now().UTC().After(bm.ExpiresAt) {
		return false
	}
	if _, err := os.Stat(bm.FilePath); err != nil {
		return false
	}
	return true
}

// RestoreBackup verifies an uploaded backup tarball's SQLite integrity and restores config, portal, and DB.
func (m *Manager) RestoreBackup(r io.Reader, store *db.Store, cfgPath string, closeStore func() error) error {
	tmpDir, err := os.MkdirTemp("", "piso-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	maxBytes := int64(m.cfg.Update.MaxUploadMB) * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 64 * 1024 * 1024
	}
	if err := extractTarGzSafe(r, tmpDir, maxBytes); err != nil {
		return fmt.Errorf("extract backup: %w", err)
	}

	restoredDB := filepath.Join(tmpDir, "piso.db")
	if _, err := os.Stat(restoredDB); err != nil {
		return errors.New("backup archive missing piso.db")
	}

	// Verify SQLite integrity before touching live files
	checkDB, err := sql.Open("sqlite", restoredDB)
	if err != nil {
		return fmt.Errorf("open restored db: %w", err)
	}
	var integrity string
	err = checkDB.QueryRow(`PRAGMA integrity_check`).Scan(&integrity)
	_ = checkDB.Close()
	if err != nil || strings.ToLower(integrity) != "ok" {
		return fmt.Errorf("restored database failed integrity check: %v (%s)", err, integrity)
	}

	// Save safety snapshot of current live DB before overwriting
	if store != nil && m.cfg.Update.BackupDir != "" {
		_ = os.MkdirAll(m.cfg.Update.BackupDir, 0755)
		safety := filepath.Join(m.cfg.Update.BackupDir, fmt.Sprintf("pre-restore-%s.db", time.Now().UTC().Format("20060102-150405")))
		_, _ = store.DB.Exec(fmt.Sprintf("VACUUM INTO '%s'", strings.ReplaceAll(safety, "'", "''")))
	}

	if cfgPath != "" {
		restoredCfg := filepath.Join(tmpDir, "config.yaml")
		if b, err := os.ReadFile(restoredCfg); err == nil {
			_ = os.MkdirAll(filepath.Dir(cfgPath), 0755)
			_ = os.WriteFile(cfgPath, b, 0644)
		}
	}

	restoredPortal := filepath.Join(tmpDir, "portal")
	if info, err := os.Stat(restoredPortal); err == nil && info.IsDir() && m.cfg.PortalOverrideDir != "" {
		_ = os.MkdirAll(m.cfg.PortalOverrideDir, 0755)
		_ = filepath.WalkDir(restoredPortal, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(restoredPortal, p)
			dst := filepath.Join(m.cfg.PortalOverrideDir, rel)
			_ = os.MkdirAll(filepath.Dir(dst), 0755)
			if b, err := os.ReadFile(p); err == nil {
				_ = os.WriteFile(dst, b, 0644)
			}
			return nil
		})
	}

	if closeStore != nil {
		_ = closeStore()
	}

	if err := copyFileSync(restoredDB, m.cfg.DBPath+".restore", 0640); err != nil {
		return fmt.Errorf("stage restored db: %w", err)
	}
	_ = os.Remove(m.cfg.DBPath + "-wal")
	_ = os.Remove(m.cfg.DBPath + "-shm")
	if err := os.Rename(m.cfg.DBPath+".restore", m.cfg.DBPath); err != nil {
		return fmt.Errorf("replace db: %w", err)
	}
	return nil
}

// StageAndVerify extracts, verifies Ed25519 signature, checks arch & SHA-256, and runs --self-test
// against a snapshot of the live database before touching the active binary.
func (m *Manager) StageAndVerify(r io.Reader, cfgPath string, store *db.Store) (*StagedUpdate, error) {
	pubKey, _, err := m.LoadPublicKey()
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(m.cfg.Update.StagingDir, 0755); err != nil {
		return nil, fmt.Errorf("mkdir staging: %w", err)
	}
	stageID := db.RandomHex(8)
	stageDir := filepath.Join(m.cfg.Update.StagingDir, "stage-"+stageID)
	if err := os.MkdirAll(stageDir, 0755); err != nil {
		return nil, err
	}
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			_ = os.RemoveAll(stageDir)
		}
	}()

	maxBytes := int64(m.cfg.Update.MaxUploadMB) * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 64 * 1024 * 1024
	}
	if err := extractTarGzSafe(r, stageDir, maxBytes); err != nil {
		return nil, fmt.Errorf("invalid update package: %w", err)
	}

	manifestRaw, err := os.ReadFile(filepath.Join(stageDir, "manifest.json"))
	if err != nil {
		return nil, errors.New("update package missing manifest.json")
	}
	sigBytes, err := os.ReadFile(filepath.Join(stageDir, "manifest.sig"))
	if err != nil {
		return nil, errors.New("update package missing manifest.sig")
	}
	stagedBin := filepath.Join(stageDir, "pisod")
	if _, err := os.Stat(stagedBin); err != nil {
		return nil, errors.New("update package missing pisod binary")
	}

	if !ed25519.Verify(pubKey, manifestRaw, sigBytes) {
		return nil, errors.New("signature verification failed: invalid or untrusted update file")
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return nil, fmt.Errorf("malformed manifest.json: %w", err)
	}
	if manifest.Version == "" || manifest.Arch == "" || manifest.BinarySHA256 == "" {
		return nil, errors.New("manifest missing required fields (version, arch, binary_sha256)")
	}
	if manifest.Arch != CurrentArch() {
		return nil, fmt.Errorf("architecture mismatch: package is %s, device is %s", manifest.Arch, CurrentArch())
	}

	binSum, err := fileSHA256(stagedBin)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(binSum, manifest.BinarySHA256) {
		return nil, errors.New("binary SHA-256 checksum mismatch")
	}

	if err := os.Chmod(stagedBin, 0755); err != nil {
		return nil, err
	}

	// Pre-flight self-test against a snapshot of the live DB
	testDB := filepath.Join(stageDir, "selftest.db")
	if store != nil {
		escaped := strings.ReplaceAll(testDB, "'", "''")
		if _, err := store.DB.Exec(fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
			return nil, fmt.Errorf("snapshot db for self-test: %w", err)
		}
	}

	args := []string{"--self-test", "--db", testDB}
	if cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			args = append(args, "--config", cfgPath)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, stagedBin, args...).CombinedOutput()
	outStr := strings.TrimSpace(string(out))
	if err != nil || !strings.Contains(outStr, "SELF_TEST_OK") {
		return nil, fmt.Errorf("pre-flight self-test failed (current system untouched): %v (%s)", err, outStr)
	}

	cleanupOnErr = false
	su := &StagedUpdate{
		StageID:          stageID,
		Manifest:         manifest,
		StagedBinaryPath: stagedBin,
		StageDir:         stageDir,
		SelfTestOutput:   outStr,
		VerifiedAt:       time.Now().UTC(),
		Checks: VerifyChecks{
			SignatureOK: true,
			ArchOK:      true,
			SHA256OK:    true,
			SelfTestOK:  true,
		},
	}
	m.mu.Lock()
	m.staged[stageID] = su
	m.mu.Unlock()
	return su, nil
}

// ApplyStagedUpdate enforces the downloaded backup gate and performs an atomic binary swap
// with a .prev backup and pending marker for boot-time rollback protection.
func (m *Manager) ApplyStagedUpdate(stageID, backupID string) (*ApplyResult, error) {
	if !m.HasValidDownloadedBackup(backupID) {
		return nil, errors.New("you must create and download a backup file before applying an update")
	}

	m.mu.Lock()
	su, ok := m.staged[stageID]
	m.mu.Unlock()
	if !ok {
		return nil, errors.New("staged update not found; please upload and verify again")
	}

	// Re-verify SHA-256 right before atomic replacement
	binSum, err := fileSHA256(su.StagedBinaryPath)
	if err != nil || !strings.EqualFold(binSum, su.Manifest.BinarySHA256) {
		return nil, errors.New("staged binary changed or missing; aborted without replacing")
	}

	target := m.cfg.Update.BinaryPath
	if target == "" {
		return nil, errors.New("update.binary_path is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return nil, err
	}

	prevPath := target + ".prev"
	if _, err := os.Stat(target); err == nil {
		if err := copyFileSync(target, prevPath, 0755); err != nil {
			return nil, fmt.Errorf("backup previous binary: %w", err)
		}
	}

	newPath := target + ".new"
	if err := copyFileSync(su.StagedBinaryPath, newPath, 0755); err != nil {
		_ = os.Remove(newPath)
		return nil, fmt.Errorf("stage new binary: %w", err)
	}

	marker := PendingMarker{
		FromVersion: version.Version,
		ToVersion:   su.Manifest.Version,
		PrevBinary:  prevPath,
		BinaryPath:  target,
		Timestamp:   time.Now().UTC(),
	}
	if m.cfg.Update.PendingMarkerPath != "" {
		_ = os.MkdirAll(filepath.Dir(m.cfg.Update.PendingMarkerPath), 0755)
		mb, _ := json.MarshalIndent(marker, "", "  ")
		if err := os.WriteFile(m.cfg.Update.PendingMarkerPath, mb, 0644); err != nil {
			_ = os.Remove(newPath)
			return nil, fmt.Errorf("write pending marker: %w", err)
		}
	}

	if err := os.Rename(newPath, target); err != nil {
		_ = os.Remove(newPath)
		if m.cfg.Update.PendingMarkerPath != "" {
			_ = os.Remove(m.cfg.Update.PendingMarkerPath)
		}
		return nil, fmt.Errorf("atomic replace failed: %w", err)
	}

	m.mu.Lock()
	delete(m.staged, stageID)
	m.mu.Unlock()
	_ = os.RemoveAll(su.StageDir)

	return &ApplyResult{
		OK:          true,
		FromVersion: version.Version,
		ToVersion:   su.Manifest.Version,
		Restarting:  !m.devMode,
	}, nil
}

// ClearPendingMarker removes the pending update marker once the new binary starts cleanly.
func ClearPendingMarker(markerPath string) {
	if markerPath == "" {
		return
	}
	_ = os.Remove(markerPath)
}

// RollbackFromMarker restores the previous binary referenced by pendingMarkerPath.
func RollbackFromMarker(markerPath string) error {
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return err
	}
	var marker PendingMarker
	if err := json.Unmarshal(raw, &marker); err != nil {
		return err
	}
	if _, err := os.Stat(marker.PrevBinary); err != nil {
		return fmt.Errorf("previous binary missing: %w", err)
	}
	if err := os.Rename(marker.PrevBinary, marker.BinaryPath); err != nil {
		return err
	}
	_ = os.Remove(markerPath)
	return nil
}

func extractTarGzSafe(r io.Reader, dstDir string, maxBytes int64) error {
	lr := io.LimitReader(r, maxBytes+1)
	gz, err := gzip.NewReader(lr)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var totalWritten int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}

		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if clean == "." || clean == "" || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.Contains(clean, "../") {
			return fmt.Errorf("unsafe archive path %q", hdr.Name)
		}
		target := filepath.Join(dstDir, filepath.FromSlash(clean))

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0755|0600)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, io.LimitReader(tr, maxBytes-totalWritten+1))
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			totalWritten += n
			if totalWritten > maxBytes {
				return errors.New("archive exceeds maximum allowed size")
			}
		default:
			return fmt.Errorf("unsupported archive entry type %v for %q", hdr.Typeflag, hdr.Name)
		}
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFileSync(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
