package database

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func sqlitePragmasOf(t *testing.T, dsn string) []string {
	t.Helper()

	query := ""
	if idx := strings.Index(dsn, "?"); idx >= 0 {
		query = dsn[idx+1:]
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatalf("parse driver dsn query %q: %v", query, err)
	}
	return values["_pragma"]
}

func TestBuildSQLiteConnectionInfoAppliesConcurrencyPragmas(t *testing.T) {
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "sublink.db")

	info, err := buildSQLiteConnectionInfo(dsn)
	if err != nil {
		t.Fatalf("build sqlite connection info: %v", err)
	}

	pragmas := sqlitePragmasOf(t, info.RedactedDSN)
	for _, want := range []string{
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"cache_size(-64000)",
	} {
		found := false
		for _, pragma := range pragmas {
			if pragma == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing pragma %q in %v", want, pragmas)
		}
	}

	// mattn 风格的参数会被 glebarez 驱动静默忽略，不能留在最终 DSN 里。
	for _, unwanted := range []string{"_busy_timeout", "_journal_mode", "_synchronous", "_cache_size"} {
		if strings.Contains(info.RedactedDSN, unwanted) {
			t.Fatalf("driver dsn still contains ignored param %q: %s", unwanted, info.RedactedDSN)
		}
	}

	// 真正打开连接，确认 PRAGMA 落到每条连接上。
	db, err := gorm.Open(info.Dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	var busyTimeout int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&busyTimeout).Error; err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout=%d, want 5000", busyTimeout)
	}
	var journalMode string
	if err := db.Raw("PRAGMA journal_mode").Scan(&journalMode).Error; err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode=%q, want wal", journalMode)
	}
}

func TestBuildSQLiteConnectionInfoKeepsExplicitPragma(t *testing.T) {
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "custom.db") + "?_pragma=busy_timeout(9000)"

	info, err := buildSQLiteConnectionInfo(dsn)
	if err != nil {
		t.Fatalf("build sqlite connection info: %v", err)
	}

	busyTimeouts := 0
	for _, pragma := range sqlitePragmasOf(t, info.RedactedDSN) {
		if strings.HasPrefix(pragma, "busy_timeout(") {
			busyTimeouts++
			if pragma != "busy_timeout(9000)" {
				t.Fatalf("busy_timeout pragma=%q, want caller value", pragma)
			}
		}
	}
	if busyTimeouts != 1 {
		t.Fatalf("busy_timeout pragma count=%d, want 1", busyTimeouts)
	}
}

func TestBuildConnectionInfoLeavesOtherDialectsAlone(t *testing.T) {
	cases := []struct {
		name string
		dsn  string
	}{
		{name: "mysql", dsn: "mysql://localhost:3306/sublink"},
		{name: "postgres", dsn: "postgres://localhost:5432/sublink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := buildConnectionInfo(tc.dsn)
			if err != nil {
				t.Fatalf("build connection info: %v", err)
			}
			if info.Dialect != tc.name {
				t.Fatalf("dialect=%q, want %q", info.Dialect, tc.name)
			}
			if strings.Contains(info.RedactedDSN, "_pragma") {
				t.Fatalf("%s dsn was rewritten with sqlite pragmas: %s", tc.name, info.RedactedDSN)
			}
		})
	}
}
