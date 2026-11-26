package db

import "time"

type User struct {
	ID               int64     `json:"id"`
	DisplayName      string    `json:"display_name"`
	DeviceToken      string    `json:"device_token"`
	FPHash           string    `json:"fp_hash"`
	DeviceModel      string    `json:"device_model"`
	DHCPHostname     string    `json:"dhcp_hostname"`
	RemainingSeconds int       `json:"remaining_seconds"`
	Status           string    `json:"status"` // idle | active | paused | banned
	IsVIP            bool      `json:"is_vip"`
	MultiDevice      bool      `json:"multi_device"`
	UpKbps           int       `json:"up_kbps"`
	DownKbps         int       `json:"down_kbps"`
	TotalSpentPHP    int       `json:"total_spent_php"`
	Notes            string    `json:"notes"`
	CreatedAt        time.Time `json:"created_at"`
	LastSeenAt       time.Time `json:"last_seen_at"`

	// Derived fields for admin UI convenience
	CurrentMAC  string `json:"current_mac,omitempty"`
	CurrentIP   string `json:"current_ip,omitempty"`
	MACCount    int    `json:"mac_count,omitempty"`
}

type DeviceBinding struct {
	ID           int64     `json:"id"`
	UserID       int64     `json:"user_id"`
	MACAddress   string    `json:"mac_address"`
	IPAddress    string    `json:"ip_address"`
	Hostname     string    `json:"hostname"`
	IsRandomized bool      `json:"is_randomized"`
	IsCurrent    bool      `json:"is_current"`
	FirstSeenAt  time.Time `json:"first_seen_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
}

type Rate struct {
	ID              int64  `json:"id"`
	AmountPHP       int    `json:"amount_php"`
	DurationSeconds int    `json:"duration_seconds"`
	Label           string `json:"label"`
	UpKbps          int    `json:"up_kbps"`
	DownKbps        int    `json:"down_kbps"`
	AllowPause      bool   `json:"allow_pause"`
}

type Voucher struct {
	ID               int64      `json:"id"`
	Code             string     `json:"code"`
	DurationSeconds  int        `json:"duration_seconds"`
	UpKbps           int        `json:"up_kbps"`
	DownKbps         int        `json:"down_kbps"`
	RedeemedByUserID *int64     `json:"redeemed_by_user_id"`
	RedeemedAt       *time.Time `json:"redeemed_at"`
	CreatedAt        time.Time  `json:"created_at"`
}

type Subvendo struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Code            string     `json:"code"`
	Secret          string     `json:"secret"`
	Location        string     `json:"location"`
	Enabled         bool       `json:"enabled"`
	LastIP          string     `json:"last_ip"`
	LastSeenAt      *time.Time `json:"last_seen_at"`
	FirmwareVersion string     `json:"firmware_version"`
	RSSI            int        `json:"rssi"`
	Online          bool       `json:"online,omitempty"`
}

type Transaction struct {
	ID           int64     `json:"id"`
	UserID       int64     `json:"user_id"`
	UserName     string    `json:"user_name,omitempty"`
	SubvendoID   *int64    `json:"subvendo_id"`
	SubvendoCode string    `json:"subvendo_code,omitempty"`
	Type         string    `json:"type"` // coin | voucher | admin_grant | admin_deduct
	AmountPHP    int       `json:"amount_php"`
	SecondsDelta int       `json:"seconds_delta"`
	Note         string    `json:"note"`
	CreatedAt    time.Time `json:"created_at"`
}

type StatsSummary struct {
	ActiveUsers    int `json:"active_users"`
	PausedUsers    int `json:"paused_users"`
	TotalUsers     int `json:"total_users"`
	TodaySalesPHP  int `json:"today_sales_php"`
	TotalSalesPHP  int `json:"total_sales_php"`
	OnlineVendos   int `json:"online_vendos"`
	TotalVendos    int `json:"total_vendos"`
	UnusedVouchers int `json:"unused_vouchers"`
}
