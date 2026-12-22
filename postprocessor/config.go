//go:generate go tool packer-sdc mapstructure-to-hcl2 -type Config

package postprocessor

import (
	"compress/flate"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/common"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/hashicorp/packer-plugin-sdk/template/interpolate"

	"github.com/Lucaslah/packer-plugin-vmm/vmmi"
)

type Config struct {
	common.PackerConfig `mapstructure:",squash"`

	Output           string            `mapstructure:"output"`
	DiskFile         string            `mapstructure:"disk_file"`
	SourceFormat     string            `mapstructure:"source_format"`
	QemuImgPath      string            `mapstructure:"qemu_img_path"`
	Architecture     string            `mapstructure:"architecture"`
	Firmware         string            `mapstructure:"firmware"`
	ImageName        string            `mapstructure:"image_name"`
	ImageVersion     string            `mapstructure:"image_version"`
	Labels           map[string]string `mapstructure:"labels"`
	Properties       map[string]string `mapstructure:"properties"`
	GrainSize        int               `mapstructure:"grain_size"`
	CompressionLevel *int              `mapstructure:"compression_level"`
	Parallelism      int               `mapstructure:"parallelism"`
	UploadURL        string            `mapstructure:"upload_url"`
	UploadToken      string            `mapstructure:"upload_token"`
	UploadName       string            `mapstructure:"upload_name"`
	WaitForImport    *bool             `mapstructure:"wait_for_import"`
	ImportTimeout    time.Duration     `mapstructure:"import_timeout"`
	PollInterval     time.Duration     `mapstructure:"poll_interval"`

	ctx interpolate.Context
}

func (c *Config) Prepare(raws ...any) error {
	err := config.Decode(c, &config.DecodeOpts{
		PluginType:         BuilderID,
		Interpolate:        true,
		InterpolateContext: &c.ctx,
	}, raws...)
	if err != nil {
		return err
	}
	if c.QemuImgPath == "" {
		c.QemuImgPath = "qemu-img"
	}
	if c.Architecture == "" {
		c.Architecture = "amd64"
	}
	if c.Firmware == "" {
		c.Firmware = "uefi"
	}
	if c.GrainSize == 0 {
		c.GrainSize = vmmi.DefaultGrainSize
	}
	if c.CompressionLevel == nil {
		level := flate.DefaultCompression
		c.CompressionLevel = &level
	}
	if c.Parallelism == 0 {
		c.Parallelism = runtime.NumCPU()
	}
	if c.UploadToken == "" {
		c.UploadToken = os.Getenv("VMM_TOKEN")
	}
	if c.WaitForImport == nil {
		wait := true
		c.WaitForImport = &wait
	}
	if c.ImportTimeout == 0 {
		c.ImportTimeout = time.Hour
	}
	if c.PollInterval == 0 {
		c.PollInterval = 2 * time.Second
	}
	packersdk.LogSecretFilter.Set(c.UploadToken)

	var errs []error
	if c.Firmware != "uefi" && c.Firmware != "bios" {
		errs = append(errs, fmt.Errorf("firmware must be uefi or bios, not %q", c.Firmware))
	}
	if c.GrainSize < vmmi.MinGrainSize || c.GrainSize > vmmi.MaxGrainSize || c.GrainSize&(c.GrainSize-1) != 0 {
		errs = append(errs, fmt.Errorf("grain_size must be a power of two from %d to %d", vmmi.MinGrainSize, vmmi.MaxGrainSize))
	}
	if *c.CompressionLevel < flate.HuffmanOnly || *c.CompressionLevel > flate.BestCompression {
		errs = append(errs, fmt.Errorf("compression_level must be from %d to %d", flate.HuffmanOnly, flate.BestCompression))
	}
	if c.Parallelism < 1 {
		errs = append(errs, errors.New("parallelism must be at least 1"))
	}
	if c.UploadURL != "" {
		if target, err := url.Parse(c.UploadURL); err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
			errs = append(errs, fmt.Errorf("upload_url must be an http or https URL, not %q", c.UploadURL))
		}
		if c.UploadToken == "" {
			errs = append(errs, errors.New("upload_token or VMM_TOKEN is required to upload"))
		}
	}
	if c.ImportTimeout < 0 {
		errs = append(errs, errors.New("import_timeout must be positive"))
	}
	if c.PollInterval < 0 {
		errs = append(errs, errors.New("poll_interval must be positive"))
	}
	return errors.Join(errs...)
}

func (c *Config) Manifest() vmmi.Manifest {
	return vmmi.Manifest{
		GrainSize:    c.GrainSize,
		Architecture: c.Architecture,
		Firmware:     c.Firmware,
		Name:         optional(c.ImageName),
		Version:      optional(c.ImageVersion),
		Labels:       c.Labels,
		Properties:   c.Properties,
	}
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
