package chroot

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
)

type communicator struct {
	image *mountedImage
}

func (c *communicator) Start(ctx context.Context, remote *packersdk.RemoteCmd) error {
	command := c.image.command(ctx, "/bin/sh", "-c", remote.Command)
	command.Stdin = remote.Stdin
	command.Stdout = remote.Stdout
	command.Stderr = remote.Stderr
	if err := command.Start(); err != nil {
		return err
	}
	go func() {
		command.Wait()
		remote.SetExited(command.ProcessState.ExitCode())
	}()
	return nil
}

func (c *communicator) Upload(target string, source io.Reader, info *os.FileInfo) error {
	mode := os.FileMode(0o644)
	if info != nil {
		mode = (*info).Mode().Perm()
	}
	return c.script(source, nil, `cat > "$1" && chmod "$2" "$1"`, target, fmt.Sprintf("%o", mode))
}

func (c *communicator) UploadDir(target string, source string, exclude []string) error {
	if len(exclude) > 0 {
		return errors.New("the chroot communicator cannot exclude files from an upload")
	}
	if !strings.HasSuffix(source, "/") {
		target = path.Join(target, filepath.Base(source))
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() {
		archive := tar.NewWriter(writer)
		err := archive.AddFS(os.DirFS(source))
		writer.CloseWithError(errors.Join(err, archive.Close()))
	}()
	return c.script(reader, nil, `mkdir -p "$1" && tar -xof - -C "$1"`, target)
}

func (c *communicator) Download(source string, target io.Writer) error {
	return c.script(nil, target, `cat "$1"`, source)
}

func (c *communicator) DownloadDir(string, string, []string) error {
	return errors.New("the chroot communicator cannot download directories")
}

func (c *communicator) script(stdin io.Reader, stdout io.Writer, script string, args ...string) error {
	var stderr bytes.Buffer
	command := c.image.command(context.Background(), "/bin/sh", append([]string{"-c", script, "sh"}, args...)...)
	command.Stdin = stdin
	command.Stdout = stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, stderr.String())
	}
	return nil
}
