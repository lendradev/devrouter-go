package dashboard

import (
	"context"
	"os"
	"testing"
	"time"

	"9router/proxy/internal/db"
)

// TestExportDatabaseTiming measures how long the backup export takes against
// a copy of a real database, and how big the payload is.
//
// The database path is taken from the BENCH_DB environment variable and the
// test is skipped when it is unset, so it never runs against the live
// instance by accident. The file is copied to a temp directory first:
// OpenDatabase writes to the file it opens (the WAL pragma rewrites the
// header), so the benchmark must not point at the operator's live database.
func TestExportDatabaseTiming(t *testing.T) {
	src := os.Getenv("BENCH_DB")
	if src == "" {
		t.Skip("set BENCH_DB to a database file to benchmark the export")
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("no benchmark database at %s: %v", src, err)
	}
	tmp := t.TempDir() + "/bench.sqlite"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		t.Fatalf("copy benchmark db: %v", err)
	}
	database, err := db.OpenDatabase(tmp)
	if err != nil {
		t.Fatalf("open benchmark db: %v", err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	h := NewDashboardHandler(repo)

	start := time.Now()
	payload, err := h.exportDatabase(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("export failed: %v", err)
	}
	t.Logf("export took %s", elapsed)
	t.Logf("combos=%d apiKeys=%d providerNodes=%d providerConnections=%d kvAliases=%d customModels=%d",
		len(payload.Combos), len(payload.APIKeys), len(payload.ProviderNodes),
		len(payload.ProviderConnections), len(payload.ModelAliases), len(payload.CustomModels))
}
