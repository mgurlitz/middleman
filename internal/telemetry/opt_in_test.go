package telemetry

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/forge/internal/testutil/dbtest"
)

func TestEnabledFromEnvRequiresOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, generic, prefixed string
		want                    bool
	}{
		{name: "default"},
		{name: "generic opt in", generic: "1", want: true},
		{name: "generic veto", generic: "0", prefixed: "1"},
		{name: "prefixed veto", generic: "1", prefixed: "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("DO_NOT_TRACK", "0")
			for _, key := range []string{EnabledEnv, "KENN_FORGE_TELEMETRY_ENABLED", "CI"} {
				value, present := os.LookupEnv(key)
				require.NoError(t, os.Unsetenv(key))
				if present {
					t.Cleanup(func() { require.NoError(t, os.Setenv(key, value)) }) //nolint:usetesting // Restore an unset environment variable.
				}
			}
			if tc.generic != "" {
				t.Setenv(EnabledEnv, tc.generic)
			}
			if tc.prefixed != "" {
				t.Setenv("KENN_FORGE_TELEMETRY_ENABLED", tc.prefixed)
			}
			assert.Equal(t, tc.want, EnabledFromEnv())
		})
	}
}

func TestDefaultDisabledReporterDoesNotCreateInstallID(t *testing.T) {
	t.Setenv(EnabledEnv, "")
	t.Setenv("KENN_FORGE_TELEMETRY_ENABLED", "")
	database := dbtest.Open(t)
	reporter, err := newReporter(Options{Database: database}, time.Now())
	require.NoError(t, err)
	assert.False(t, reporter.Enabled())
	_, found, err := database.AppMetadataValue(t.Context(), InstallIDMetadataKey)
	require.NoError(t, err)
	assert.False(t, found)
}
