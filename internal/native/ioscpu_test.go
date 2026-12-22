package native

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestIOSCPUFiles(t *testing.T) {
	t.Parallel()
	for goos, want := range map[string]bool{"ios": true, "linux": false} {
		env := []string{"GOOS=" + goos, "GOARCH=arm64", "CGO_ENABLED=0"}
		work := t.TempDir()
		replace, err := iosCPUFiles(t.Context(), work, ".", env)
		if err != nil {
			t.Fatal(err)
		}
		overlay, err := writeOverlay(work, replace)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "go", "list", "-export", "-f", "{{.Export}}", "-overlay="+overlay, "internal/cpu")
		cmd.Env = append(cmd.Environ(), env...)
		output, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		archive, err := os.ReadFile(strings.TrimSpace(string(output)))
		if err != nil {
			t.Fatal(err)
		}
		if got := bytes.Contains(archive, []byte("sysctlEnabled")); got != want {
			t.Errorf("%s: detects CPU features: %v, want %v", goos, got, want)
		}
	}
}
