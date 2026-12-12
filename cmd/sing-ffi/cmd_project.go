package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sagernet/sing-ffi/internal/android"
	"github.com/sagernet/sing-ffi/internal/apple"
	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/csharp"
	"github.com/sagernet/sing-ffi/internal/jvm"
	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"

	"github.com/spf13/cobra"
)

var (
	configPath             string
	platform               string
	debug, dryRun, rebuild bool
	cacheEnabled           bool
	variables              []string
)

func init() {
	flags := commandBuild.Flags()
	flags.StringVarP(&configPath, "config", "c", "", "build an ffi.json project")
	flags.StringVar(&platform, "platform", "", "select a configured platform by ID or type")
	flags.BoolVar(&debug, "debug", false, "apply debug overrides in the project")
	flags.BoolVar(&cacheEnabled, "cache", true, "reuse local build outputs")
	flags.BoolVarP(&rebuild, "rebuild", "a", false, "regenerate bindings and rebuild all Go packages")
	flags.BoolVar(&dryRun, "dry-run", false, "print the resolved project without building")
	flags.StringArrayVar(&variables, "set", nil, "set a project variable (NAME=value)")
}

func buildProject(cmd *cobra.Command, path string) error {
	for _, flag := range []string{"name", "group", "version", "output", "ios"} {
		if cmd.Flags().Changed(flag) {
			return E.New("--", flag, " cannot override a project, use --platform or --set")
		}
	}
	jobs, err := project.Load(path, platform, debug, variables)
	if err != nil {
		return E.Cause(err, path)
	}
	if cmd.Flags().Changed("target") {
		var selected []project.Job
		for _, job := range jobs {
			var builds []project.Build
			var targets []string
			for i, build := range job.Builds {
				if build.Target == target || strings.HasPrefix(build.Target, target+"/") {
					builds = append(builds, build)
					targets = append(targets, job.Platform.Targets[i])
				}
			}
			if len(builds) != 0 {
				job.Platform.Targets, job.Builds = targets, builds
				selected = append(selected, job)
			}
		}
		if len(selected) == 0 {
			return E.New("no matching project target ", target)
		}
		jobs = selected
	}
	if dryRun {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(jobs)
	}
	for i := range jobs {
		job := &jobs[i]
		if err = runJob(cmd.Context(), job); err != nil {
			return E.Cause(err, job.Platform.ID)
		}
		cmd.Println(job.Platform.Output)
	}
	return nil
}

func runJob(ctx context.Context, job *project.Job) error {
	job.Rebuild = rebuild
	p := job.Platform
	count := len(job.Builds)
	if !cacheEnabled && p.Type != "apple" {
		count = 1
	}
	envs := make([][]string, count)
	for i := range envs {
		slice := p
		slice.Targets = p.Targets[i : i+1]
		var env []string
		var err error
		switch p.Type {
		case "kotlin":
			env, err = jvm.Environment(ctx)
		case "android":
			env, err = android.EnvironmentFor(slice)
		case "apple":
			env, err = apple.EnvironmentFor(slice)
		case "csharp":
			env, err = csharp.EnvironmentFor(slice)
		default:
			return E.New("unknown project platform ", p.Type)
		}
		if err != nil {
			return err
		}
		envs[i] = env
	}
	cache, err := checkBuild(ctx, job, envs)
	if err != nil {
		return err
	}
	if !job.Rebuild && cache.current() {
		return nil
	}
	src, err := bind.Generate(ctx, job, envs[0]...)
	if err != nil {
		return err
	}
	switch p.Type {
	case "android":
		err = android.BuildProject(ctx, job.Dir, p.Output, src, p)
	case "apple":
		err = apple.BuildProject(ctx, job.Dir, p.Output, src, p)
	case "csharp":
		err = csharp.BuildProject(ctx, job.Dir, p.Output, src, p)
	case "kotlin":
		err = jvm.Build(ctx, job.Dir, p.Output, src)
	}
	if err == nil {
		cache.save()
	}
	return err
}

func projectPath(cmd *cobra.Command, args []string) (string, error) {
	if configPath != "" {
		if len(args) != 0 {
			return "", E.New("use --config without a package argument")
		}
		return configPath, nil
	}
	if len(args) == 1 && filepath.Ext(args[0]) == ".json" {
		return args[0], nil
	}
	if len(args) == 0 {
		if platform != "" || dryRun || debug || len(variables) != 0 {
			return "ffi.json", nil
		}
		if !cmd.Flags().Changed("target") {
			if _, err := os.Stat("ffi.json"); err == nil {
				return "ffi.json", nil
			}
		}
	}
	if platform != "" || dryRun || debug || len(variables) != 0 {
		return "", E.New("project flags require an ffi.json file")
	}
	return "", nil
}
