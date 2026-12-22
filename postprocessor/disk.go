package postprocessor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var diskExtensions = map[string]string{
	".raw":   "raw",
	".img":   "raw",
	".qcow2": "qcow2",
	".vmdk":  "vmdk",
	".vhd":   "vpc",
	".vhdx":  "vhdx",
	".vdi":   "vdi",
}

func selectDisk(files []string, configured string) (string, error) {
	if configured != "" {
		return configured, nil
	}
	var disks []string
	for _, file := range files {
		if _, ok := diskExtensions[strings.ToLower(filepath.Ext(file))]; ok {
			disks = append(disks, file)
		}
	}
	if len(disks) == 0 && len(files) == 1 {
		return files[0], nil
	}
	if len(disks) != 1 {
		return "", fmt.Errorf("found %d disk files in the input artifact; set disk_file", len(disks))
	}
	return disks[0], nil
}

func detectFormat(ctx context.Context, qemuImg string, path string, configured string) (string, error) {
	if configured != "" {
		return configured, nil
	}
	if format, ok := diskExtensions[strings.ToLower(filepath.Ext(path))]; ok && format == "raw" {
		return format, nil
	}
	output, err := exec.CommandContext(ctx, qemuImg, "info", "--output=json", path).Output()
	if err != nil {
		return "", fmt.Errorf("detecting the format of %s with %s: %w", path, qemuImg, err)
	}
	var info struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return "", err
	}
	return info.Format, nil
}

func toRaw(ctx context.Context, qemuImg string, path string, format string) (string, func(), error) {
	if format == "raw" {
		return path, func() {}, nil
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), "vmm-*.raw")
	if err != nil {
		return "", nil, err
	}
	temporary.Close()
	cleanup := func() { os.Remove(temporary.Name()) }
	command := exec.CommandContext(ctx, qemuImg, "convert", "-f", format, "-O", "raw", path, temporary.Name())
	if output, err := command.CombinedOutput(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("converting %s to raw: %w: %s", path, err, output)
	}
	return temporary.Name(), cleanup, nil
}
