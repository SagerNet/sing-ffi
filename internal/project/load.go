package project

import (
	"bytes"
	"cmp"
	"encoding/json"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
)

var (
	moduleName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	variable   = regexp.MustCompile(`\$\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)
)

func Load(path, platform string, debug bool, values []string) ([]Job, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var header struct {
		Version   int               `json:"version"`
		Variables map[string]string `json:"variables"`
	}
	if err = json.Unmarshal(data, &header); err != nil {
		return nil, err
	}
	if header.Version != 2 {
		return nil, E.New("expected ffi.json version 2, got ", header.Version)
	}
	if header.Variables == nil {
		header.Variables = make(map[string]string)
	}
	for _, item := range values {
		key, value, ok := strings.Cut(item, "=")
		if !ok || !identifier.MatchString(key) {
			return nil, E.New("expected --set NAME=value")
		}
		header.Variables[key] = value
	}
	data, err = expand(data, header.Variables)
	if err != nil {
		return nil, err
	}
	var c Project
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&c); err != nil {
		return nil, err
	}
	if c.Package == "" {
		return nil, E.New("expected a package directory in ", path)
	}
	root := filepath.Dir(path)
	c.Package = abs(root, c.Package)
	var jobs []Job
	ids := make(map[string]bool)
	for _, p := range c.Platforms {
		p.ID = cmp.Or(p.ID, p.Type)
		if ids[p.ID] {
			return nil, E.New("duplicate platform id ", p.ID)
		}
		ids[p.ID] = true
		if platform != "" && platform != p.Type && platform != p.ID {
			continue
		}
		if p.Output != "" {
			p.Output = abs(root, p.Output)
		}
		j, err := c.Job(p, debug)
		if err != nil {
			return nil, E.Cause(err, p.ID)
		}
		jobs = append(jobs, j)
	}
	if len(jobs) == 0 {
		return nil, E.New("no matching platforms in ", path)
	}
	return jobs, nil
}

func (c Project) Job(p Platform, debug bool) (Job, error) {
	if !moduleName.MatchString(c.Name) {
		return Job{}, E.New("invalid module name ", c.Name)
	}
	if err := p.prepare(c.Name); err != nil {
		return Job{}, err
	}
	j := Job{Exclude: c.Exclude, Name: c.Name, Dir: c.Package, Platform: p}
	var goVersion string
	for _, target := range p.Targets {
		if p.Type == "android" {
			target = "android/" + target
		}
		flags := c.Build
		flags.Tags = slices.Clone(flags.Tags)
		flags.apply(p.Changes)
		for _, overrides := range [][]Override{c.Overrides, p.Overrides} {
			for _, o := range overrides {
				if o.Match.matches(target, debug) {
					flags.apply(o.Changes)
				}
			}
		}
		osName, _, _ := strings.Cut(target, "/")
		if osName == "macos" && p.Type == "apple" {
			if goVersion == "" {
				cmd := exec.Command("go", "env", "GOVERSION")
				cmd.Dir = c.Package
				output, err := cmd.Output()
				if err != nil {
					return Job{}, E.Cause(err, "read Go toolchain version")
				}
				goVersion = strings.TrimPrefix(strings.TrimSpace(string(output)), "devel ")
			}
			if version.Compare(goVersion, "go1.27") >= 0 {
				flags.apply(Changes{LDFlagsAppend: "-macos=" + p.MacOSVersion})
			}
		}
		if osName == "macos" || osName == "tvos" {
			flags.apply(Changes{TagsAppend: []string{osName}})
		}
		if strings.Contains(target, "/simulator/") {
			flags.apply(Changes{TagsAppend: []string{osName + "simulator"}})
		}
		j.Builds = append(j.Builds, Build{Target: target, Flags: flags})
	}
	j.Platform.Changes = Changes{}
	j.Platform.Overrides = nil

	return j, nil
}

func expand(data []byte, variables map[string]string) ([]byte, error) {
	var err error
	var resolve func(string) string
	active := make(map[string]bool)
	resolve = func(key string) string {
		name := key[2 : len(key)-1]
		value, ok := variables[name]
		if !ok {
			err = E.New("undefined variable ", name)
			return ""
		}
		if active[name] {
			err = E.New("circular variable ", name)
			return ""
		}
		active[name] = true
		value = variable.ReplaceAllStringFunc(value, resolve)
		delete(active, name)
		variables[name] = value
		return value
	}
	expanded := variable.ReplaceAllFunc(data, func(key []byte) []byte {
		v, _ := json.Marshal(resolve(string(key)))
		return v[1 : len(v)-1]
	})
	return expanded, err
}

func abs(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

func (p *Platform) prepare(name string) error {
	if p.Output == "" {
		return E.New("missing output path")
	}
	host := runtime.GOOS
	if host == "darwin" {
		host = "macos"
	}
	defaultTargets := []string{host + "/" + runtime.GOARCH}
	switch p.Type {
	case "android", "kotlin":
		p.JavaPackage = cmp.Or(p.JavaPackage, "ffi."+strings.ToLower(name))
		p.LibName = cmp.Or(p.LibName, name)
		if !moduleName.MatchString(p.LibName) {
			return E.New("invalid lib_name ", p.LibName)
		}
		for part := range strings.SplitSeq(p.JavaPackage, ".") {
			if !identifier.MatchString(part) {
				return E.New("invalid java_package ", p.JavaPackage)
			}
		}
		if p.Type == "kotlin" {
			p.Format = cmp.Or(p.Format, "jvm")
			if p.Format != "jvm" || len(p.Targets) > 0 && !slices.Equal(p.Targets, defaultTargets) {
				return E.New("Kotlin/JVM requires the current host")
			}
			break
		}
		defaultTargets = []string{"arm64", "amd64"}
		p.MinSDK = cmp.Or(p.MinSDK, 23)
		p.Format = cmp.Or(p.Format, "aar")
		if p.Format == "maven" {
			p.Group = cmp.Or(p.Group, "ffi")
			p.ArtifactID = cmp.Or(p.ArtifactID, strings.ToLower(name))
			p.Version = cmp.Or(p.Version, "0.0.0")
		} else if p.Format != "aar" || !strings.HasSuffix(p.Output, ".aar") {
			return E.New("expected Maven repository or .aar output")
		}
	case "apple":
		p.Format = cmp.Or(p.Format, "swiftpm")
		if p.Format != "swiftpm" {
			return E.New("expected swiftpm format")
		}
		defaultTargets = []string{"macos/" + runtime.GOARCH}
		p.IOSVersion = cmp.Or(p.IOSVersion, "15.0")
		p.TVOSVersion = cmp.Or(p.TVOSVersion, "17.0")
		p.MacOSVersion = cmp.Or(p.MacOSVersion, "13.0")
	case "csharp":
		p.Format = cmp.Or(p.Format, "project")
		if !slices.Contains([]string{"project", "nuget"}, p.Format) {
			return E.New("expected project or nuget format")
		}
		p.Namespace = cmp.Or(p.Namespace, name)
		p.Entrypoint = cmp.Or(p.Entrypoint, "Api")
		p.PackageID = cmp.Or(p.PackageID, name)
		p.Version = cmp.Or(p.Version, "1.0.0")
		for part := range strings.SplitSeq(p.Namespace, ".") {
			if !identifier.MatchString(part) {
				return E.New("invalid namespace ", p.Namespace)
			}
		}
		if !identifier.MatchString(p.Entrypoint) {
			return E.New("invalid entrypoint ", p.Entrypoint)
		}
	default:
		return E.New("unknown platform type ", p.Type)
	}
	if len(p.Targets) == 0 {
		p.Targets = defaultTargets
	}
	for i, t := range p.Targets {
		if slices.Contains(p.Targets[:i], t) {
			return E.New("duplicate target ", t)
		}
		if !validTarget(p.Type, t) {
			return E.New("unsupported ", p.Type, " target ", t)
		}
	}
	return nil
}

func validTarget(kind, target string) bool {
	switch kind {
	case "android":
		return slices.Contains([]string{"arm64", "amd64", "arm", "386"}, target)
	case "apple":
		return slices.Contains([]string{"macos/arm64", "macos/amd64", "ios/arm64", "ios/simulator/arm64", "ios/simulator/amd64", "tvos/arm64", "tvos/simulator/arm64", "tvos/simulator/amd64"}, target)
	case "csharp":
		platform, cpu, _ := strings.Cut(target, "/")
		return slices.Contains([]string{"windows", "macos", "linux"}, platform) && (cpu == "arm64" || cpu == "amd64")
	default:
		return true
	}
}
