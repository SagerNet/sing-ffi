package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"runtime"
	"strconv"

	"github.com/sagernet/sing-ffi/internal/android"
	"github.com/sagernet/sing-ffi/internal/apple"
	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/csharp"
	"github.com/sagernet/sing-ffi/internal/jvm"
	"github.com/sagernet/sing-ffi/internal/native"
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
	Short: "Generate bindings and build the native libraries of a project",
	Args:  cobra.MaximumNArgs(1),
	RunE:  build,
}

var (
	jobs    int
	options project.Options
	dryRun  bool
	rebuild bool
)

func init() {
	flags := commandBuild.Flags()
	flags.IntVarP(&jobs, "jobs", "j", 0, "total build parallelism (0 uses all available CPUs, -1 leaves one free)")
	flags.StringVar(&options.Platform, "platform", "", "select a configured platform by ID or type")
	flags.StringVar(&options.Target, "target", "", "select configured targets (e.g. macos or ios/arm64)")
	flags.BoolVar(&options.Debug, "debug", false, "apply debug overrides in the project")
	flags.StringArrayVar(&options.Variables, "set", nil, "set a project variable (NAME=value)")
	flags.BoolVarP(&rebuild, "rebuild", "a", false, "regenerate bindings and rebuild all Go packages")
	flags.BoolVar(&dryRun, "dry-run", false, "print the resolved project without building")
	mainCommand.AddCommand(commandBuild)
}

type toolchain interface {
	Dists() []*native.Dist
	Tools(ctx context.Context) ([]string, error)
	Outputs() []string
	Build(ctx context.Context) error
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
	path := "ffi.json"
	if len(args) != 0 {
		path = args[0]
	}
	projectJobs, err := project.Load(path, options)
	if err != nil {
		return E.Cause(err, path)
	}
	if dryRun {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(projectJobs)
	}
	for i := range projectJobs {
		job := &projectJobs[i]
		job.Rebuild = rebuild
		outputs, err := runJob(cmd.Context(), job)
		if err != nil {
			return E.Cause(err, job.Platform.ID)
		}
		if job.Platform.Format == "aar" {
			for _, output := range outputs {
				cmd.Println(output)
			}
		} else {
			cmd.Println(job.Platform.Output)
		}
	}
	return nil
}

func runJob(ctx context.Context, job *project.Job) ([]string, error) {
	var tools toolchain
	var err error
	switch job.Platform.Type {
	case "kotlin":
		tools, err = jvm.Resolve(ctx, job)
	case "android":
		tools, err = android.Resolve(job)
	case "apple":
		tools, err = apple.Resolve(job)
	case "csharp":
		tools, err = csharp.Resolve(job)
	}
	if err != nil {
		return nil, err
	}
	dists := tools.Dists()
	cache, err := checkBuild(ctx, job, tools, dists)
	if err != nil {
		return nil, err
	}
	if !job.Rebuild && cache.current() {
		return cache.previous.Outputs, nil
	}
	group, _ := native.NewGroup(ctx, len(dists))
	for _, dist := range dists {
		group.Go(func(_ string) error {
			src, err := bind.Generate(job, dist.ImportPath, dist.Export)
			if err != nil {
				return E.Cause(err, "bind ", dist.Target)
			}
			dist.Sources = src
			return nil
		})
	}
	if err = group.Wait(); err != nil {
		return nil, err
	}
	if err = tools.Build(ctx); err != nil {
		return nil, err
	}
	outputs := tools.Outputs()
	if cleaner, ok := tools.(interface{ RemoveObsolete([]string) error }); ok {
		if err = cleaner.RemoveObsolete(cache.previous.Outputs); err != nil {
			return nil, err
		}
	}
	return outputs, cache.save(outputs)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := mainCommand.ExecuteContext(ctx)
	stop()
	if err != nil {
		os.Exit(1)
	}
}
