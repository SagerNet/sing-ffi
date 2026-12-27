package native

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/sagernet/sing-ffi/internal/bind"
	"github.com/sagernet/sing-ffi/internal/project"
	E "github.com/sagernet/sing/common/exceptions"
)

type Dist struct {
	project.Build
	Env        []string
	ImportPath string
	Export     string
	CgoLDFLAGS []string
	Sources    *bind.Sources
}

func (d *Dist) Compile(ctx context.Context, job *project.Job, output, procs string) error {
	work, err := os.MkdirTemp("", "sing-ffi-go-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	files := []string{"sing_ffi_main.go"}
	sources := [][]byte{d.Sources.Go}
	if len(d.Sources.JNI) != 0 {
		files = append(files, "sing_ffi_jni.go")
		sources = append(sources, d.Sources.JNI)
	}
	replace := make(map[string]string)
	maps.Copy(replace, d.Overlay)
	for i, filename := range files {
		path := filepath.Join(work, filename)
		if err = os.WriteFile(path, append([]byte("//go:build ignore\n\n"), sources[i]...), 0o644); err != nil {
			return err
		}
		replace[filename] = path
	}
	overlayPath := filepath.Join(work, "overlay.json")
	if err = project.WriteOverlay(overlayPath, replace); err != nil {
		return err
	}
	args := append([]string{"build", "-buildmode=" + job.BuildMode(), "-overlay=" + overlayPath, "-o", output}, d.BuildFlags()...)
	if job.Rebuild {
		args = append(args, "-a")
	}
	build := exec.CommandContext(ctx, "go", append(args, files...)...)
	build.Dir = job.Dir
	build.Env = append(build.Environ(), d.Env...)
	build.Env = append(build.Env, "ZERO_AR_DATE=1", "GOMAXPROCS="+procs)
	if log, err := build.CombinedOutput(); err != nil {
		return E.Cause(err, "build Go ", job.BuildMode(), ": ", string(log))
	}
	return nil
}
