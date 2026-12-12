package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"

	"github.com/spf13/cobra"
)

var mainCommand = &cobra.Command{
	Use:          "sing-ffi",
	Short:        "Bind Go packages to native applications",
	SilenceUsage: true,
}

var commandBuild = &cobra.Command{
	Use:   "build [directory | ffi.json]",
	Short: "Generate bindings and build the native library",
	Args:  cobra.MaximumNArgs(1),
	RunE:  build,
}

var (
	jobs       int
	target     string
	withIOS    bool
	group      string
	version    string
	moduleName string
	outputPath string
)

func init() {
	flags := commandBuild.Flags()
	flags.IntVarP(&jobs, "jobs", "j", 0, "total build parallelism (0 uses all available CPUs, -1 leaves one free)")
	flags.StringVar(&target, "target", "swift", "binding target or project target (e.g. macos or ios/arm64)")
	flags.BoolVar(&withIOS, "ios", false, "include iOS and simulator libraries in the Swift package")
	flags.StringVar(&group, "group", "ffi", "Android Maven group")
	flags.StringVar(&version, "version", "0.0.0", "Android Maven version")
	flags.StringVar(&moduleName, "name", "", "module name (default from Go package)")
	flags.StringVarP(&outputPath, "output", "o", "", "package output directory under build/ by default")
	mainCommand.AddCommand(commandBuild)
}

func build(cmd *cobra.Command, args []string) error {
	if jobs != 0 {
		procs := jobs
		if procs < 0 {
			procs = max(1, runtime.GOMAXPROCS(0)+procs)
		}
		runtime.GOMAXPROCS(procs)
		if err := os.Setenv("GOMAXPROCS", strconv.Itoa(procs)); err != nil {
			return err
		}
	}
	path, err := projectPath(cmd, args)
	if err != nil {
		return err
	}
	if path != "" {
		return buildProject(cmd, path)
	}
	if withIOS && target != "swift" {
		return E.New("--ios requires --target swift")
	}
	if target != "android" && (cmd.Flags().Changed("group") || cmd.Flags().Changed("version")) {
		return E.New("--group and --version require --target android")
	}
	dir := "."
	if len(args) != 0 {
		dir = args[0]
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	p := project.Platform{Type: target, Output: outputPath}
	build := project.Flags{Trimpath: true, LDFlags: "-buildid="}
	if target == "swift" {
		p.Type = "apple"
		if withIOS {
			p.Targets = []string{"macos/" + runtime.GOARCH, "ios/arm64", "ios/simulator/arm64"}
		}
	} else {
		build.LDFlags += " -s -w"
		if target == "android" {
			p.Format, p.Group, p.Version = "maven", group, version
		}
	}
	p.ID = p.Type
	name := moduleName
	if name == "" {
		args := []string{"list", "-find", "-f", "{{.Name}}"}
		if target == "swift" || target == "csharp" && runtime.GOOS == "darwin" {
			args = append(args, "-tags=macos")
		}
		list := exec.CommandContext(cmd.Context(), "go", append(args, ".")...)
		list.Dir = dir
		list.Env = append(list.Environ(), "CGO_ENABLED=1")
		if target == "android" {
			list.Env = append(list.Env, "GOOS=android", "GOARCH=arm64")
		}
		data, err := list.Output()
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				return E.New("load package name: ", strings.TrimSpace(string(exit.Stderr)))
			}
			return err
		}
		name = strings.TrimSpace(string(data))
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	if p.Output == "" {
		switch target {
		case "swift":
			p.Output = filepath.Join("build", name)
		case "android":
			p.Output = filepath.Join("build", "maven")
		default:
			p.Output = filepath.Join("build", target, name)
		}
	}
	p.Output, err = filepath.Abs(p.Output)
	if err != nil {
		return err
	}
	config := project.Project{Name: name, Package: dir, Build: build}
	job, err := config.Job(p, false)
	if err != nil {
		return err
	}
	if err = runJob(cmd.Context(), &job); err != nil {
		return err
	}
	cmd.Println(job.Platform.Output)
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := mainCommand.ExecuteContext(ctx)
	stop()
	if err != nil {
		os.Exit(1)
	}
}
