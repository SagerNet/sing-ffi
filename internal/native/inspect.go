package native

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"
)

func Inspect(ctx context.Context, job *project.Job, envs [][]string, h hash.Hash) error {
	work, err := os.MkdirTemp("", "sing-ffi-inspect-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	group, ctx := NewGroup(ctx, len(job.Builds))
	const fields = "ImportPath,BuildID,Module,Export,Match,Standard,CgoFiles,CXXFiles,SwigFiles,SwigCXXFiles"
	keys := make([][]byte, len(job.Builds))
	for i := range job.Builds {
		build := &job.Builds[i]
		group.Go(func(procs string) error {
			overlayPath := filepath.Join(work, strconv.Itoa(i)+".json")
			err := project.WriteOverlay(overlayPath, build.Overlay)
			if err != nil {
				return err
			}
			args := []string{"list", "-deps", "-export", "-buildmode=" + job.BuildMode(), "-overlay=" + overlayPath, "-json=" + fields}
			args = append(args, build.BuildFlags()...)
			cmd := exec.CommandContext(ctx, "go", append(args, ".", "runtime/cgo")...)
			cmd.Dir = job.Dir
			cmd.Env = append(cmd.Environ(), envs[i]...)
			cmd.Env = append(cmd.Env, "GOMAXPROCS="+procs)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			output, err := cmd.Output()
			if err != nil {
				return E.Cause(err, "check ", build.Target, ": ", stderr.String())
			}
			keys[i], err = inspectPackages(build, output, job.Platform.Type == "apple")
			if err != nil {
				return E.Cause(err, "inspect ", build.Target)
			}
			return nil
		})
	}
	if err = group.Wait(); err != nil {
		return err
	}
	for i, key := range keys {
		fmt.Fprintln(h, envs[i])
		h.Write(key)
	}
	return nil
}

func inspectPackages(build *project.Build, output []byte, apple bool) ([]byte, error) {
	digest := sha256.New()
	packages := json.NewDecoder(bytes.NewReader(output))
	var flags []string
	var cxx bool
	for packages.More() {
		var pkg struct {
			ImportPath, BuildID, Export string
			Module                      json.RawMessage
			Standard                    bool
			Match, CgoFiles, CXXFiles   []string
			SwigFiles, SwigCXXFiles     []string
		}
		if err := packages.Decode(&pkg); err != nil {
			return nil, err
		}
		fmt.Fprintln(digest, pkg.ImportPath, pkg.BuildID, string(pkg.Module))
		if slices.Contains(pkg.Match, ".") {
			build.ImportPath, build.Export = pkg.ImportPath, pkg.Export
		}
		cxx = cxx || len(pkg.CXXFiles) > 0 || len(pkg.SwigCXXFiles) > 0
		// cmd/compile accepts go:cgo_ldflag only in the standard library and cgo-generated files.
		if pkg.Export == "" || !pkg.Standard && len(pkg.CgoFiles)+len(pkg.SwigFiles)+len(pkg.SwigCXXFiles) == 0 {
			continue
		}
		links, err := archiveLinkFlags(pkg.Export)
		if err != nil {
			return nil, E.Cause(err, "read linker directives for ", pkg.ImportPath)
		}
		flags = append(flags, links...)
	}
	if build.Export == "" {
		return nil, E.New("missing Go package export data")
	}
	// The Go linker uses the C++ driver for C++ sources without recording its runtime in the archive.
	if apple && cxx {
		flags = append(flags, "-lc++")
	}
	build.CgoLDFLAGS = flags
	return digest.Sum(nil), nil
}
