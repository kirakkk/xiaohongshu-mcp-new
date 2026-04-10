package xiaohongshu

import (
	"os"
	"testing"
)

func skipBrowserIntegration(t *testing.T) {
	t.Helper()
	if os.Getenv("XHS_RUN_BROWSER_TESTS") != "1" {
		t.Skip("set XHS_RUN_BROWSER_TESTS=1 to run browser integration tests")
	}
}
