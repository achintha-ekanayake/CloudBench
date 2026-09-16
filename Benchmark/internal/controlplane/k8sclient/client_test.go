package k8sclient

import (
	"path/filepath"
	"testing"
)

// TestLoadConfig_MissingKubeconfig covers the I/O matrix's "unreachable
// cluster" edge case as it applies to config loading: an explicit
// kubeconfig path that doesn't exist must produce a clear, named error
// rather than a panic or a silently empty config.
func TestLoadConfig_MissingKubeconfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.kubeconfig")

	_, err := LoadConfig(missing)
	if err == nil {
		t.Fatal("LoadConfig() error = nil, want non-nil for a missing kubeconfig file")
	}
}
