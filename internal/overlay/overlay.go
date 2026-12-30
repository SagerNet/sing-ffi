package overlay

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"go/version"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
)

//go:embed all:_std
var std embed.FS

type fix struct {
	name   string
	min    string
	max    string
	remove []string
}

var fixes = []fix{
	{name: "android-environ"},
	{name: "ios-arm64-cpu", min: "go1.26", max: "go1.28", remove: []string{"internal/cpu/cpu_arm64_other.go"}},
	{name: "windows-arm64-cpu", min: "go1.26", max: "go1.27", remove: []string{"internal/cpu/cpu_arm64_other.go"}},
}

func (f fix) applies(goVersion string) bool {
	return (f.min == "" || version.Compare(goVersion, f.min) >= 0) &&
		(f.max == "" || version.Compare(goVersion, f.max) < 0)
}

func Extract(goVersion string) (map[string]string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	replace := make(map[string]string)
	for _, f := range fixes {
		if !f.applies(goVersion) {
			continue
		}
		for _, name := range f.remove {
			replace[name] = ""
		}
		source := path.Join("_std", f.name)
		err = fs.WalkDir(std, source, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			content, err := std.ReadFile(name)
			if err != nil {
				return err
			}
			target := filepath.Join(cache, "sing-ffi", "overlay", fmt.Sprintf("%x", sha256.Sum256(content)), entry.Name())
			err = store(target, content)
			if err != nil {
				return E.Cause(err, "extract ", name)
			}
			replace[strings.TrimPrefix(name, source+"/")] = target
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return replace, nil
}

func store(target string, content []byte) error {
	current, err := os.ReadFile(target)
	if err == nil && bytes.Equal(current, content) {
		return nil
	}
	dir := filepath.Dir(target)
	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(content)
	err = E.Errors(err, file.Close())
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), target)
}
