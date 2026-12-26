package native

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
)

// cmd/compile writes the linker object separately from __.PKGDEF in the package archive.
func archiveLinkFlags(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const magic = "!<arch>\n"
	var signature [len(magic)]byte
	if _, err = io.ReadFull(file, signature[:]); err != nil {
		return nil, err
	}
	if string(signature[:]) != magic {
		return nil, E.New("invalid Go archive: ", path)
	}
	var header [60]byte
	for {
		if _, err = io.ReadFull(file, header[:]); err != nil {
			return nil, err
		}
		size, err := strconv.ParseInt(strings.TrimSpace(string(header[48:58])), 10, 64)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(header[:16])) == "_go_.o" {
			return objectLinkFlags(io.LimitReader(file, size))
		}
		if _, err = file.Seek(size+size&1, io.SeekCurrent); err != nil {
			return nil, err
		}
	}
}

// cmd/link/internal/ld.ldpkg reads the cgo directives as JSON before the binary object data.
func objectLinkFlags(object io.Reader) ([]string, error) {
	reader := bufio.NewReader(object)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		switch line {
		case "!\n":
			return nil, nil
		case "$$  // cgo\n":
			var directives [][]string
			if err = json.NewDecoder(reader).Decode(&directives); err != nil {
				return nil, err
			}
			var flags []string
			for _, directive := range directives {
				if len(directive) == 2 && directive[0] == "cgo_ldflag" {
					flags = append(flags, directive[1])
				}
			}
			return flags, nil
		}
	}
}
