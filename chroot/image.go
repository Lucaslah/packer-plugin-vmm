package chroot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/tmp"
	"golang.org/x/sys/unix"
)

type mountedImage struct {
	path        string
	filesystems []string
	devices     []string
	undo        []func() error
}

func (m *mountedImage) open(ctx context.Context, disk string) error {
	table, err := readPartitionTable(ctx, disk)
	if err != nil {
		return err
	}
	var filesystems []*filesystem
	var root *filesystem
	for _, p := range table.Partitions {
		fs, err := probeFilesystem(ctx, disk, table, p)
		if err != nil {
			return err
		}
		filesystems = append(filesystems, fs)
		if p == table.root() {
			root = fs
		}
	}
	if root.kind != "ext4" {
		return fmt.Errorf("the root filesystem on %s must be ext4, not %q", root.Node, root.kind)
	}

	directory, err := tmp.Dir("vmm-chroot")
	if err != nil {
		return err
	}
	m.undo = append(m.undo, func() error { return os.Remove(directory) })
	if m.path, err = filepath.EvalSymlinks(directory); err != nil {
		return err
	}

	device, err := m.attach(ctx, disk, root)
	if err != nil {
		return err
	}
	_, err = run(ctx, "e2fsck", "-f", "-p", device)
	if exit, ok := errors.AsType[*exec.ExitError](err); err != nil && (!ok || exit.ExitCode() != 1) {
		return err
	}
	if _, err := run(ctx, "resize2fs", device); err != nil {
		return err
	}
	if err := m.mountFilesystem(device, "/", root.kind); err != nil {
		return err
	}

	fstab, err := os.ReadFile(m.path + "/etc/fstab")
	if err != nil {
		return err
	}
	for _, entry := range parseFstab(string(fstab)) {
		fs, err := findFilesystem(filesystems, entry)
		if err != nil {
			return err
		}
		device, err := m.attach(ctx, disk, fs)
		if err != nil {
			return err
		}
		if err := m.mountFilesystem(device, entry.target, fs.kind); err != nil {
			return err
		}
	}

	if err := m.mountSystem(ctx); err != nil {
		return err
	}
	return m.addBuildFiles(root.kind)
}

func findFilesystem(filesystems []*filesystem, entry fstabEntry) (*filesystem, error) {
	for _, fs := range filesystems {
		if fs.kind != "" && fs.matches(entry.spec) {
			return fs, nil
		}
	}
	return nil, fmt.Errorf("no partition matches %s for %s", entry.spec, entry.target)
}

func (m *mountedImage) attach(ctx context.Context, disk string, fs *filesystem) (string, error) {
	output, err := run(ctx, "losetup", "--find", "--show",
		"--offset", strconv.FormatInt(fs.offset, 10), "--sizelimit", strconv.FormatInt(fs.size, 10), disk)
	if err != nil {
		return "", err
	}
	device := strings.TrimSpace(output)
	m.devices = append(m.devices, device)
	m.undo = append(m.undo, func() error {
		_, err := run(context.Background(), "losetup", "--detach", device)
		return err
	})
	return device, nil
}

func (m *mountedImage) mountFilesystem(device string, target string, kind string) error {
	path := filepath.Join(m.path, target)
	if err := m.mount(device, path, kind, 0, ""); err != nil {
		return err
	}
	m.filesystems = append(m.filesystems, path)
	return nil
}

func (m *mountedImage) mount(source string, target string, kind string, flags uintptr, data string) error {
	if err := unix.Mount(source, target, kind, flags, data); err != nil {
		return fmt.Errorf("mounting %s at %s: %w", source, target, err)
	}
	m.undo = append(m.undo, func() error {
		if err := unix.Unmount(target, 0); err != nil {
			return fmt.Errorf("unmounting %s: %w", target, err)
		}
		return nil
	})
	return nil
}

func (m *mountedImage) mountSystem(ctx context.Context) error {
	if err := m.mount("proc", m.path+"/proc", "proc", 0, ""); err != nil {
		return err
	}
	if err := m.mount("sysfs", m.path+"/sys", "sysfs", 0, ""); err != nil {
		return err
	}
	if err := m.mountDevices(ctx); err != nil {
		return err
	}
	if err := m.mount("tmpfs", m.path+"/run", "tmpfs", 0, "mode=0755"); err != nil {
		return err
	}
	if err := m.mount("tmpfs", m.path+"/tmp", "tmpfs", 0, "mode=1777"); err != nil {
		return err
	}
	return m.mountResolvConf(ctx)
}

