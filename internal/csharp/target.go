package csharp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/sagernet/sing-ffi/internal/native"
	"github.com/sagernet/sing-ffi/internal/project"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
)

type Toolchain struct {
	job     *project.Job
	targets []*target
	zig     bool
	split   bool
}

type target struct {
	native.Dist
	rid, library string
}

var (
	packageID = regexp.MustCompile(`^[a-zA-Z0-9_]+([.-][a-zA-Z0-9_]+)*$`)
	version   = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}(-[a-zA-Z0-9.-]+)?(\+[a-zA-Z0-9.-]+)?$`)
)

func Resolve(job *project.Job) (*Toolchain, error) {
	p := job.Platform
	if len(p.PackageID) > 100 || !packageID.MatchString(p.PackageID) {
		return nil, E.New("invalid NuGet package ID ", p.PackageID)
	}
	if !version.MatchString(p.Version) {
		return nil, E.New("invalid NuGet version ", p.Version)
	}
	c := &Toolchain{job: job}
	targetCompiler := len(job.Builds) == 1 && os.Getenv("CC") != ""
	for _, build := range job.Builds {
		t := build.Target
		goos, platform, file := t.OS, t.OS, "lib"+job.Name+".so"
		switch t.OS {
		case "macos":
			if runtime.GOOS != "darwin" {
				return nil, E.New("building ", t.String(), " requires macOS")
			}
			goos, platform, file = "darwin", "osx", "lib"+job.Name+".dylib"
		case "windows":
			platform, file = "win", job.Name+".dll"
		}
		env := []string{"GOOS=" + goos, "GOARCH=" + t.Arch, "CGO_ENABLED=1"}
		if goos != "darwin" && (goos != runtime.GOOS || t.Arch != runtime.GOARCH) && !targetCompiler {
			cpu := "x86_64"
			if t.Arch == "arm64" {
				cpu = "aarch64"
			}
			triple := cpu + "-" + goos + "-gnu"
			env = append(env, "CC=zig cc -target "+triple, "CXX=zig c++ -target "+triple)
			c.zig = true
		}
		arch := t.Arch
		if arch == "amd64" {
			arch = "x64"
		}
		rid := platform + "-" + arch
		if len(job.Builds) > 1 {
			file = "runtimes/" + rid + "/native/" + file
		}
		c.targets = append(c.targets, &target{native.Dist{Build: build, Env: env}, rid, file})
	}
	if c.zig {
		if _, err := exec.LookPath("zig"); err != nil {
			return nil, E.New("cross-compiling multiple .NET targets requires Zig, a single target also accepts its C compiler in CC")
		}
	}
	return c, nil
}

func (c *Toolchain) Dists() []*native.Dist {
	return common.Map(c.targets, func(t *target) *native.Dist { return &t.Dist })
}

func (c *Toolchain) Tools(context.Context) ([]string, error) {
	var tools []string
	if c.zig {
		tools = append(tools, "zig")
	}
	if c.job.Platform.Format == "nuget" {
		tools = append(tools, "dotnet")
	}
	return tools, nil
}

func (c *Toolchain) Outputs() []string {
	p := c.job.Platform
	if p.Format == "nuget" {
		return []string{filepath.Join(p.Output, p.PackageID+"."+p.Version+".nupkg")}
	}
	outputs := []string{filepath.Join(p.Output, c.job.Name+".csproj")}
	if c.split {
		outputs = append(outputs, filepath.Join(p.Output, p.PackageID+".targets"))
	} else {
		outputs = append(outputs, filepath.Join(p.Output, "Bindings.cs"))
	}
	if len(c.targets) > 1 {
		return append(outputs, filepath.Join(p.Output, "runtimes"))
	}
	library := filepath.Join(p.Output, c.targets[0].library)
	return append(outputs, library, strings.TrimSuffix(library, filepath.Ext(library))+".h")
}
