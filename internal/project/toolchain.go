package project

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
)

func resolveToolchain(dir string) (goRoot, goVersion string, err error) {
	cmd := exec.Command("go", "env", "GOROOT", "GOVERSION", "GOMODCACHE")
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return "", "", E.Cause(err, "read Go toolchain")
	}
	goRoot, remaining, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	goVersion, modCache, _ := strings.Cut(remaining, "\n")
	goVersion, _, _ = strings.Cut(strings.TrimPrefix(goVersion, "devel "), " ")
	// cmd/go rejects overlays beneath GOMODCACHE, where it installs downloaded toolchains.
	if !strings.HasPrefix(goRoot, modCache+string(filepath.Separator)) {
		return goRoot, goVersion, nil
	}
	goRoot, err = linkToolchain(goRoot)
	if err != nil {
		return "", "", E.Cause(err, "link Go toolchain")
	}
	for key, value := range map[string]string{
		"GOROOT":      goRoot,
		"GOTOOLCHAIN": "local",
		"PATH":        filepath.Join(goRoot, "bin") + string(filepath.ListSeparator) + os.Getenv("PATH"),
	} {
		err = os.Setenv(key, value)
		if err != nil {
			return "", "", err
		}
	}
	return goRoot, goVersion, nil
}

func linkToolchain(goRoot string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	link := filepath.Join(cache, "sing-ffi", "toolchain", fmt.Sprintf("%x", sha256.Sum256([]byte(goRoot))), filepath.Base(goRoot))
	_, err = os.Stat(link)
	if err == nil {
		return link, nil
	}
	err = os.MkdirAll(filepath.Dir(link), 0o755)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", link, goRoot).Run()
	} else {
		err = os.Symlink(goRoot, link)
	}
	if err != nil {
		_, statErr := os.Stat(link)
		if statErr != nil {
			return "", err
		}
	}
	return link, nil
}
