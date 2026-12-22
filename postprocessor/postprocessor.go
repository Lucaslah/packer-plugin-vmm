package postprocessor

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2/hcldec"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"

	"github.com/Lucaslah/packer-plugin-vmm/vmmi"
)

type PostProcessor struct {
	config Config
}

func (p *PostProcessor) ConfigSpec() hcldec.ObjectSpec {
	return p.config.FlatMapstructure().HCL2Spec()
}

func (p *PostProcessor) Configure(raws ...any) error {
	return p.config.Prepare(raws...)
}

func (p *PostProcessor) PostProcess(ctx context.Context, ui packersdk.Ui, source packersdk.Artifact) (packersdk.Artifact, bool, bool, error) {
	disk, err := selectDisk(source.Files(), p.config.DiskFile)
	if err != nil {
		return nil, false, false, err
	}
	format, err := detectFormat(ctx, p.config.QemuImgPath, disk, p.config.SourceFormat)
	if err != nil {
		return nil, false, false, err
	}
	raw, cleanup, err := toRaw(ctx, p.config.QemuImgPath, disk, format)
	if err != nil {
		return nil, false, false, err
	}
	defer cleanup()

	output := p.config.Output
	if output == "" {
		output = strings.TrimSuffix(disk, filepath.Ext(disk)) + ".vmmi"
	}
	ui.Say(fmt.Sprintf("Writing VMM image %s from %s (%s)", output, disk, format))
	artifact, err := p.write(ctx, raw, output)
	if err != nil {
		return nil, false, false, err
	}
	if p.config.UploadURL != "" {
		name := p.config.UploadName
		if name == "" {
			name = p.config.ImageName
		}
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(output), filepath.Ext(output))
		}
		client := &uploadClient{config: &p.config, http: http.DefaultClient}
		if artifact.ImageID, err = client.upload(ctx, ui, output, name); err != nil {
			return nil, false, false, err
		}
	}
	ui.Say(artifact.String())
	return artifact, true, false, nil
}

func (p *PostProcessor) write(ctx context.Context, raw string, output string) (*Artifact, error) {
	source, err := vmmi.OpenFile(raw)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	file, err := os.Create(output)
	if err != nil {
		return nil, err
	}
	result, err := vmmi.Write(ctx, file, source, p.config.Manifest(), vmmi.Options{
		CompressionLevel: *p.config.CompressionLevel,
		Parallelism:      p.config.Parallelism,
	})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(output)
		return nil, err
	}
	return &Artifact{Path: output, Grains: result.Grains, Size: result.Size}, nil
}
