package chroot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/hashicorp/packer-plugin-sdk/multistep/commonsteps"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
)

type Builder struct {
	config Config
}

func (b *Builder) ConfigSpec() hcldec.ObjectSpec {
	return b.config.FlatMapstructure().HCL2Spec()
}

func (b *Builder) Prepare(raws ...any) ([]string, []string, error) {
	warnings, err := b.config.Prepare(raws...)
	return nil, warnings, err
}

func (b *Builder) Run(ctx context.Context, ui packersdk.Ui, hook packersdk.Hook) (packersdk.Artifact, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("the chroot builder must run as root")
	}
	for _, tool := range []string{b.config.QemuImgPath, "sfdisk", "blkid", "losetup", "e2fsck", "resize2fs", "fstrim"} {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, err
		}
	}

	disk := filepath.Join(b.config.OutputDirectory, "disk.raw")
	image := &mountedImage{}
	state := new(multistep.BasicStateBag)
	state.Put("ui", ui)
	state.Put("hook", hook)
	state.Put("communicator", &communicator{image: image})

	steps := []multistep.Step{
		&commonsteps.StepDownload{
			Checksum:    b.config.ISOChecksum,
			Description: "disk image",
			Extension:   b.config.TargetExtension,
			ResultKey:   "iso_path",
			TargetPath:  b.config.TargetPath,
			Url:         b.config.ISOUrls,
		},
		&commonsteps.StepOutputDir{
			Force: b.config.PackerForce,
			Path:  b.config.OutputDirectory,
		},
		&stepCreateDisk{qemuImg: b.config.QemuImgPath, size: b.config.DiskSize, disk: disk},
		&stepMount{image: image, disk: disk},
		&commonsteps.StepProvision{},
		&stepFinish{image: image},
	}
	commonsteps.NewRunner(steps, b.config.PackerConfig, ui).Run(ctx, state)

	if err, ok := state.GetOk("error"); ok {
		return nil, err.(error)
	}
	if _, ok := state.GetOk(multistep.StateCancelled); ok {
		return nil, errors.New("the build was cancelled")
	}
	if _, ok := state.GetOk(multistep.StateHalted); ok {
		return nil, errors.New("the build was halted")
	}
	return &Artifact{
		directory: b.config.OutputDirectory,
		disk:      disk,
		state:     map[string]any{"generated_data": state.Get("generated_data")},
	}, nil
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	output, err := exec.CommandContext(ctx, name, args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("%s: %w: %s", name, err, exit.Stderr)
	}
	return string(output), err
}
