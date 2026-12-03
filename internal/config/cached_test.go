package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// resetCached clears the process-wide cache so a test can observe a fresh
// load. The cache is a sync.Once, and a test that has to see the .env file
// read needs the load to happen after the file is in place.
func resetCached(t *testing.T) {
	t.Helper()
	cachedConfigOnce = sync.Once{}
	cachedConfig = nil
	t.Cleanup(func() {
		cachedConfigOnce = sync.Once{}
		cachedConfig = nil
	})
}

// Cached() exists so the request path stops re-reading the .env file off disk
// on every request: auth.Secret() reads the JWT secret through it, and the
// backup download read it twice. The configuration cannot change under a
// running server, so the first read is the only one that is needed.
func TestCached_LoadsOnceAndReusesTheResult(t *testing.T) {
	resetCached(t)
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("JWT_SECRET", "cached-secret-value")

	// The property that matters: two calls return the same pointer, so the
	// second one did not reload the configuration.
	first := Cached()
	second := Cached()
	if first != second {
		t.Error("Cached() must return the same config on every call")
	}
	if first == nil {
		t.Fatal("Cached() must not return nil")
	}
}

// A .env file is the configuration source that made the reload expensive: it
// is read off disk on every LoadConfig(). The cached value has to be the one
// that was read from it.
func TestCached_ReadsTheEnvFileOnce(t *testing.T) {
	resetCached(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("JWT_SECRET=from-the-env-file\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Setenv("DATA_DIR", dir)
	// The environment wins over the file, so the variable has to be gone for
	// the file to be what is read.
	t.Setenv("JWT_SECRET", "")
	os.Unsetenv("JWT_SECRET")
	// The env file is only read from the working directory or next to the
	// binary, so the test runs with it as the working directory.
	t.Chdir(dir)

	cfg := Cached()
	if cfg.JWTSecret != "from-the-env-file" {
		t.Errorf("Cached() must read the .env file, got secret %q", cfg.JWTSecret)
	}
}
