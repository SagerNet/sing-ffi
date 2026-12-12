package android

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"

	"golang.org/x/mod/semver"
)

type target struct {
	arch, abi, triple string
}

var targets = []target{
	{"arm64", "arm64-v8a", "aarch64-linux-android"},
	{"amd64", "x86_64", "x86_64-linux-android"},
	{"arm", "armeabi-v7a", "armv7a-linux-androideabi"},
	{"386", "x86", "i686-linux-android"},
}

func EnvironmentFor(p project.Platform) ([]string, error) {
	bin, selected, err := toolchain(p)
	if err != nil {
		return nil, err
	}
	return selected[0].environment(bin, p), nil
}

func toolchain(p project.Platform) (string, []target, error) {
	if len(p.Targets) == 0 {
		return "", nil, E.New("missing Android architecture")
	}
	var selected []target
	for _, arch := range p.Targets {
		index := slices.IndexFunc(targets, func(t target) bool { return t.arch == arch })
		if index == -1 {
			return "", nil, E.New("unsupported Android architecture ", arch)
		}
		selected = append(selected, targets[index])
	}
	root, err := ndkRoot(p.NDKVersion)
	if err != nil {
		return "", nil, err
	}
	data, err := os.ReadFile(filepath.Join(root, "meta", "platforms.json"))
	if err != nil {
		return "", nil, E.Cause(err, "read Android NDK platform levels")
	}
	var levels struct{ Min, Max int }
	if err = json.Unmarshal(data, &levels); err != nil {
		return "", nil, err
	}
	if p.MinSDK < levels.Min || p.MinSDK > levels.Max {
		return "", nil, E.New("Android API ", p.MinSDK, " outside NDK range ", levels.Min, "-", levels.Max)
	}
	bin := filepath.Join(root, "toolchains", "llvm", "prebuilt", runtime.GOOS+"-x86_64", "bin")
	if _, err = os.Stat(bin); err != nil {
		return "", nil, err
	}
	return bin, selected, nil
}

func (t target) environment(bin string, p project.Platform) []string {
	flags := " --target=" + t.triple + strconv.Itoa(p.MinSDK)
	ldflags := "-Wl,-z,max-page-size=16384,-soname,lib" + p.LibName + ".so"
	switch {
	case p.MinSDK >= 28:
		ldflags += ",--pack-dyn-relocs=android+relr"
		if p.MinSDK < 30 {
			ldflags += ",--use-android-relr-tags"
		}
	case p.MinSDK >= 23:
		ldflags += ",--pack-dyn-relocs=android"
	}
	env := []string{
		"GOOS=android", "GOARCH=" + t.arch, "CGO_ENABLED=1",
		fmt.Sprintf("CC=%q%s", filepath.Join(bin, "clang"), flags),
		fmt.Sprintf("CXX=%q%s", filepath.Join(bin, "clang++"), flags),
		"CGO_LDFLAGS=" + ldflags,
	}
	if t.arch == "arm" {
		env = append(env, "GOARM=7")
	}
	return env
}

func ndkRoot(version string) (string, error) {
	if version != "" && !semver.IsValid("v"+version) {
		return "", E.New("invalid Android NDK version ", version)
	}
	if root := os.Getenv("ANDROID_NDK_HOME"); root != "" {
		if version == "" {
			return root, nil
		}
		properties, err := os.ReadFile(filepath.Join(root, "source.properties"))
		if err == nil {
			for line := range strings.Lines(string(properties)) {
				key, value, _ := strings.Cut(line, "=")
				if strings.TrimSpace(key) == "Pkg.Revision" && strings.TrimSpace(value) == version {
					return root, nil
				}
			}
		}
	}
	sdk := cmp.Or(os.Getenv("ANDROID_HOME"), os.Getenv("ANDROID_SDK_ROOT"))
	if sdk == "" {
		if version != "" {
			return "", E.New("Android NDK ", version, " not found, set ANDROID_HOME or ANDROID_NDK_HOME")
		}
		return "", E.New("set ANDROID_HOME or ANDROID_NDK_HOME")
	}
	if version != "" {
		return filepath.Join(sdk, "ndk", version), nil
	}
	versions, err := filepath.Glob(filepath.Join(sdk, "ndk", "[0-9]*"))
	if err != nil {
		return "", err
	}
	if len(versions) == 0 {
		return "", E.New("no Android NDK in ", sdk)
	}
	return slices.MaxFunc(versions, func(a, b string) int {
		return semver.Compare("v"+filepath.Base(a), "v"+filepath.Base(b))
	}), nil
}
