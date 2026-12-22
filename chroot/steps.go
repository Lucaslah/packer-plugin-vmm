package chroot

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"golang.org/x/sys/unix"
)

func result(state multistep.StateBag, err error) multistep.StepAction {
	if err != nil {
		state.Put("error", err)
		return multistep.ActionHalt
	}
	return multistep.ActionContinue
}

type stepCreateDisk struct {
	qemuImg string
	size    string
	disk    string
}

func (s *stepCreateDisk) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	state.Get("ui").(packersdk.Ui).Say("Creating the raw disk...")
	if _, err := run(ctx, s.qemuImg, "convert", "-O", "raw", state.Get("iso_path").(string), s.disk); err != nil {
		return result(state, err)
	}
	if s.size == "" {
		return multistep.ActionContinue
	}
	if _, err := run(ctx, s.qemuImg, "resize", "-f", "raw", s.disk, s.size); err != nil {
		return result(state, err)
	}
	return result(state, growRootPartition(ctx, s.disk))
}

func (s *stepCreateDisk) Cleanup(multistep.StateBag) {}

type stepMount struct {
	image *mountedImage
	disk  string
}

func (s *stepMount) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	state.Get("ui").(packersdk.Ui).Say("Mounting the disk...")
	return result(state, s.image.open(ctx, s.disk))
}

func (s *stepMount) Cleanup(state multistep.StateBag) {
	if err := s.image.close(); err != nil {
		state.Get("ui").(packersdk.Ui).Error(err.Error())
	}
}

type stepFinish struct {
	image *mountedImage
}

func (s *stepFinish) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	state.Get("ui").(packersdk.Ui).Say("Trimming and unmounting the disk...")
	for _, filesystem := range s.image.filesystems {
		if err := trim(ctx, filesystem); err != nil {
			return result(state, err)
		}
	}
	return result(state, s.image.close())
}

func (s *stepFinish) Cleanup(multistep.StateBag) {}

func trim(ctx context.Context, filesystem string) error {
	directory, err := os.Open(filesystem)
	if err != nil {
		return err
	}
	// ext4 does not trim the blocks of deleted files until the journal has committed the deletion.
	err = unix.Syncfs(int(directory.Fd()))
	if err := errors.Join(err, directory.Close()); err != nil {
		return fmt.Errorf("syncing %s: %w", filesystem, err)
	}
	_, err = run(ctx, "fstrim", filesystem)
	return err
}
