package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jetkvm/kvm/internal/supervisor"
)

func TestSupervisorRestartsAfterFactoryReset(t *testing.T) {
	// Run this test as the application child. Only the first child requests
	// a restart. The second exits normally.
	const marker = "JETKVM_TEST_RESET_STARTS"
	if path := os.Getenv(marker); path != "" {
		require.NotEmpty(t, os.Getenv(supervisor.EnvChildID))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, append(data, 'x'), 0o600))
		if len(data) == 0 {
			os.Exit(supervisor.ExitRestartAfterReset)
		}
		return
	}

	starts := filepath.Join(t.TempDir(), "starts")
	require.NoError(t, os.WriteFile(starts, nil, 0o600))
	t.Setenv(marker, starts)
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })
	os.Args = []string{os.Args[0], "-test.run=^TestSupervisorRestartsAfterFactoryReset$"}
	doSupervise()
	data, err := os.ReadFile(starts)
	require.NoError(t, err)
	require.Len(t, data, 2)
}
