package apple

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/native"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
)

func (c *Toolchain) Build(ctx context.Context) error {
	name, output := c.job.Name, c.job.Platform.Output
	err := os.MkdirAll(output, 0o755)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp(output, ".sing-ffi-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	framework := "C" + name + ".xcframework"
	artifact := filepath.Join(work, framework)
	if err = c.buildXCFramework(ctx, work, artifact); err != nil {
		return err
	}

	sources := filepath.Join(output, "Sources", name)
	if err = os.MkdirAll(sources, 0o755); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(sources, "Bindings.swift"), swiftBindings(c.targets), 0o644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(output, "Package.swift"), swiftManifest(name, c.platforms, "", ""), 0o644); err != nil {
		return err
	}
	target := filepath.Join(output, framework)
	if err = os.Rename(target, filepath.Join(work, "old")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(artifact, target)
}

func swiftBindings(targets []*target) []byte {
	variants := bind.Variants(targets, func(t *target) []byte { return t.Sources.Swift })
	if len(variants) == 1 {
		return variants[0].Source
	}
	var b bytes.Buffer
	directive := "#if"
	for _, variant := range variants {
		conditions := common.Map(variant.Targets, func(t *target) string { return "(" + t.condition + ")" })
		fmt.Fprintln(&b, directive, strings.Join(conditions, " || "))
		b.Write(variant.Source)
		directive = "#elseif"
	}
	b.WriteString("#else\n#error(\"Unsupported target\")\n#endif\n")
	return b.Bytes()
}

type library struct {
	*target
	path  string
	links []string
}

func (c *Toolchain) buildXCFramework(ctx context.Context, work, artifact string) error {
	module := "C" + c.job.Name
	archives := make(map[string][]*library)
	builds, buildCtx := native.NewGroup(ctx, len(c.targets))
	for _, t := range c.targets {
		lib := &library{target: t, path: filepath.Join(work, t.Target.String(), "lib"+module+".a")}
		archives[t.sdk] = append(archives[t.sdk], lib)
		builds.Go(func(procs string) error {
			if err := t.Compile(buildCtx, c.job, lib.path, procs); err != nil {
				return E.Cause(err, "build ", t.Target)
			}
			links, err := linkDependencies(buildCtx, c.job.Dir, lib.path, t.cpu, t.CgoLDFLAGS)
			if err != nil {
				return E.Cause(err, "link dependencies for ", t.Target)
			}
			slices.Sort(links)
			lib.links = slices.Compact(links)
			return nil
		})
	}
	if err := builds.Wait(); err != nil {
		return err
	}
	args := []string{"-create-xcframework"}
	for _, sdk := range slices.Sorted(maps.Keys(archives)) {
		libraries := archives[sdk]
		parts := common.Map(libraries, func(lib *library) string { return lib.path })
		headers := filepath.Join(work, sdk, "Headers")
		if err := writeHeaders(headers, module, libraries); err != nil {
			return err
		}
		archive := parts[0]
		if len(parts) > 1 {
			archive = filepath.Join(work, sdk, "lib"+module+".a")
			merge := exec.CommandContext(ctx, "xcrun", append([]string{"lipo", "-create", "-output", archive}, parts...)...)
			if log, err := merge.CombinedOutput(); err != nil {
				return E.Cause(err, "merge ", sdk, " libraries: ", string(log))
			}
		}
		args = append(args, "-library", archive, "-headers", headers)
	}
	create := exec.CommandContext(ctx, "xcodebuild", append(args, "-output", artifact)...)
	if log, err := create.CombinedOutput(); err != nil {
		return E.Cause(err, "create XCFramework: ", string(log))
	}
	return nil
}

func writeHeaders(headers, module string, libraries []*library) error {
	dir := filepath.Join(headers, module)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var moduleMap strings.Builder
	writeModule := func(name string, header []byte, links []string) error {
		fmt.Fprintf(&moduleMap, "module %[1]s {\n    header \"%[1]s.h\"\n", name)
		for _, link := range links {
			fmt.Fprintf(&moduleMap, "    %s\n", link)
		}
		moduleMap.WriteString("    export *\n}\n")
		return os.WriteFile(filepath.Join(dir, name+".h"), header, 0o644)
	}
	header, links := libraries[0].Sources.Header, libraries[0].links
	if slices.ContainsFunc(libraries[1:], func(lib *library) bool {
		return !bytes.Equal(header, lib.Sources.Header) || !slices.Equal(links, lib.links)
	}) {
		var selector bytes.Buffer
		selector.WriteString("#pragma once\n")
		for _, lib := range libraries {
			name := module + "_" + lib.cpu
			if err := writeModule(name, lib.Sources.Header, lib.links); err != nil {
				return err
			}
			fmt.Fprintf(&selector, "#if defined(__%s__)\n#include \"%s.h\"\n#endif\n", lib.cpu, name)
		}
		header, links = selector.Bytes(), nil
	}
	if err := writeModule(module, header, links); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "module.modulemap"), []byte(moduleMap.String()), 0o644)
}
