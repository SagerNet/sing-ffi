package android

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/jvm"
	"github.com/sagernet/sing-ffi/internal/native"
	E "github.com/sagernet/sing/common/exceptions"
)

func (c *Toolchain) Build(ctx context.Context) error {
	work, err := os.MkdirTemp("", "sing-ffi-android-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	variants := bind.Variants(c.targets, func(t *target) []byte { return t.Sources.Kotlin })
	c.split = len(variants) > 1
	builds, ctx := native.NewGroup(ctx, len(c.targets)+len(variants))
	for i, variant := range variants {
		dir := filepath.Join(work, strconv.Itoa(i))
		classes := filepath.Join(dir, "classes.jar")
		for _, t := range variant.Targets {
			t.classes = classes
		}
		builds.Go(func(procs string) error {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			name := c.job.Name
			source := filepath.Join(dir, name+".kt")
			if err := os.WriteFile(source, variant.Source, 0o644); err != nil {
				return err
			}
			args := []string{"-language-version", "2.2", "-Xjdk-release=8", "-module-name", strings.ToLower(name), "-d", classes, "-J-XX:ActiveProcessorCount=" + procs}
			src := variant.Targets[0].Sources
			if src.Async || src.AsyncCallbacks {
				jar, err := jvm.CoroutinesJar()
				if err != nil {
					return err
				}
				args = append(args, "-classpath", jar)
			}
			compile := exec.CommandContext(ctx, "kotlinc", append(args, source)...)
			if log, err := compile.CombinedOutput(); err != nil {
				return E.Cause(err, "compile Kotlin bindings for ", variant.Targets[0].Target, ": ", string(log))
			}
			return nil
		})
	}
	for _, t := range c.targets {
		builds.Go(func(procs string) error {
			if err := t.Compile(ctx, c.job, filepath.Join(work, t.abi+".so"), procs); err != nil {
				return E.Cause(err, t.abi)
			}
			return nil
		})
	}
	if err = builds.Wait(); err != nil {
		return err
	}
	if !c.split {
		return c.pack(work, c.artifact(""), c.targets)
	}
	for _, t := range c.targets {
		if err = c.pack(work, c.artifact(t.abi), []*target{t}); err != nil {
			return err
		}
	}
	return nil
}

func (c *Toolchain) pack(work string, artifact artifact, targets []*target) error {
	p := c.job.Platform
	aar := filepath.Join(work, targets[0].abi)
	if err := os.MkdirAll(filepath.Join(aar, "res"), 0o755); err != nil {
		return err
	}
	if err := os.Link(targets[0].classes, filepath.Join(aar, "classes.jar")); err != nil {
		return err
	}
	for _, t := range targets {
		path := filepath.Join(aar, "jni", t.abi)
		if err := os.MkdirAll(path, 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(work, t.abi+".so"), filepath.Join(path, "lib"+p.LibName+".so")); err != nil {
			return err
		}
	}
	src := targets[0].Sources
	manifest := fmt.Sprintf(`<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="%s">
    <uses-sdk android:minSdkVersion="%d" />
</manifest>
`, p.JavaPackage, p.MinSDK)
	rules := fmt.Sprintf("-keep class %s.Native { *; }\n", p.JavaPackage)
	if src.Async {
		rules += fmt.Sprintf("-keep interface %s.Completion { *; }\n", p.JavaPackage)
	}
	if src.Callbacks {
		rules += fmt.Sprintf("-keep interface %s._Callback { *; }\n", p.JavaPackage)
	}
	for name, data := range map[string]string{"AndroidManifest.xml": manifest, "proguard.txt": rules, "R.txt": ""} {
		if err := os.WriteFile(filepath.Join(aar, name), []byte(data), 0o644); err != nil {
			return err
		}
	}
	repo := filepath.Dir(artifact.aar)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return err
	}
	archive, err := os.CreateTemp(repo, ".sing-ffi-*")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	writer := zip.NewWriter(archive)
	if err = E.Errors(writer.AddFS(os.DirFS(aar)), writer.Close(), archive.Close()); err != nil {
		return err
	}
	if err = os.Chmod(archive.Name(), 0o644); err != nil {
		return err
	}
	if err = os.Rename(archive.Name(), artifact.aar); err != nil {
		return err
	}
	if p.Format != "maven" {
		return nil
	}
	var extra string
	if src.Async || src.AsyncCallbacks {
		extra = `
        <dependency>
            <groupId>org.jetbrains.kotlinx</groupId>
            <artifactId>kotlinx-coroutines-core-jvm</artifactId>
            <version>1.10.2</version>
            <scope>runtime</scope>
        </dependency>`
	}
	pom := fmt.Sprintf(`<project xmlns="http://maven.apache.org/POM/4.0.0">
    <modelVersion>4.0.0</modelVersion>
    <groupId>%s</groupId>
    <artifactId>%s</artifactId>
    <version>%s</version>
    <packaging>aar</packaging>
    <dependencies>
        <dependency>
            <groupId>org.jetbrains.kotlin</groupId>
            <artifactId>kotlin-stdlib</artifactId>
            <version>2.2.21</version>
        </dependency>%s
    </dependencies>
</project>
`, p.Group, artifact.id, p.Version, extra)
	return os.WriteFile(strings.TrimSuffix(artifact.aar, ".aar")+".pom", []byte(pom), 0o644)
}