func (m *mountedImage) mountDevices(ctx context.Context) error {
	dev := m.path + "/dev"
	if err := m.mount("tmpfs", dev, "tmpfs", 0, "mode=0755"); err != nil {
		return err
	}
	nodes := append([]string{"-a", "/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty"}, m.devices...)
	if _, err := run(ctx, "cp", append(nodes, dev)...); err != nil {
		return err
	}
	for _, directory := range []string{"/pts", "/shm"} {
		if err := os.Mkdir(dev+directory, 0o755); err != nil {
			return err
		}
	}
	if err := m.mount("devpts", dev+"/pts", "devpts", 0, "newinstance,ptmxmode=0666"); err != nil {
		return err
	}
	if err := m.mount("tmpfs", dev+"/shm", "tmpfs", 0, "mode=1777"); err != nil {
		return err
	}
	links := map[string]string{
		"/ptmx":   "pts/ptmx",
		"/fd":     "/proc/self/fd",
		"/stdin":  "/proc/self/fd/0",
		"/stdout": "/proc/self/fd/1",
		"/stderr": "/proc/self/fd/2",
	}
	for link, target := range links {
		if err := os.Symlink(target, dev+link); err != nil {
			return err
		}
	}
	return nil
}

func (m *mountedImage) mountResolvConf(ctx context.Context) error {
	const host = "/etc/resolv.conf"
	output, err := m.command(ctx, "readlink", "-m", host).Output()
	if err != nil {
		return fmt.Errorf("resolving %s in the image: %w", host, err)
	}
	resolved := strings.TrimSpace(string(output))
	target := m.path + resolved
	if !strings.HasPrefix(resolved, "/run/") {
		return m.mount(host, target, "", unix.MS_BIND, "")
	}
	content, err := os.ReadFile(host)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, content, 0o644)
}

func (m *mountedImage) addBuildFiles(rootKind string) error {
	if err := m.addBuildFile("/usr/sbin/policy-rc.d", "#!/bin/sh\nexit 101\n", 0o755); err != nil {
		return err
	}
	// initramfs-tools resolves PARTUUID= roots with blkid, which cannot see a partition UUID on an offset loop
	// device, so without this the fsck hook leaves the root filesystem's fsck out of the initramfs.
	const initramfs = "/etc/initramfs-tools/conf.d"
	if _, err := os.Stat(m.path + initramfs); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return m.addBuildFile(initramfs+"/zz-vmm-chroot", "FSTYPE="+rootKind+"\n", 0o644)
}

func (m *mountedImage) addBuildFile(name string, content string, mode os.FileMode) error {
	path := m.path + name
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	m.undo = append(m.undo, func() error {
		if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
	_, writeErr := file.WriteString(content)
	return errors.Join(writeErr, file.Chmod(mode), file.Close())
}

func (m *mountedImage) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, "/usr/bin/env", append([]string{name}, args...)...)
	command.Dir = "/"
	command.Env = []string{
		"HOME=/root",
		"LANG=C.UTF-8",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"TERM=dumb",
	}
	command.SysProcAttr = &unix.SysProcAttr{Chroot: m.path}
	return command
}

func (m *mountedImage) close() error {
	if len(m.undo) == 0 {
		return nil
	}
	if err := m.killProcesses(); err != nil {
		return err
	}
	for len(m.undo) > 0 {
		last := len(m.undo) - 1
		if err := m.undo[last](); err != nil {
			return err
		}
		m.undo = m.undo[:last]
	}
	return nil
}

func (m *mountedImage) killProcesses() error {
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		running, err := m.processes()
		if err != nil || len(running) == 0 {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("processes %v are still running in %s", running, m.path)
		}
		for _, pid := range running {
			unix.Kill(pid, unix.SIGKILL)
		}
	}
}

func (m *mountedImage) processes() ([]int, error) {
	roots, err := filepath.Glob("/proc/[0-9]*/root")
	if err != nil {
		return nil, err
	}
	var running []int
	for _, root := range roots {
		if target, err := os.Readlink(root); err != nil || target != m.path {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(root)))
		if err != nil {
			return nil, err
		}
		running = append(running, pid)
	}
	return running, nil
}
