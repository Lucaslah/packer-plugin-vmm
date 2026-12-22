//go:generate go tool packer-sdc mapstructure-to-hcl2 -type Config

package chroot

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/hashicorp/packer-plugin-sdk/common"
	"github.com/hashicorp/packer-plugin-sdk/multistep/commonsteps"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/hashicorp/packer-plugin-sdk/template/interpolate"
)

var diskSizePattern = regexp.MustCompile(`^[1-9][0-9]*[KMGT]?$`)

type Config struct {
	common.PackerConfig   `mapstructure:",squash"`
	commonsteps.ISOConfig `mapstructure:",squash"`

	DiskSize        string `mapstructure:"disk_size"`
	OutputDirectory string `mapstructure:"output_directory"`
	QemuImgPath     string `mapstructure:"qemu_img_path"`

	ctx interpolate.Context
}

func (c *Config) Prepare(raws ...any) ([]string, error) {
	err := config.Decode(c, &config.DecodeOpts{
		PluginType:         BuilderID,
		Interpolate:        true,
		InterpolateContext: &c.ctx,
	}, raws...)
	if err != nil {
		return nil, err
	}
	if c.OutputDirectory == "" {
		c.OutputDirectory = "output-" + c.PackerBuildName
	}
	if c.QemuImgPath == "" {
		c.QemuImgPath = "qemu-img"
	}

	warnings, errs := c.ISOConfig.Prepare(&c.ctx)
	if c.DiskSize != "" && !diskSizePattern.MatchString(c.DiskSize) {
		errs = append(errs, fmt.Errorf("disk_size must be a size such as 8G, not %q", c.DiskSize))
	}
	return warnings, errors.Join(errs...)
}
