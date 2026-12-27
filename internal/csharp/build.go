package csharp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/native"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
)

func (c *Toolchain) Build(ctx context.Context) error {
	p := c.job.Platform
	parent := p.Output
	if p.Format == "project" {
		parent = filepath.Dir(p.Output)
	}
	err := os.MkdirAll(parent, 0o755)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp(parent, ".sing-ffi-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	stage := filepath.Join(work, "project")
	builds, buildCtx := native.NewGroup(ctx, len(c.targets))
	for _, t := range c.targets {
		builds.Go(func(procs string) error {
			path := filepath.Join(stage, t.library)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := t.Compile(buildCtx, c.job, path, procs); err != nil {
				return E.Cause(err, "build ", t.Target)
			}
			return nil
		})
	}
	if err = builds.Wait(); err != nil {
		return err
	}
	variants := bind.Variants(c.targets, func(t *target) []byte { return t.Sources.CSharp })
	c.split = len(variants) > 1
	if c.split {
		if err = os.WriteFile(filepath.Join(stage, p.PackageID+".targets"), nugetTargets(c.job.Name), 0o644); err != nil {
			return err
		}
		for _, t := range c.targets {
			if err = os.WriteFile(filepath.Join(stage, "runtimes", t.rid, "Bindings.cs"), t.Sources.CSharp, 0o644); err != nil {
				return err
			}
		}
	} else if err = os.WriteFile(filepath.Join(stage, "Bindings.cs"), variants[0].Source, 0o644); err != nil {
		return err
	}
	manifest := filepath.Join(stage, c.job.Name+".csproj")
	if err = os.WriteFile(manifest, c.projectFile(variants), 0o644); err != nil {
		return err
	}
	if p.Format == "nuget" {
		pack := exec.CommandContext(ctx, "dotnet", "pack", manifest, "-o", p.Output, "-p:NuGetAudit=false")
		if log, err := pack.CombinedOutput(); err != nil {
			return E.Cause(err, "pack NuGet: ", string(log))
		}
		return nil
	}
	if err = os.Rename(p.Output, filepath.Join(work, "old")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(stage, p.Output)
}

const projectHeader = `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>
    <Nullable>enable</Nullable>
`

const runtimeProperties = `    <_SingFfiRuntime>$(RuntimeIdentifier)</_SingFfiRuntime>
    <_SingFfiRuntime Condition="'$(_SingFfiRuntime)' == ''">$(NETCoreSdkRuntimeIdentifier)</_SingFfiRuntime>
`

func nugetTargets(name string) []byte {
	return fmt.Appendf(nil, `<Project>
  <PropertyGroup>
    <IsRidAgnostic>false</IsRidAgnostic>
%s  </PropertyGroup>
  <ItemGroup>
    <Reference Include="$(MSBuildThisFileDirectory)../../runtimes/$(_SingFfiRuntime)/lib/net8.0/%s.Bindings.dll" Private="false" />
  </ItemGroup>
</Project>
`, runtimeProperties, name)
}

func (c *Toolchain) projectFile(variants []bind.Variant[*target]) []byte {
	p := c.job.Platform
	targets := c.targets
	var b bytes.Buffer
	b.WriteString(projectHeader)
	b.WriteString("    <AssemblyName>$(MSBuildProjectName).Bindings</AssemblyName>\n")
	fmt.Fprintf(&b, "    <PackageId>%s</PackageId>\n    <Version>%s</Version>\n", p.PackageID, p.Version)
	if len(targets) > 1 {
		rids := common.Map(targets, func(t *target) string { return t.rid })
		fmt.Fprintf(&b, "    <RuntimeIdentifiers>%s</RuntimeIdentifiers>\n", strings.Join(rids, ";"))
		b.WriteString(`    <EnableRuntimePackDownload>false</EnableRuntimePackDownload>
    <EnableAppHostPackDownload>false</EnableAppHostPackDownload>
`)
		b.WriteString(runtimeProperties)
	}
	if c.split {
		b.WriteString(`    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
    <IncludeBuildOutput>false</IncludeBuildOutput>
    <NoBuild Condition="'$(_IsPacking)' == 'true'">true</NoBuild>
    <_SingFfiPackDir>$(BaseIntermediateOutputPath)$(Configuration)/bindings</_SingFfiPackDir>
`)
	}
	b.WriteString("  </PropertyGroup>\n  <ItemGroup>\n")
	if c.split {
		b.WriteString(`    <Compile Include="runtimes/$(_SingFfiRuntime)/Bindings.cs" />
    <None Include="$(BaseIntermediateOutputPath)_._" Pack="true" PackagePath="lib/net8.0/" />
    <None Include="$(PackageId).targets" Pack="true" PackagePath="buildTransitive/net8.0/" />
`)
		for _, variant := range variants {
			rid := variant.Targets[0].rid
			fmt.Fprintf(&b, "    <_SingFfiBinding Include=\"%s\" />\n", rid)
			for _, t := range variant.Targets {
				fmt.Fprintf(&b, `    <None Include="$(_SingFfiPackDir)/%s/$(AssemblyName).dll" Pack="true" PackagePath="runtimes/%s/lib/net8.0/" />
`, rid, t.rid)
			}
		}
	}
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
	b.WriteString("  </ItemGroup>\n")
	if c.split {
		b.WriteString(`  <Target Name="BuildRuntimeBindings" BeforeTargets="GenerateNuspec">
    <Touch Files="$(BaseIntermediateOutputPath)_._" AlwaysCreate="true" />
    <MSBuild Projects="$(MSBuildProjectFullPath)" Targets="Build"
             Properties="NoBuild=false;GeneratePackageOnBuild=false;_SingFfiRuntime=%(_SingFfiBinding.Identity);
                         OutputPath=$(_SingFfiPackDir)/%(_SingFfiBinding.Identity)/;
                         IntermediateOutputPath=$(_SingFfiPackDir)/%(_SingFfiBinding.Identity)/obj/" />
  </Target>
`)
	}
	b.WriteString("</Project>\n")
	return b.Bytes()
}
