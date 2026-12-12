package apple

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"
)

type target struct {
	label string
	sdk   string
	cpu   string
	env   []string
}

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)

func EnvironmentFor(p project.Platform) ([]string, error) {
	targets, _, err := resolveTargets(p)
	if err != nil {
		return nil, err
	}
	return targets[0].env, nil
}

func resolveTargets(p project.Platform) ([]target, string, error) {
	if runtime.GOOS != "darwin" {
		return nil, "", E.New("building a Swift package requires macOS and Xcode")
	}
	if len(p.Targets) == 0 {
		return nil, "", E.New("missing Apple targets")
	}
	systems := map[string]struct{ name, goos, sdk, simulator, version string }{
		"macos": {"macOS", "darwin", "macosx", "", p.MacOSVersion},
		"ios":   {"iOS", "ios", "iphoneos", "iphonesimulator", p.IOSVersion},
		"tvos":  {"tvOS", "ios", "appletvos", "appletvsimulator", p.TVOSVersion},
	}
	var targets []target
	var platforms []string
	seen := make(map[string]bool)
	for _, label := range p.Targets {
		if seen[label] {
			return nil, "", E.New("duplicate Apple target ", label)
		}
		seen[label] = true
		osName, arch, _ := strings.Cut(label, "/")
		arch, simulator := strings.CutPrefix(arch, "simulator/")
		system, ok := systems[osName]
		if !ok || simulator && system.simulator == "" {
			return nil, "", E.New("unsupported Apple target ", label)
		}
		if !versionPattern.MatchString(system.version) {
			return nil, "", E.New("invalid ", system.name, " version ", system.version)
		}
		platform := fmt.Sprintf(".%s(%q)", system.name, system.version)
		if !slices.Contains(platforms, platform) {
			platforms = append(platforms, platform)
		}
		cpu := arch
		if arch == "amd64" && (simulator || osName == "macos") {
			cpu = "x86_64"
		} else if arch != "arm64" {
			return nil, "", E.New("unsupported Apple target ", label)
		}
		sdk := system.sdk
		triple := cpu + "-apple-" + osName + system.version
		if simulator {
			sdk = system.simulator
			triple += "-simulator"
		}
		compiler := "xcrun --sdk " + sdk + " clang"
		env := []string{
			"GOOS=" + system.goos, "GOARCH=" + arch, "CGO_ENABLED=1",
			"CC=" + compiler + " -target " + triple, "CXX=" + compiler + "++ -target " + triple,
		}
		targets = append(targets, target{label, sdk, cpu, env})
	}
	return targets, strings.Join(platforms, ", "), nil
}
