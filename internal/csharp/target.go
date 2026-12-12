package csharp

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"
)

type target struct {
	name, rid, library string
	env                []string
}

func targetsFor(p project.Platform, module string) ([]target, error) {
	names := p.Targets
	if len(names) == 0 {
		osName := runtime.GOOS
		if osName == "darwin" {
			osName = "macos"
		}
		names = []string{osName + "/" + runtime.GOARCH}
	}
	targets := make([]target, 0, len(names))
	for _, name := range names {
		goos, arch, _ := strings.Cut(name, "/")
		cpu := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]
		var platform, file string
		switch goos {
		case "macos":
			if runtime.GOOS != "darwin" {
				return nil, E.New("building ", name, " requires macOS")
			}
			goos, platform, file = "darwin", "osx", "lib"+module+"Native.dylib"
		case "linux":
			platform, file = "linux", "lib"+module+"Native.so"
		case "windows":
			platform, file = "win", module+"Native.dll"
		}
		if cpu == "" || platform == "" {
			return nil, E.New("unsupported .NET target ", name)
		}
		env := []string{"GOOS=" + goos, "GOARCH=" + arch, "CGO_ENABLED=1"}
		if goos != "darwin" && (goos != runtime.GOOS || arch != runtime.GOARCH) && os.Getenv("CC") == "" {
			if _, err := exec.LookPath("zig"); err != nil {
				return nil, E.New("cross-compiling ", name, " requires Zig or a target C compiler in CC")
			}
			triple := cpu + "-" + goos + "-gnu"
			env = append(env, "CC=zig cc -target "+triple, "CXX=zig c++ -target "+triple)
		}
		if arch == "amd64" {
			arch = "x64"
		}
		rid := platform + "-" + arch
		if len(names) > 1 {
			file = "runtimes/" + rid + "/native/" + file
		}
		targets = append(targets, target{name: name, rid: rid, library: file, env: env})
	}
	return targets, nil
}

func EnvironmentFor(p project.Platform) ([]string, error) {
	targets, err := targetsFor(p, "")
	if err != nil {
		return nil, err
	}
	return targets[0].env, nil
}
