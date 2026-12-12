package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sagernet/sing-ffi/internal/android"
	"github.com/sagernet/sing-ffi/internal/csharp"
	"github.com/sagernet/sing-ffi/internal/jvm"
	"github.com/sagernet/sing-ffi/internal/native"
	"github.com/sagernet/sing-ffi/internal/project"
)

type buildCache struct {
	path    string
	inputs  []byte
	outputs []string
}

func checkBuild(ctx context.Context, job *project.Job, envs [][]string) (buildCache, error) {
	var cache buildCache
	if !cacheEnabled {
		if job.Platform.Type == "apple" {
			return cache, native.Inspect(ctx, job, envs, nil)
		}
		return cache, nil
	}
	h := sha256.New()
	if err := native.Inspect(ctx, job, envs, h); err != nil {
		return cache, err
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return cache, nil
	}
	p := job.Platform
	executable, err := os.Executable()
	if err != nil || hashFile(h, executable) != nil {
		return cache, nil
	}
	if err = json.NewEncoder(h).Encode(job); err != nil {
		return cache, err
	}
	for _, key := range []string{"GOFLAGS", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS", "CC", "CXX", "SDKROOT", "DEVELOPER_DIR", "JAVA_HOME", "KOTLIN_HOME"} {
		fmt.Fprintf(h, "%s=%s\x00", key, os.Getenv(key))
	}
	var tools []string
	switch p.Type {
	case "apple":
		compiler, err := exec.CommandContext(ctx, "xcrun", "--find", "clang").Output()
		if err != nil {
			return cache, nil
		}
		tools = []string{strings.TrimSpace(string(compiler)), "xcodebuild"}
		cache.outputs = []string{
			filepath.Join(p.Output, "Package.swift"),
			filepath.Join(p.Output, "Sources", job.Name, "Bindings.swift"),
			filepath.Join(p.Output, "C"+job.Name+".xcframework"),
		}
	case "android":
		tools = []string{"kotlinc", "java"}
		if jar, err := jvm.CoroutinesJar(); err == nil {
			tools = append(tools, jar, filepath.Join(filepath.Dir(jar), "kotlin-compiler.jar"))
		}
		path := android.ArtifactPath(p)
		cache.outputs = []string{path}
		if p.Format == "maven" {
			cache.outputs = append(cache.outputs, strings.TrimSuffix(path, ".aar")+".pom")
		}
	case "csharp":
		if p.Format == "nuget" {
			tools = []string{"dotnet"}
		}
		files, err := csharp.Artifacts(p, job.Name)
		if err != nil {
			return cache, err
		}
		for _, file := range files {
			cache.outputs = append(cache.outputs, filepath.Join(p.Output, file))
		}
	case "kotlin":
		cache.outputs = []string{filepath.Join(p.Output, job.Name+".kt"), filepath.Join(p.Output, jvm.LibraryName(p.LibName))}
	}
	for _, tool := range tools {
		if !filepath.IsAbs(tool) {
			tool, err = exec.LookPath(tool)
			if err != nil {
				return cache, nil
			}
		}
		path, err := filepath.EvalSymlinks(tool)
		if err != nil {
			return cache, nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return cache, nil
		}
		fmt.Fprintf(h, "%s %d %d\n", path, info.Size(), info.ModTime().UnixNano())
	}

	libraries := make(map[string]bool)
	for _, build := range job.Builds {
		for _, path := range build.CgoLDFLAGS {
			if !filepath.IsAbs(path) || libraries[path] {
				continue
			}
			libraries[path] = true
			if err = hashFile(h, path); err != nil {
				return cache, nil
			}
		}
	}
	cache.inputs = h.Sum(nil)
	cache.path = filepath.Join(root, "sing-ffi", fmt.Sprintf("%x", sha256.Sum256([]byte(cache.outputs[0]))))
	return cache, nil
}

func hashFile(h hash.Hash, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(h, file)
	return err
}

func (c buildCache) fingerprint() []byte {
	h := sha256.New()
	for _, output := range c.outputs {
		err := filepath.WalkDir(output, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			fmt.Fprintln(h, path)
			return hashFile(h, path)
		})
		if err != nil {
			return nil
		}
	}
	return h.Sum(c.inputs)
}

func (c buildCache) current() bool {
	if c.path == "" {
		return false
	}
	stamp, err := os.ReadFile(c.path)
	return err == nil && bytes.HasPrefix(stamp, c.inputs) && bytes.Equal(stamp, c.fingerprint())
}

func (c buildCache) save() {
	if c.path == "" {
		return
	}
	if stamp := c.fingerprint(); stamp != nil && os.MkdirAll(filepath.Dir(c.path), 0o700) == nil {
		_ = os.WriteFile(c.path, stamp, 0o600)
	}
}
