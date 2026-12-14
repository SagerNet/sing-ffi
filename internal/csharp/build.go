package csharp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/native"
	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"
)

var (
	packageID = regexp.MustCompile(`^[a-zA-Z0-9_]+([.-][a-zA-Z0-9_]+)*$`)
	version   = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}(-[a-zA-Z0-9.-]+)?(\+[a-zA-Z0-9.-]+)?$`)
)

func Artifacts(p project.Platform, name string) ([]string, error) {
	if p.Format == "nuget" {
		return []string{p.PackageID + "." + p.Version + ".nupkg"}, nil
	}
	targets, err := targetsFor(p, name)
	if err != nil {
		return nil, err
	}
	return projectFiles(name, targets), nil
}

func projectFiles(name string, targets []target) []string {
	files := []string{"Bindings.cs", name + ".csproj"}
	for _, t := range targets {
		files = append(files, t.library)
	}
	return files
}

func BuildProject(ctx context.Context, dir, output string, src *bind.Sources, p project.Platform) error {
	targets, err := targetsFor(p, src.Name)
	if err != nil {
		return err
	}
	if p.PackageID != "" && (len(p.PackageID) > 100 || !packageID.MatchString(p.PackageID)) {
		return E.New("invalid NuGet package ID ", p.PackageID)
	}
	if p.Version != "" && !version.MatchString(p.Version) {
		return E.New("invalid NuGet version ", p.Version)
	}
	if err = os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	filename := src.Name + ".csproj"
	manifest := projectFile(p, targets)
	if p.Format == "project" {
		entries, err := os.ReadDir(output)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			current, err := os.ReadFile(filepath.Join(output, filename))
			if err != nil || !bytes.HasPrefix(current, []byte(projectHeader)) || !bytes.Contains(current, []byte(`Pack="true" PackagePath="runtimes/`)) {
				return E.New("output directory is not a generated ", src.Name, " project: ", output)
			}
		}
	}
	work, err := os.MkdirTemp(output, ".sing-ffi-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	for i, t := range targets {
		path := filepath.Join(work, t.library)
		if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err = native.BuildTarget(ctx, dir, path, src, i, t.env...); err != nil {
			return E.Cause(err, "build ", t.name)
		}
	}
	path := filepath.Join(work, filename)
	if err = os.WriteFile(path, manifest, 0o644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(work, "Bindings.cs"), src.CSharp, 0o644); err != nil {
		return err
	}
	if p.Format == "nuget" {
		pack := exec.CommandContext(ctx, "dotnet", "pack", path, "-o", output, "-p:NuGetAudit=false")
		if log, err := pack.CombinedOutput(); err != nil {
			return E.Cause(err, "pack NuGet: ", string(log))
		}
		return nil
	}
	for _, file := range projectFiles(src.Name, targets) {
		dest := filepath.Join(output, file)
		if err = os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err = os.Rename(filepath.Join(work, file), dest); err != nil {
			return err
		}
	}
	return nil
}

const projectHeader = `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>
    <Nullable>enable</Nullable>
`

func projectFile(p project.Platform, targets []target) []byte {
	var b bytes.Buffer
	b.WriteString(projectHeader)
	b.WriteString("    <AssemblyName>$(MSBuildProjectName).Bindings</AssemblyName>\n")
	if p.PackageID != "" {
		fmt.Fprintf(&b, "    <PackageId>%s</PackageId>\n", p.PackageID)
	}
	if p.Version != "" {
		fmt.Fprintf(&b, "    <Version>%s</Version>\n", p.Version)
	}
	if len(targets) > 1 {
		b.WriteString(`    <IsRidAgnostic>false</IsRidAgnostic>
    <_SingFfiRuntime>$(RuntimeIdentifier)</_SingFfiRuntime>
    <_SingFfiRuntime Condition="'$(_SingFfiRuntime)' == ''">$(NETCoreSdkRuntimeIdentifier)</_SingFfiRuntime>
`)
	}
	b.WriteString("  </PropertyGroup>\n  <ItemGroup>\n")
	for _, t := range targets {
		file := filepath.Base(t.library)
		folder := "runtimes/" + t.rid + "/native/"
		if len(targets) == 1 {
			fmt.Fprintf(&b, "    <None Update=\"%s\" CopyToOutputDirectory=\"PreserveNewest\" Pack=\"true\" PackagePath=\"%s\" />\n", file, folder)
		} else {
			fmt.Fprintf(&b, `    <None Update="%[1]s" Pack="true" PackagePath="%[1]s">
      <CopyToOutputDirectory Condition="'$(_SingFfiRuntime)' == '%[3]s'">PreserveNewest</CopyToOutputDirectory>
      <TargetPath>%[2]s</TargetPath>
    </None>
`, t.library, file, t.rid)
		}
	}
	b.WriteString("  </ItemGroup>\n</Project>\n")
	return b.Bytes()
}
