package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("record not found")

type Store struct {
	DB *sql.DB
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent reads/writes cleanly with WAL and a single writer pool.
	sqlDB.SetMaxOpenConns(1)

	if _, err := sqlDB.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("sqlite pragmas: %w", err)
	}

	s := &Store{DB: sqlDB}
	if err := s.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.seedDefaults(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("seed: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.DB.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			display_name TEXT NOT NULL DEFAULT '',
			device_token TEXT NOT NULL UNIQUE,
			fp_hash TEXT NOT NULL DEFAULT '',
			device_model TEXT NOT NULL DEFAULT '',
			dhcp_hostname TEXT NOT NULL DEFAULT '',
			remaining_seconds INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'idle',
			is_vip INTEGER NOT NULL DEFAULT 0,
			multi_device INTEGER NOT NULL DEFAULT 0,
			up_kbps INTEGER NOT NULL DEFAULT 0,
			down_kbps INTEGER NOT NULL DEFAULT 0,
			total_spent_php INTEGER NOT NULL DEFAULT 0,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_seen_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_users_fp_hash ON users(fp_hash);`,
		`CREATE INDEX IF NOT EXISTS idx_users_status ON users(status);`,
		`CREATE TABLE IF NOT EXISTS device_bindings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			mac_address TEXT NOT NULL UNIQUE,
			ip_address TEXT NOT NULL DEFAULT '',
			hostname TEXT NOT NULL DEFAULT '',
			is_randomized INTEGER NOT NULL DEFAULT 0,
			is_current INTEGER NOT NULL DEFAULT 1,
			first_seen_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_seen_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_bindings_user_current ON device_bindings(user_id, is_current);`,
		`CREATE TABLE IF NOT EXISTS rates (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			amount_php INTEGER NOT NULL UNIQUE,
			duration_seconds INTEGER NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			up_kbps INTEGER NOT NULL DEFAULT 0,
			down_kbps INTEGER NOT NULL DEFAULT 0,
			allow_pause INTEGER NOT NULL DEFAULT 1
		);`,
		`CREATE TABLE IF NOT EXISTS vouchers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			code TEXT NOT NULL UNIQUE,
			duration_seconds INTEGER NOT NULL,
			up_kbps INTEGER NOT NULL DEFAULT 0,
			down_kbps INTEGER NOT NULL DEFAULT 0,
			redeemed_by_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			redeemed_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS subvendos (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			code TEXT NOT NULL UNIQUE,
			secret TEXT NOT NULL,
			location TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_ip TEXT NOT NULL DEFAULT '',
			last_seen_at DATETIME,
			firmware_version TEXT NOT NULL DEFAULT '',
			rssi INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS transactions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			subvendo_id INTEGER REFERENCES subvendos(id) ON DELETE SET NULL,
			type TEXT NOT NULL,
			amount_php INTEGER NOT NULL DEFAULT 0,
			seconds_delta INTEGER NOT NULL DEFAULT 0,
			note TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_tx_created_at ON transactions(created_at);`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS partners (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			share_pct INTEGER NOT NULL DEFAULT 0,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS voucher_batches (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			partner_id INTEGER REFERENCES partners(id) ON DELETE SET NULL,
			duration_seconds INTEGER NOT NULL,
			amount_php INTEGER NOT NULL DEFAULT 0,
			prefix TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS user_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			event_type TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT '',
			subvendo_id INTEGER REFERENCES subvendos(id) ON DELETE SET NULL,
			partner_id INTEGER REFERENCES partners(id) ON DELETE SET NULL,
			amount_php INTEGER NOT NULL DEFAULT 0,
			seconds_delta INTEGER NOT NULL DEFAULT 0,
			ip_address TEXT NOT NULL DEFAULT '',
			mac_address TEXT NOT NULL DEFAULT '',
			detail TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_user_logs_created ON user_logs(created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_user_logs_user ON user_logs(user_id, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_user_logs_event ON user_logs(event_type);`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return err
		}
	}

	colAdds := [][3]string{
		{"vouchers", "batch_id", "INTEGER REFERENCES voucher_batches(id) ON DELETE CASCADE"},
		{"vouchers", "amount_php", "INTEGER NOT NULL DEFAULT 0"},
		{"vouchers", "partner_id", "INTEGER REFERENCES partners(id) ON DELETE SET NULL"},
		{"subvendos", "partner_id", "INTEGER REFERENCES partners(id) ON DELETE SET NULL"},
		{"transactions", "partner_id", "INTEGER REFERENCES partners(id) ON DELETE SET NULL"},
		{"users", "public_id", "TEXT NOT NULL DEFAULT ''"},
		{"users", "auto_paused_outage", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, c := range colAdds {
		if err := s.ensureColumn(c[0], c[1], c[2]); err != nil {
			return err
		}
	}
	if err := s.backfillUserPublicIDs(); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_public_id ON users(public_id);`); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`CREATE INDEX IF NOT EXISTS idx_tx_partner_id ON transactions(partner_id);`); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`CREATE INDEX IF NOT EXISTS idx_vouchers_batch_id ON vouchers(batch_id);`); err != nil {
		return err
	}
	return nil
}

func (s *Store) ensureColumn(table, col, colDef string) error {
	rows, err := s.DB.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == col {
			found = true
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = s.DB.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, col, colDef))
	return err
}

func (s *Store) seedDefaults() error {
	var rateCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM rates`).Scan(&rateCount); err != nil {
		return err
	}
	if rateCount == 0 {
		defaults := []Rate{
			{AmountPHP: 1, DurationSeconds: 600, Label: "10 Mins", UpKbps: 5000, DownKbps: 15000, AllowPause: true},
			{AmountPHP: 5, DurationSeconds: 3600, Label: "1 Hour", UpKbps: 5000, DownKbps: 15000, AllowPause: true},
			{AmountPHP: 10, DurationSeconds: 10800, Label: "3 Hours", UpKbps: 8000, DownKbps: 25000, AllowPause: true},
			{AmountPHP: 20, DurationSeconds: 25200, Label: "7 Hours", UpKbps: 10000, DownKbps: 30000, AllowPause: true},
		}
		for _, r := range defaults {
			if _, err := s.DB.Exec(
				`INSERT INTO rates(amount_php, duration_seconds, label, up_kbps, down_kbps, allow_pause) VALUES(?, ?, ?, ?, ?, ?)`,
				r.AmountPHP, r.DurationSeconds, r.Label, r.UpKbps, r.DownKbps, boolToInt(r.AllowPause),
			); err != nil {
				return err
			}
		}
	}

	var vendoCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM subvendos`).Scan(&vendoCount); err != nil {
		return err
	}
	if vendoCount == 0 {
		secret := RandomHex(16)
		if _, err := s.DB.Exec(
			`INSERT INTO subvendos(name, code, secret, location, enabled) VALUES(?, ?, ?, ?, 1)`,
			"Main Vendo", "vendo-1", secret, "Main Box",
		); err != nil {
			return err
		}
	}

	// Default settings
	defaultHash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	defaults := map[string]string{
		"admin_username":      "admin",
		"admin_password_hash": string(defaultHash),
		"portal_title":        "Piso WiFi",
		"portal_announcement": "",
		"allow_pause":         "true",
	}
	for k, v := range defaults {
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES(?, ?)`, k, v); err != nil {
			return err
		}
	}
	return nil
}

func RandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func NormalizeMAC(mac string) string {
	return strings.ToLower(strings.TrimSpace(mac))
}

// --- Settings ---

func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.DB.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (s *Store) SetSetting(key, val string) error {
	_, err := s.DB.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, val)
	return err
}

func (s *Store) GetAllSettings() (map[string]string, error) {
	rows, err := s.DB.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if k == "admin_password_hash" {
			continue
		}
		out[k] = v
	}
	return out, rows.Err()
}

// --- Users & Device Bindings ---

const userCols = `id, public_id, display_name, device_token, fp_hash, device_model, dhcp_hostname, remaining_seconds, status, is_vip, multi_device, up_kbps, down_kbps, total_spent_php, notes, created_at, last_seen_at, auto_paused_outage`

func scanUser(scanner interface{ Scan(...any) error }) (*User, error) {
	var u User
	var vip, multi, autoPaused int
	err := scanner.Scan(
		&u.ID, &u.PublicID, &u.DisplayName, &u.DeviceToken, &u.FPHash, &u.DeviceModel, &u.DHCPHostname,
		&u.RemainingSeconds, &u.Status, &vip, &multi, &u.UpKbps, &u.DownKbps,
		&u.TotalSpentPHP, &u.Notes, &u.CreatedAt, &u.LastSeenAt, &autoPaused,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.IsVIP = vip != 0
	u.MultiDevice = multi != 0
	u.AutoPausedOutage = autoPaused != 0
	return &u, nil
}

const publicIDAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// RandomUserPublicID returns a 6-character lowercase alphanumeric identifier.
func RandomUserPublicID() string {
	const length = 6
	const limit = 252 // largest multiple of 36 <= 255 for uniform sampling
	out := make([]byte, length)
	buf := make([]byte, 16)
	i := 0
	for i < length {
		if _, err := rand.Read(buf); err != nil {
			// Fallback to timestamp entropy only if crypto/rand fails.
			n := time.Now().UnixNano()
			for ; i < length; i++ {
				out[i] = publicIDAlphabet[int(n%36)]
				n /= 36
			}
			break
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out[i] = publicIDAlphabet[int(b)%len(publicIDAlphabet)]
			i++
			if i == length {
				break
			}
		}
	}
	return string(out)
}

func (s *Store) generateUniquePublicID() (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		cand := RandomUserPublicID()
		var exists int
		err := s.DB.QueryRow(`SELECT 1 FROM users WHERE public_id = ? LIMIT 1`, cand).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return cand, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("failed to allocate unique public user id")
}

func (s *Store) backfillUserPublicIDs() error {
	rows, err := s.DB.Query(`SELECT id FROM users WHERE public_id = ''`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		pub, err := s.generateUniquePublicID()
		if err != nil {
			return err
		}
		if _, err := s.DB.Exec(`UPDATE users SET public_id = ? WHERE id = ?`, pub, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateUser(u *User) error {
	if u.PublicID == "" {
		pub, err := s.generateUniquePublicID()
		if err != nil {
			return err
		}
		u.PublicID = pub
	} else {
		u.PublicID = strings.ToLower(strings.TrimSpace(u.PublicID))
	}
	if u.DeviceToken == "" {
		u.DeviceToken = RandomHex(16)
	}
	if u.Status == "" {
		u.Status = "idle"
	}
	now := time.Now().UTC()
	res, err := s.DB.Exec(
		`INSERT INTO users(public_id, display_name, device_token, fp_hash, device_model, dhcp_hostname, remaining_seconds, status, is_vip, multi_device, up_kbps, down_kbps, total_spent_php, notes, created_at, last_seen_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.PublicID, u.DisplayName, u.DeviceToken, u.FPHash, u.DeviceModel, u.DHCPHostname,
		u.RemainingSeconds, u.Status, boolToInt(u.IsVIP), boolToInt(u.MultiDevice),
		u.UpKbps, u.DownKbps, u.TotalSpentPHP, u.Notes, now, now,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	u.ID = id
	u.CreatedAt = now
	u.LastSeenAt = now
	return nil
}

func (s *Store) GetUserByID(id int64) (*User, error) {
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	_ = s.attachUserBindingSummary(u)
	return u, nil
}

func (s *Store) GetUserByToken(token string) (*User, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE device_token = ?`, token))
	if err != nil {
		return nil, err
	}
	_ = s.attachUserBindingSummary(u)
	return u, nil
}

func (s *Store) GetUserByMAC(mac string) (*User, *DeviceBinding, error) {
	mac = NormalizeMAC(mac)
	if mac == "" {
		return nil, nil, ErrNotFound
	}
	b, err := s.GetBindingByMAC(mac)
	if err != nil {
		return nil, nil, err
	}
	u, err := s.GetUserByID(b.UserID)
	if err != nil {
		return nil, nil, err
	}
	return u, b, nil
}

func (s *Store) FindUsersByFPHash(fpHash string) ([]*User, error) {
	if fpHash == "" {
		return nil, nil
	}
	rows, err := s.DB.Query(`SELECT `+userCols+` FROM users WHERE fp_hash = ? ORDER BY last_seen_at DESC`, fpHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, u := range list {
		_ = s.attachUserBindingSummary(u)
	}
	return list, nil
}

func (s *Store) attachUserBindingSummary(u *User) error {
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM device_bindings WHERE user_id = ?`, u.ID).Scan(&u.MACCount)
	err := s.DB.QueryRow(
		`SELECT mac_address, ip_address FROM device_bindings WHERE user_id = ? AND is_current = 1 ORDER BY last_seen_at DESC LIMIT 1`,
		u.ID,
	).Scan(&u.CurrentMAC, &u.CurrentIP)
	if errors.Is(err, sql.ErrNoRows) {
		_ = s.DB.QueryRow(
			`SELECT mac_address, ip_address FROM device_bindings WHERE user_id = ? ORDER BY last_seen_at DESC LIMIT 1`,
			u.ID,
		).Scan(&u.CurrentMAC, &u.CurrentIP)
		return nil
	}
	return err
}

func (s *Store) ListUsers(query string) ([]*User, error) {
	var rows *sql.Rows
	var err error
	q := strings.TrimSpace(query)
	if q == "" {
		rows, err = s.DB.Query(`SELECT ` + userCols + ` FROM users ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'paused' THEN 1 ELSE 2 END, last_seen_at DESC`)
	} else {
		like := "%" + q + "%"
		rows, err = s.DB.Query(
			`SELECT DISTINCT u.`+strings.ReplaceAll(userCols, ", ", ", u.")+` FROM users u
			 LEFT JOIN device_bindings b ON b.user_id = u.id
			 WHERE u.public_id LIKE ? OR u.display_name LIKE ? OR u.device_model LIKE ? OR u.dhcp_hostname LIKE ? OR b.mac_address LIKE ? OR b.ip_address LIKE ?
			 ORDER BY u.last_seen_at DESC`,
			like, like, like, like, like, like,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, u := range list {
		_ = s.attachUserBindingSummary(u)
	}
	return list, nil
}

func (s *Store) ListAuthorizedUsers() ([]*User, error) {
	rows, err := s.DB.Query(`SELECT ` + userCols + ` FROM users WHERE status = 'active' OR is_vip = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

func (s *Store) UpdateUserMetadata(id int64, fpHash, deviceModel, dhcpHostname string) error {
	now := time.Now().UTC()
	_, err := s.DB.Exec(
		`UPDATE users SET
			fp_hash = CASE WHEN ? != '' THEN ? ELSE fp_hash END,
			device_model = CASE WHEN ? != '' THEN ? ELSE device_model END,
			dhcp_hostname = CASE WHEN ? != '' THEN ? ELSE dhcp_hostname END,
			last_seen_at = ?
		 WHERE id = ?`,
		fpHash, fpHash, deviceModel, deviceModel, dhcpHostname, dhcpHostname, now, id,
	)
	return err
}

func (s *Store) UpdateUserAdmin(id int64, displayName, notes string, isVIP, multiDevice bool, upKbps, downKbps int) error {
	_, err := s.DB.Exec(
		`UPDATE users SET display_name = ?, notes = ?, is_vip = ?, multi_device = ?, up_kbps = ?, down_kbps = ? WHERE id = ?`,
		displayName, notes, boolToInt(isVIP), boolToInt(multiDevice), upKbps, downKbps, id,
	)
	return err
}

func (s *Store) SetUserStatusAndTime(id int64, status string, remainingSeconds int) error {
	_, err := s.DB.Exec(`UPDATE users SET status = ?, remaining_seconds = ? WHERE id = ?`, status, remainingSeconds, id)
	return err
}

func (s *Store) SetUserAutoPausedOutage(id int64, v bool) error {
	_, err := s.DB.Exec(`UPDATE users SET auto_paused_outage = ? WHERE id = ?`, boolToInt(v), id)
	return err
}

func (s *Store) AddUserSpentAndTime(id int64, addPesos, addSeconds int, status string) error {
	_, err := s.DB.Exec(
		`UPDATE users SET remaining_seconds = remaining_seconds + ?, total_spent_php = total_spent_php + ?, status = ?, last_seen_at = ? WHERE id = ?`,
		addSeconds, addPesos, status, time.Now().UTC(), id,
	)
	return err
}

func (s *Store) TickActiveUsers() ([]int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE users SET remaining_seconds = remaining_seconds - 1 WHERE status = 'active' AND is_vip = 0 AND remaining_seconds > 0`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT id FROM users WHERE status = 'active' AND is_vip = 0 AND remaining_seconds <= 0`)
	if err != nil {
		return nil, err
	}
	var expired []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		expired = append(expired, id)
	}
	rows.Close()

	if len(expired) > 0 {
		if _, err := tx.Exec(`UPDATE users SET status = 'idle', remaining_seconds = 0, auto_paused_outage = 0 WHERE status = 'active' AND is_vip = 0 AND remaining_seconds <= 0`); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return expired, nil
}

// MergeUsers merges sourceUserID into targetUserID (moves MAC history + transactions, adds remaining time/spend).
func (s *Store) MergeUsers(targetUserID, sourceUserID int64) error {
	if targetUserID == sourceUserID {
		return errors.New("cannot merge user with itself")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var srcRem, srcSpent int
	var srcStatus string
	var srcVIP int
	err = tx.QueryRow(`SELECT remaining_seconds, total_spent_php, status, is_vip FROM users WHERE id = ?`, sourceUserID).
		Scan(&srcRem, &srcSpent, &srcStatus, &srcVIP)
	if err != nil {
		return err
	}

	var tgtRem int
	var tgtStatus string
	if err := tx.QueryRow(`SELECT remaining_seconds, status FROM users WHERE id = ?`, targetUserID).
		Scan(&tgtRem, &tgtStatus); err != nil {
		return err
	}

	newRem := tgtRem + srcRem
	newStatus := tgtStatus
	if newStatus == "idle" && newRem > 0 {
		if srcStatus == "active" {
			newStatus = "active"
		} else {
			newStatus = "paused"
		}
	}

	if _, err := tx.Exec(
		`UPDATE users SET remaining_seconds = ?, total_spent_php = total_spent_php + ?, status = ?, is_vip = MAX(is_vip, ?) WHERE id = ?`,
		newRem, srcSpent, newStatus, srcVIP, targetUserID,
	); err != nil {
		return err
	}

	if _, err := tx.Exec(`UPDATE device_bindings SET user_id = ?, is_current = 0 WHERE user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE transactions SET user_id = ? WHERE user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE user_logs SET user_id = ? WHERE user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE vouchers SET redeemed_by_user_id = ? WHERE redeemed_by_user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id = ?`, sourceUserID); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Bindings ---

func (s *Store) GetBindingByMAC(mac string) (*DeviceBinding, error) {
	mac = NormalizeMAC(mac)
	var b DeviceBinding
	var randInt, currInt int
	err := s.DB.QueryRow(
		`SELECT id, user_id, mac_address, ip_address, hostname, is_randomized, is_current, first_seen_at, last_seen_at
		 FROM device_bindings WHERE mac_address = ?`,
		mac,
	).Scan(&b.ID, &b.UserID, &b.MACAddress, &b.IPAddress, &b.Hostname, &randInt, &currInt, &b.FirstSeenAt, &b.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.IsRandomized = randInt != 0
	b.IsCurrent = currInt != 0
	return &b, nil
}

func (s *Store) ListBindingsByUser(userID int64, currentOnly bool) ([]*DeviceBinding, error) {
	q := `SELECT id, user_id, mac_address, ip_address, hostname, is_randomized, is_current, first_seen_at, last_seen_at FROM device_bindings WHERE user_id = ?`
	if currentOnly {
		q += ` AND is_current = 1`
	}
	q += ` ORDER BY last_seen_at DESC`
	rows, err := s.DB.Query(q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DeviceBinding
	for rows.Next() {
		var b DeviceBinding
		var randInt, currInt int
		if err := rows.Scan(&b.ID, &b.UserID, &b.MACAddress, &b.IPAddress, &b.Hostname, &randInt, &currInt, &b.FirstSeenAt, &b.LastSeenAt); err != nil {
			return nil, err
		}
		b.IsRandomized = randInt != 0
		b.IsCurrent = currInt != 0
		out = append(out, &b)
	}
	return out, rows.Err()
}

func (s *Store) UpsertBinding(userID int64, mac, ip, hostname string, isRandomized bool, deactivateOthers bool) error {
	mac = NormalizeMAC(mac)
	now := time.Now().UTC()
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if deactivateOthers {
		if _, err := tx.Exec(`UPDATE device_bindings SET is_current = 0 WHERE user_id = ? AND mac_address != ?`, userID, mac); err != nil {
			return err
		}
	}

	_, err = tx.Exec(
		`INSERT INTO device_bindings(user_id, mac_address, ip_address, hostname, is_randomized, is_current, first_seen_at, last_seen_at)
		 VALUES(?, ?, ?, ?, ?, 1, ?, ?)
		 ON CONFLICT(mac_address) DO UPDATE SET
			user_id = excluded.user_id,
			ip_address = excluded.ip_address,
			hostname = CASE WHEN excluded.hostname != '' THEN excluded.hostname ELSE device_bindings.hostname END,
			is_randomized = excluded.is_randomized,
			is_current = 1,
			last_seen_at = excluded.last_seen_at`,
		userID, mac, ip, hostname, boolToInt(isRandomized), now, now,
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// --- Rates ---

func (s *Store) ListRates() ([]*Rate, error) {
	rows, err := s.DB.Query(`SELECT id, amount_php, duration_seconds, label, up_kbps, down_kbps, allow_pause FROM rates ORDER BY amount_php ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Rate
	for rows.Next() {
		var r Rate
		var ap int
		if err := rows.Scan(&r.ID, &r.AmountPHP, &r.DurationSeconds, &r.Label, &r.UpKbps, &r.DownKbps, &ap); err != nil {
			return nil, err
		}
		r.AllowPause = ap != 0
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertRate(r *Rate) error {
	if r.ID > 0 {
		_, err := s.DB.Exec(
			`UPDATE rates SET amount_php = ?, duration_seconds = ?, label = ?, up_kbps = ?, down_kbps = ?, allow_pause = ? WHERE id = ?`,
			r.AmountPHP, r.DurationSeconds, r.Label, r.UpKbps, r.DownKbps, boolToInt(r.AllowPause), r.ID,
		)
		return err
	}
	res, err := s.DB.Exec(
		`INSERT INTO rates(amount_php, duration_seconds, label, up_kbps, down_kbps, allow_pause) VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(amount_php) DO UPDATE SET duration_seconds=excluded.duration_seconds, label=excluded.label, up_kbps=excluded.up_kbps, down_kbps=excluded.down_kbps, allow_pause=excluded.allow_pause`,
		r.AmountPHP, r.DurationSeconds, r.Label, r.UpKbps, r.DownKbps, boolToInt(r.AllowPause),
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	r.ID = id
	return nil
}

func (s *Store) DeleteRate(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM rates WHERE id = ?`, id)
	return err
}

// --- Partners ---

func (s *Store) ListPartners() ([]*Partner, error) {
	rows, err := s.DB.Query(`SELECT id, name, share_pct, notes, created_at FROM partners ORDER BY LOWER(name) ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Partner
	for rows.Next() {
		var p Partner
		if err := rows.Scan(&p.ID, &p.Name, &p.SharePct, &p.Notes, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertPartner(p *Partner) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Notes = strings.TrimSpace(p.Notes)
	if p.Name == "" {
		return errors.New("partner name is required")
	}
	if p.SharePct < 0 {
		p.SharePct = 0
	}
	if p.SharePct > 100 {
		p.SharePct = 100
	}
	if p.ID > 0 {
		_, err := s.DB.Exec(
			`UPDATE partners SET name = ?, share_pct = ?, notes = ? WHERE id = ?`,
			p.Name, p.SharePct, p.Notes, p.ID,
		)
		return err
	}
	now := time.Now().UTC()
	res, err := s.DB.Exec(
		`INSERT INTO partners(name, share_pct, notes, created_at) VALUES(?, ?, ?, ?)`,
		p.Name, p.SharePct, p.Notes, now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	p.ID = id
	p.CreatedAt = now
	return nil
}

func (s *Store) DeletePartner(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM partners WHERE id = ?`, id)
	return err
}

// --- Vouchers & Batches ---

func (s *Store) CreateVouchers(count, durationSeconds, upKbps, downKbps int, prefix string) ([]*Voucher, error) {
	return s.CreateVouchersWithOptions(count, durationSeconds, 0, upKbps, downKbps, prefix, nil)
}

func (s *Store) CreateVouchersWithOptions(count, durationSeconds, amountPHP, upKbps, downKbps int, prefix string, partnerID *int64) ([]*Voucher, error) {
	_, vouchers, err := s.CreateVoucherBatch(count, durationSeconds, amountPHP, upKbps, downKbps, 6, prefix, partnerID)
	return vouchers, err
}

func randomVoucherCode(length int) string {
	const alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	b := make([]byte, length)
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil {
		return RandomHex((length + 1) / 2)[:length]
	}
	for i := 0; i < length; i++ {
		b[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	return string(b)
}

func (s *Store) CreateVoucherBatch(count, durationSeconds, amountPHP, upKbps, downKbps, codeLength int, prefix string, partnerID *int64) (*VoucherBatch, []*Voucher, error) {
	if count < 1 {
		count = 1
	}
	if amountPHP < 0 {
		amountPHP = 0
	}
	if codeLength <= 0 {
		codeLength = 6
	} else if codeLength < 4 {
		codeLength = 4
	} else if codeLength > 16 {
		codeLength = 16
	}
	var pID sql.NullInt64
	if partnerID != nil && *partnerID > 0 {
		pID = sql.NullInt64{Int64: *partnerID, Valid: true}
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := now.Format("2006-01-02 15:04:05")
	batchName := time.Now().Local().Format("2006-01-02 15:04:05")

	var partnerName string
	if pID.Valid {
		_ = tx.QueryRow(`SELECT name FROM partners WHERE id = ?`, pID.Int64).Scan(&partnerName)
	}

	bres, err := tx.Exec(
		`INSERT INTO voucher_batches(name, partner_id, duration_seconds, amount_php, prefix, created_at) VALUES(?, ?, ?, ?, ?, ?)`,
		batchName, pID, durationSeconds, amountPHP, prefix, nowStr,
	)
	if err != nil {
		return nil, nil, err
	}
	batchID, err := bres.LastInsertId()
	if err != nil {
		return nil, nil, err
	}

	var pidCopy *int64
	if pID.Valid {
		val := pID.Int64
		pidCopy = &val
	}

	var created []*Voucher
	upperPrefix := strings.ToUpper(prefix)
	for i := 0; i < count; i++ {
		var res sql.Result
		var code string
		for attempt := 0; attempt < 5; attempt++ {
			code = upperPrefix + randomVoucherCode(codeLength)
			res, err = tx.Exec(
				`INSERT INTO vouchers(batch_id, code, duration_seconds, amount_php, partner_id, up_kbps, down_kbps, created_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
				batchID, code, durationSeconds, amountPHP, pID, upKbps, downKbps, nowStr,
			)
			if err == nil {
				break
			}
		}
		if err != nil {
			return nil, nil, err
		}
		id, _ := res.LastInsertId()
		bid := batchID
		created = append(created, &Voucher{
			ID:              id,
			BatchID:         &bid,
			Code:            code,
			DurationSeconds: durationSeconds,
			AmountPHP:       amountPHP,
			PartnerID:       pidCopy,
			PartnerName:     partnerName,
			UpKbps:          upKbps,
			DownKbps:        downKbps,
			CreatedAt:       now,
		})
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	batch := &VoucherBatch{
		ID:              batchID,
		Name:            batchName,
		PartnerID:       pidCopy,
		PartnerName:     partnerName,
		DurationSeconds: durationSeconds,
		AmountPHP:       amountPHP,
		Prefix:          prefix,
		TotalCount:      len(created),
		UnusedCount:     len(created),
		RedeemedCount:   0,
		CreatedAt:       now,
	}
	return batch, created, nil
}

func (s *Store) ListVoucherBatches(partnerFilter string) ([]*VoucherBatch, error) {
	q := `SELECT b.id, b.name, b.partner_id, COALESCE(p.name, ''), b.duration_seconds, b.amount_php, b.prefix,
	             COUNT(v.id) AS total_cnt,
	             COALESCE(SUM(CASE WHEN v.id IS NOT NULL AND v.redeemed_by_user_id IS NULL THEN 1 ELSE 0 END), 0) AS unused_cnt,
	             COALESCE(SUM(CASE WHEN v.id IS NOT NULL AND v.redeemed_by_user_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS redeemed_cnt,
	             b.created_at
	      FROM voucher_batches b
	      LEFT JOIN partners p ON p.id = b.partner_id
	      LEFT JOIN vouchers v ON v.batch_id = b.id
	      WHERE 1=1`
	var args []any
	if partnerFilter == "owner" {
		q += ` AND b.partner_id IS NULL`
	} else if pid, err := strconv.ParseInt(partnerFilter, 10, 64); err == nil && pid > 0 {
		q += ` AND b.partner_id = ?`
		args = append(args, pid)
	}
	q += ` GROUP BY b.id ORDER BY b.id DESC`

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*VoucherBatch
	for rows.Next() {
		var b VoucherBatch
		var pid sql.NullInt64
		if err := rows.Scan(&b.ID, &b.Name, &pid, &b.PartnerName, &b.DurationSeconds, &b.AmountPHP, &b.Prefix, &b.TotalCount, &b.UnusedCount, &b.RedeemedCount, &b.CreatedAt); err != nil {
			return nil, err
		}
		if pid.Valid {
			val := pid.Int64
			b.PartnerID = &val
		}
		out = append(out, &b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Include legacy unbatched vouchers as a virtual file if any exist
	lq := `SELECT COUNT(*),
	              COALESCE(SUM(CASE WHEN redeemed_by_user_id IS NULL THEN 1 ELSE 0 END), 0),
	              COALESCE(SUM(CASE WHEN redeemed_by_user_id IS NOT NULL THEN 1 ELSE 0 END), 0),
	              COALESCE(MIN(duration_seconds), 0),
	              COALESCE(MIN(amount_php), 0)
	       FROM vouchers WHERE batch_id IS NULL`
	var lArgs []any
	if partnerFilter == "owner" {
		lq += ` AND partner_id IS NULL`
	} else if pid, err := strconv.ParseInt(partnerFilter, 10, 64); err == nil && pid > 0 {
		lq += ` AND partner_id = ?`
		lArgs = append(lArgs, pid)
	}
	var lTotal, lUnused, lRedeemed, lDur, lAmt int
	if err := s.DB.QueryRow(lq, lArgs...).Scan(&lTotal, &lUnused, &lRedeemed, &lDur, &lAmt); err == nil && lTotal > 0 {
		out = append(out, &VoucherBatch{
			ID:              0,
			Name:            "Legacy / Unbatched",
			DurationSeconds: lDur,
			AmountPHP:       lAmt,
			TotalCount:      lTotal,
			UnusedCount:     lUnused,
			RedeemedCount:   lRedeemed,
			CreatedAt:       time.Now().UTC(),
		})
	}
	return out, nil
}

func (s *Store) GetVoucherBatch(id int64) (*VoucherBatch, []*Voucher, error) {
	var b VoucherBatch
	if id == 0 {
		b = VoucherBatch{ID: 0, Name: "Legacy / Unbatched", CreatedAt: time.Now().UTC()}
	} else {
		var pid sql.NullInt64
		err := s.DB.QueryRow(`
			SELECT b.id, b.name, b.partner_id, COALESCE(p.name, ''), b.duration_seconds, b.amount_php, b.prefix, b.created_at
			FROM voucher_batches b
			LEFT JOIN partners p ON p.id = b.partner_id
			WHERE b.id = ?`, id).
			Scan(&b.ID, &b.Name, &pid, &b.PartnerName, &b.DurationSeconds, &b.AmountPHP, &b.Prefix, &b.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		if err != nil {
			return nil, nil, err
		}
		if pid.Valid {
			val := pid.Int64
			b.PartnerID = &val
		}
	}

	cond := "v.batch_id = ?"
	var args []any
	if id == 0 {
		cond = "v.batch_id IS NULL"
	} else {
		args = append(args, id)
	}
	rows, err := s.DB.Query(`
		SELECT v.id, v.batch_id, v.code, v.duration_seconds, v.amount_php, v.partner_id, COALESCE(p.name, ''),
		       v.up_kbps, v.down_kbps, v.redeemed_by_user_id, COALESCE(u.display_name, ''), v.redeemed_at, v.created_at
		FROM vouchers v
		LEFT JOIN partners p ON p.id = v.partner_id
		LEFT JOIN users u ON u.id = v.redeemed_by_user_id
		WHERE `+cond+`
		ORDER BY v.id ASC`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var list []*Voucher
	for rows.Next() {
		v, err := scanVoucherRow(rows)
		if err != nil {
			return nil, nil, err
		}
		list = append(list, v)
		b.TotalCount++
		if v.RedeemedAt != nil {
			b.RedeemedCount++
		} else {
			b.UnusedCount++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if id == 0 && len(list) == 0 {
		return nil, nil, ErrNotFound
	}
	if id == 0 && len(list) > 0 {
		b.DurationSeconds = list[0].DurationSeconds
		b.AmountPHP = list[0].AmountPHP
	}
	return &b, list, nil
}

func (s *Store) DeleteVoucherBatch(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if id == 0 {
		if _, err := tx.Exec(`DELETE FROM vouchers WHERE batch_id IS NULL`); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err := tx.Exec(`DELETE FROM vouchers WHERE batch_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM voucher_batches WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func scanVoucherRow(scanner interface{ Scan(...any) error }) (*Voucher, error) {
	var v Voucher
	var bid, pid, uid sql.NullInt64
	var rat sql.NullTime
	if err := scanner.Scan(&v.ID, &bid, &v.Code, &v.DurationSeconds, &v.AmountPHP, &pid, &v.PartnerName, &v.UpKbps, &v.DownKbps, &uid, &v.RedeemedByName, &rat, &v.CreatedAt); err != nil {
		return nil, err
	}
	if bid.Valid {
		val := bid.Int64
		v.BatchID = &val
	}
	if pid.Valid {
		val := pid.Int64
		v.PartnerID = &val
	}
	if uid.Valid {
		val := uid.Int64
		v.RedeemedByUserID = &val
	}
	if rat.Valid {
		t := rat.Time
		v.RedeemedAt = &t
	}
	return &v, nil
}

func (s *Store) ListVouchers() ([]*Voucher, error) {
	rows, err := s.DB.Query(`
		SELECT v.id, v.batch_id, v.code, v.duration_seconds, v.amount_php, v.partner_id, COALESCE(p.name, ''),
		       v.up_kbps, v.down_kbps, v.redeemed_by_user_id, COALESCE(u.display_name, ''), v.redeemed_at, v.created_at
		FROM vouchers v
		LEFT JOIN partners p ON p.id = v.partner_id
		LEFT JOIN users u ON u.id = v.redeemed_by_user_id
		ORDER BY v.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Voucher
	for rows.Next() {
		v, err := scanVoucherRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) RedeemVoucher(code string, userID int64) (*Voucher, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var v Voucher
	var pid, uid sql.NullInt64
	err = tx.QueryRow(
		`SELECT v.id, v.code, v.duration_seconds, v.amount_php, v.partner_id, COALESCE(p.name, ''), v.up_kbps, v.down_kbps, v.redeemed_by_user_id
		 FROM vouchers v
		 LEFT JOIN partners p ON p.id = v.partner_id
		 WHERE v.code = ?`,
		code,
	).Scan(&v.ID, &v.Code, &v.DurationSeconds, &v.AmountPHP, &pid, &v.PartnerName, &v.UpKbps, &v.DownKbps, &uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if pid.Valid {
		val := pid.Int64
		v.PartnerID = &val
	}
	if uid.Valid {
		return nil, errors.New("voucher already redeemed")
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(`UPDATE vouchers SET redeemed_by_user_id = ?, redeemed_at = ? WHERE id = ?`, userID, now, v.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	v.RedeemedByUserID = &userID
	v.RedeemedAt = &now
	return &v, nil
}

func (s *Store) DeleteVoucher(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM vouchers WHERE id = ?`, id)
	return err
}

// --- Subvendos ---

func scanSubvendo(scanner interface{ Scan(...any) error }) (*Subvendo, error) {
	var sv Subvendo
	var pid sql.NullInt64
	var en int
	var ls sql.NullTime
	if err := scanner.Scan(&sv.ID, &sv.Name, &sv.Code, &sv.Secret, &sv.Location, &pid, &sv.PartnerName, &en, &sv.LastIP, &ls, &sv.FirmwareVersion, &sv.RSSI); err != nil {
		return nil, err
	}
	if pid.Valid {
		val := pid.Int64
		sv.PartnerID = &val
	}
	sv.Enabled = en != 0
	if ls.Valid {
		t := ls.Time
		sv.LastSeenAt = &t
	}
	return &sv, nil
}

func (s *Store) ListSubvendos() ([]*Subvendo, error) {
	rows, err := s.DB.Query(`
		SELECT sv.id, sv.name, sv.code, sv.secret, sv.location, sv.partner_id, COALESCE(p.name, ''), sv.enabled, sv.last_ip, sv.last_seen_at, sv.firmware_version, sv.rssi
		FROM subvendos sv
		LEFT JOIN partners p ON p.id = sv.partner_id
		ORDER BY sv.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Subvendo
	for rows.Next() {
		sv, err := scanSubvendo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sv)
	}
	return out, rows.Err()
}

func (s *Store) GetSubvendoByCode(code string) (*Subvendo, error) {
	sv, err := scanSubvendo(s.DB.QueryRow(`
		SELECT sv.id, sv.name, sv.code, sv.secret, sv.location, sv.partner_id, COALESCE(p.name, ''), sv.enabled, sv.last_ip, sv.last_seen_at, sv.firmware_version, sv.rssi
		FROM subvendos sv
		LEFT JOIN partners p ON p.id = sv.partner_id
		WHERE sv.code = ?`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sv, err
}

func (s *Store) GetSubvendoByID(id int64) (*Subvendo, error) {
	sv, err := scanSubvendo(s.DB.QueryRow(`
		SELECT sv.id, sv.name, sv.code, sv.secret, sv.location, sv.partner_id, COALESCE(p.name, ''), sv.enabled, sv.last_ip, sv.last_seen_at, sv.firmware_version, sv.rssi
		FROM subvendos sv
		LEFT JOIN partners p ON p.id = sv.partner_id
		WHERE sv.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sv, err
}

func (s *Store) UpsertSubvendo(sv *Subvendo) error {
	if sv.Secret == "" && sv.ID == 0 {
		sv.Secret = RandomHex(16)
	}
	sv.PartnerID = nil
	sv.PartnerName = ""
	if sv.ID > 0 {
		if sv.Secret != "" {
			_, err := s.DB.Exec(
				`UPDATE subvendos SET name = ?, code = ?, secret = ?, location = ?, partner_id = NULL, enabled = ? WHERE id = ?`,
				sv.Name, sv.Code, sv.Secret, sv.Location, boolToInt(sv.Enabled), sv.ID,
			)
			return err
		}
		_, err := s.DB.Exec(
			`UPDATE subvendos SET name = ?, code = ?, location = ?, partner_id = NULL, enabled = ? WHERE id = ?`,
			sv.Name, sv.Code, sv.Location, boolToInt(sv.Enabled), sv.ID,
		)
		return err
	}
	if sv.Secret == "" {
		sv.Secret = RandomHex(16)
	}
	res, err := s.DB.Exec(
		`INSERT INTO subvendos(name, code, secret, location, partner_id, enabled) VALUES(?, ?, ?, ?, NULL, ?)`,
		sv.Name, sv.Code, sv.Secret, sv.Location, boolToInt(sv.Enabled),
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	sv.ID = id
	return nil
}

func (s *Store) UpdateSubvendoTelemetry(code, ip, fw string, rssi int) error {
	_, err := s.DB.Exec(
		`UPDATE subvendos SET last_ip = ?, firmware_version = ?, rssi = ?, last_seen_at = ? WHERE code = ?`,
		ip, fw, rssi, time.Now().UTC(), code,
	)
	return err
}

func (s *Store) DeleteSubvendo(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM subvendos WHERE id = ?`, id)
	return err
}

// --- User Activity Logs ---

type UserLogFilter struct {
	Query     string
	EventType string
	UserID    int64
	Days      int
	SortBy    string // "time" (default) | "user"
	Limit     int
	Offset    int
}

func (s *Store) RecordUserLog(l *UserLog) error {
	now := time.Now().UTC().Truncate(time.Second)
	nowStr := now.Format("2006-01-02 15:04:05")
	var svID, pID sql.NullInt64
	if l.SubvendoID != nil && *l.SubvendoID > 0 {
		svID = sql.NullInt64{Int64: *l.SubvendoID, Valid: true}
	}
	if l.PartnerID != nil && *l.PartnerID > 0 {
		pID = sql.NullInt64{Int64: *l.PartnerID, Valid: true}
	}
	res, err := s.DB.Exec(
		`INSERT INTO user_logs(user_id, event_type, source, subvendo_id, partner_id, amount_php, seconds_delta, ip_address, mac_address, detail, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.UserID, l.EventType, l.Source, svID, pID, l.AmountPHP, l.SecondsDelta, l.IPAddress, NormalizeMAC(l.MACAddress), l.Detail, nowStr,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	l.ID = id
	l.CreatedAt = now
	return nil
}

func (s *Store) RecordLoginIfNotRecent(userID int64, ip, mac, detail string, within time.Duration) error {
	mac = NormalizeMAC(mac)
	var lastIP, lastMAC string
	var lastTime time.Time
	err := s.DB.QueryRow(
		`SELECT ip_address, mac_address, created_at FROM user_logs WHERE user_id = ? AND event_type = 'login' ORDER BY id DESC LIMIT 1`,
		userID,
	).Scan(&lastIP, &lastMAC, &lastTime)
	if err == nil && lastIP == ip && lastMAC == mac && time.Since(lastTime) < within {
		return nil
	}
	return s.RecordUserLog(&UserLog{
		UserID:     userID,
		EventType:  "login",
		Source:     "portal",
		IPAddress:  ip,
		MACAddress: mac,
		Detail:     detail,
	})
}

func buildUserLogWhere(f UserLogFilter) (string, []any) {
	where := ` FROM user_logs l
	      LEFT JOIN users u ON u.id = l.user_id
	      LEFT JOIN subvendos sv ON sv.id = l.subvendo_id
	      LEFT JOIN partners p ON p.id = l.partner_id
	      WHERE 1=1`
	var args []any
	if f.UserID > 0 {
		where += ` AND l.user_id = ?`
		args = append(args, f.UserID)
	}
	if f.Days > 0 {
		where += ` AND date(substr(l.created_at, 1, 19), 'localtime') >= date('now', 'localtime', ?)`
		args = append(args, fmt.Sprintf("-%d days", f.Days-1))
	}
	switch strings.TrimSpace(f.EventType) {
	case "", "all":
	case "pause_resume":
		where += ` AND l.event_type IN ('pause', 'resume')`
	case "admin":
		where += ` AND l.event_type IN ('admin_time', 'ban', 'unban', 'merge')`
	default:
		where += ` AND l.event_type = ?`
		args = append(args, strings.TrimSpace(f.EventType))
	}
	if search := strings.TrimSpace(f.Query); search != "" {
		like := "%" + search + "%"
		where += ` AND (u.public_id LIKE ? OR u.display_name LIKE ? OR u.device_model LIKE ? OR u.dhcp_hostname LIKE ? OR l.ip_address LIKE ? OR l.mac_address LIKE ? OR l.detail LIKE ? OR sv.code LIKE ? OR p.name LIKE ?)`
		args = append(args, like, like, like, like, like, like, like, like, like)
	}
	return where, args
}

func (s *Store) ListUserLogs(f UserLogFilter) ([]*UserLog, error) {
	if f.Limit <= 0 {
		f.Limit = 250
	}
	logs, _, err := s.ListUserLogsPage(f)
	return logs, err
}

func (s *Store) ListUserLogsPage(f UserLogFilter) ([]*UserLog, int, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 25
	} else if limit > 1000 {
		limit = 1000
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	whereClause, args := buildUserLogWhere(f)
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*)`+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := `SELECT l.id, l.user_id, COALESCE(u.public_id, ''), COALESCE(u.display_name, ''), COALESCE(u.device_model, u.dhcp_hostname, ''),
	             l.event_type, l.source, l.subvendo_id, COALESCE(sv.code, ''),
	             l.partner_id, COALESCE(p.name, ''), l.amount_php, l.seconds_delta,
	             l.ip_address, l.mac_address, l.detail, l.created_at` + whereClause
	if f.SortBy == "user" {
		q += ` ORDER BY LOWER(COALESCE(u.display_name, '')) ASC, l.user_id ASC, l.id DESC`
	} else {
		q += ` ORDER BY l.id DESC`
	}
	q += ` LIMIT ? OFFSET ?`
	queryArgs := append(append([]any(nil), args...), limit, offset)

	rows, err := s.DB.Query(q, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*UserLog
	for rows.Next() {
		var l UserLog
		var svID, pID sql.NullInt64
		if err := rows.Scan(
			&l.ID, &l.UserID, &l.UserPublicID, &l.UserName, &l.DeviceModel,
			&l.EventType, &l.Source, &svID, &l.SubvendoCode,
			&pID, &l.PartnerName, &l.AmountPHP, &l.SecondsDelta,
			&l.IPAddress, &l.MACAddress, &l.Detail, &l.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		if svID.Valid {
			v := svID.Int64
			l.SubvendoID = &v
		}
		if pID.Valid {
			v := pID.Int64
			l.PartnerID = &v
		}
		out = append(out, &l)
	}
	return out, total, rows.Err()
}

// --- Transactions & Stats ---

func (s *Store) RecordTransaction(tx *Transaction) error {
	now := time.Now().UTC().Truncate(time.Second)
	nowStr := now.Format("2006-01-02 15:04:05")
	var svID, pID sql.NullInt64
	if tx.SubvendoID != nil && *tx.SubvendoID > 0 {
		svID = sql.NullInt64{Int64: *tx.SubvendoID, Valid: true}
	}
	if tx.PartnerID != nil && *tx.PartnerID > 0 {
		pID = sql.NullInt64{Int64: *tx.PartnerID, Valid: true}
	}
	res, err := s.DB.Exec(
		`INSERT INTO transactions(user_id, subvendo_id, partner_id, type, amount_php, seconds_delta, note, created_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		tx.UserID, svID, pID, tx.Type, tx.AmountPHP, tx.SecondsDelta, tx.Note, nowStr,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	tx.ID = id
	tx.CreatedAt = now
	return nil
}

func (s *Store) ListTransactions(limit int, subvendoCode, txType string) ([]*Transaction, error) {
	return s.ListTransactionsFiltered(limit, subvendoCode, txType, "", "", 0, false)
}

func (s *Store) ListTransactionsFiltered(limit int, subvendoCode, txType, partnerFilter, dateStr string, days int, salesOnly bool) ([]*Transaction, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT t.id, t.user_id, COALESCE(u.display_name, ''), t.subvendo_id, COALESCE(sv.code, ''), t.partner_id, COALESCE(p.name, ''), t.type, t.amount_php, t.seconds_delta, t.note, t.created_at
		  FROM transactions t
		  LEFT JOIN users u ON u.id = t.user_id
		  LEFT JOIN subvendos sv ON sv.id = t.subvendo_id
		  LEFT JOIN partners p ON p.id = t.partner_id
		  WHERE 1=1`
	var args []any
	if salesOnly {
		q += ` AND t.type IN ('coin', 'voucher')`
	}
	if subvendoCode == "direct" {
		q += ` AND t.subvendo_id IS NULL`
	} else if subvendoCode != "" {
		q += ` AND sv.code = ?`
		args = append(args, subvendoCode)
	}
	if txType != "" {
		q += ` AND t.type = ?`
		args = append(args, txType)
	}
	if partnerFilter == "owner" {
		q += ` AND t.partner_id IS NULL`
	} else if pid, err := strconv.ParseInt(partnerFilter, 10, 64); err == nil && pid > 0 {
		q += ` AND t.partner_id = ?`
		args = append(args, pid)
	}
	if dateStr != "" {
		q += ` AND date(substr(t.created_at, 1, 19), 'localtime') = ?`
		args = append(args, dateStr)
	} else if days > 0 {
		q += ` AND date(substr(t.created_at, 1, 19), 'localtime') >= date('now', 'localtime', ?)`
		args = append(args, fmt.Sprintf("-%d days", days-1))
	}
	q += ` ORDER BY t.id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Transaction
	for rows.Next() {
		var t Transaction
		var svID, pID sql.NullInt64
		if err := rows.Scan(&t.ID, &t.UserID, &t.UserName, &svID, &t.SubvendoCode, &pID, &t.PartnerName, &t.Type, &t.AmountPHP, &t.SecondsDelta, &t.Note, &t.CreatedAt); err != nil {
			return nil, err
		}
		if svID.Valid {
			v := svID.Int64
			t.SubvendoID = &v
		}
		if pID.Valid {
			v := pID.Int64
			t.PartnerID = &v
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

func (s *Store) ListDailySalesByPartner(days int, partnerFilter, sourceFilter string) ([]*DailyPartnerSales, error) {
	q := `SELECT date(substr(t.created_at, 1, 19), 'localtime') AS sale_date,
	             t.partner_id,
	             COALESCE(p.name, 'Owner / Direct') AS partner_name,
	             COALESCE(p.share_pct, 0) AS share_pct,
	             COALESCE(SUM(CASE WHEN t.type = 'coin' THEN t.amount_php ELSE 0 END), 0) AS coin_php,
	             COALESCE(SUM(CASE WHEN t.type = 'coin' THEN 1 ELSE 0 END), 0) AS coin_cnt,
	             COALESCE(SUM(CASE WHEN t.type = 'voucher' THEN t.amount_php ELSE 0 END), 0) AS voucher_php,
	             COALESCE(SUM(CASE WHEN t.type = 'voucher' THEN 1 ELSE 0 END), 0) AS voucher_cnt,
	             COALESCE(SUM(t.amount_php), 0) AS total_php
	      FROM transactions t
	      LEFT JOIN partners p ON p.id = t.partner_id
	      WHERE t.type IN ('coin', 'voucher')`
	var args []any
	if sourceFilter == "coin" || sourceFilter == "voucher" {
		q += ` AND t.type = ?`
		args = append(args, sourceFilter)
	}
	if days > 0 {
		q += ` AND date(substr(t.created_at, 1, 19), 'localtime') >= date('now', 'localtime', ?)`
		args = append(args, fmt.Sprintf("-%d days", days-1))
	}
	if partnerFilter == "owner" {
		q += ` AND t.partner_id IS NULL`
	} else if pid, err := strconv.ParseInt(partnerFilter, 10, 64); err == nil && pid > 0 {
		q += ` AND t.partner_id = ?`
		args = append(args, pid)
	}
	q += ` GROUP BY sale_date, t.partner_id
	       ORDER BY sale_date DESC, total_php DESC, partner_name ASC`

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DailyPartnerSales
	for rows.Next() {
		var row DailyPartnerSales
		var pid sql.NullInt64
		if err := rows.Scan(
			&row.Date, &pid, &row.PartnerName, &row.SharePct,
			&row.CoinPHP, &row.CoinCount, &row.VoucherPHP, &row.VoucherCount, &row.TotalPHP,
		); err != nil {
			return nil, err
		}
		if pid.Valid {
			v := pid.Int64
			row.PartnerID = &v
		}
		if row.SharePct > 0 {
			row.PartnerSharePHP = math.Round(float64(row.TotalPHP)*float64(row.SharePct)) / 100
		}
		row.OwnerNetPHP = math.Round((float64(row.TotalPHP)-row.PartnerSharePHP)*100) / 100
		out = append(out, &row)
	}
	return out, rows.Err()
}

func (s *Store) ListSalesCards(days int) ([]*SalesCard, error) {
	if days <= 0 {
		days = 14
	}
	if days > 90 {
		days = 90
	}

	nowLocal := time.Now().Local()
	todayStr := nowLocal.Format("2006-01-02")
	dates := make([]string, days)
	for i := 0; i < days; i++ {
		dates[i] = nowLocal.AddDate(0, 0, -(days-1)+i).Format("2006-01-02")
	}
	startDate := dates[0]

	type agg struct {
		amt int
		cnt int
	}

	// Query coinslot (sub-vendo) daily totals
	coinMap := make(map[int64]map[string]agg)
	coinRows, err := s.DB.Query(`
		SELECT date(substr(created_at, 1, 19), 'localtime') AS d,
		       COALESCE(subvendo_id, 0) AS sv_id,
		       COALESCE(SUM(amount_php), 0) AS amt,
		       COUNT(*) AS cnt
		FROM transactions
		WHERE type = 'coin'
		  AND date(substr(created_at, 1, 19), 'localtime') >= ?
		GROUP BY d, sv_id`, startDate)
	if err != nil {
		return nil, err
	}
	for coinRows.Next() {
		var d string
		var svID int64
		var a agg
		if err := coinRows.Scan(&d, &svID, &a.amt, &a.cnt); err != nil {
			coinRows.Close()
			return nil, err
		}
		if coinMap[svID] == nil {
			coinMap[svID] = make(map[string]agg)
		}
		coinMap[svID][d] = a
	}
	coinRows.Close()
	if err := coinRows.Err(); err != nil {
		return nil, err
	}

	// Query partner voucher daily totals
	voucherMap := make(map[int64]map[string]agg)
	vRows, err := s.DB.Query(`
		SELECT date(substr(created_at, 1, 19), 'localtime') AS d,
		       COALESCE(partner_id, 0) AS p_id,
		       COALESCE(SUM(amount_php), 0) AS amt,
		       COUNT(*) AS cnt
		FROM transactions
		WHERE type = 'voucher'
		  AND date(substr(created_at, 1, 19), 'localtime') >= ?
		GROUP BY d, p_id`, startDate)
	if err != nil {
		return nil, err
	}
	for vRows.Next() {
		var d string
		var pID int64
		var a agg
		if err := vRows.Scan(&d, &pID, &a.amt, &a.cnt); err != nil {
			vRows.Close()
			return nil, err
		}
		if voucherMap[pID] == nil {
			voucherMap[pID] = make(map[string]agg)
		}
		voucherMap[pID][d] = a
	}
	vRows.Close()
	if err := vRows.Err(); err != nil {
		return nil, err
	}

	buildCard := func(key, kind string, id int64, code, title, subtitle string, sharePct int, dayData map[string]agg) *SalesCard {
		card := &SalesCard{
			Key:      key,
			Kind:     kind,
			ID:       id,
			Code:     code,
			Title:    title,
			Subtitle: subtitle,
			SharePct: sharePct,
			Series:   make([]SalesDayPoint, len(dates)),
		}
		for i, d := range dates {
			a := dayData[d]
			card.Series[i] = SalesDayPoint{Date: d, AmountPHP: a.amt, Count: a.cnt}
			card.TotalPHP += a.amt
			card.TxCount += a.cnt
			if d == todayStr {
				card.TodayPHP = a.amt
			}
		}
		if sharePct > 0 {
			card.PartnerSharePHP = math.Round(float64(card.TotalPHP)*float64(sharePct)) / 100
		}
		card.OwnerNetPHP = math.Round((float64(card.TotalPHP)-card.PartnerSharePHP)*100) / 100
		return card
	}

	var cards []*SalesCard

	vendos, err := s.ListSubvendos()
	if err != nil {
		return nil, err
	}
	for _, sv := range vendos {
		sub := sv.Code
		if sv.Location != "" {
			sub += " • " + sv.Location
		}
		cards = append(cards, buildCard(
			fmt.Sprintf("coinslot:%d", sv.ID), "coinslot", sv.ID, sv.Code, sv.Name, sub, 0, coinMap[sv.ID],
		))
	}
	if len(coinMap[0]) > 0 {
		cards = append(cards, buildCard(
			"coinslot:direct", "coinslot", 0, "direct", "Direct Coinslot", "Portal / Unassigned", 0, coinMap[0],
		))
	}

	partners, err := s.ListPartners()
	if err != nil {
		return nil, err
	}
	for _, p := range partners {
		sub := "Voucher Partner"
		if p.SharePct > 0 {
			sub = fmt.Sprintf("Partner • %d%% share", p.SharePct)
		}
		cards = append(cards, buildCard(
			fmt.Sprintf("partner:%d", p.ID), "partner", p.ID, "", p.Name, sub, p.SharePct, voucherMap[p.ID],
		))
	}
	if len(voucherMap[0]) > 0 {
		cards = append(cards, buildCard(
			"partner:owner", "partner", 0, "owner", "Owner / Direct Vouchers", "Direct issue", 0, voucherMap[0],
		))
	}

	return cards, nil
}

func (s *Store) GetStats(onlineVendos int) (*StatsSummary, error) {
	var st StatsSummary
	st.OnlineVendos = onlineVendos
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE status = 'active'`).Scan(&st.ActiveUsers)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE status = 'paused'`).Scan(&st.PausedUsers)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&st.TotalUsers)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(amount_php), 0) FROM transactions WHERE date(substr(created_at, 1, 19), 'localtime') = date('now', 'localtime')`).Scan(&st.TodaySalesPHP)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(amount_php), 0) FROM transactions`).Scan(&st.TotalSalesPHP)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM subvendos`).Scan(&st.TotalVendos)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM vouchers WHERE redeemed_by_user_id IS NULL`).Scan(&st.UnusedVouchers)
	return &st, nil
}
